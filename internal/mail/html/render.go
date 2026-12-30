package mailhtml

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"net/url"
	"strings"

	mc "github.com/weilence/mailvell/internal/mailcore"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/net/html"
)

const maxHTML = 2 << 20
const maxImage = 5 << 20

// WebView2 NavigateToString has a 2 MB limit; leave room for UTF-16.
const maxDocument = 900 << 10

type Document struct {
	HTML      string
	Remote    bool
	Resources map[string]ImageResource `json:"-"`
	Quotes    int
	Links     map[string]string
	Embedded  map[string]bool
}

const policy = `<meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'none'; style-src 'unsafe-inline'%s; img-src data:%s; connect-src 'none'; frame-src 'none'; object-src 'none'; font-src %s; base-uri 'none'; form-action 'none'"><meta name="referrer" content="no-referrer"><meta http-equiv="x-dns-prefetch-control" content="off"><style>:where(html){%s}:where(body){margin:0;overflow-wrap:anywhere;display:flow-root}:where(img){max-width:100%%}</style>`

func PreviewNavigation(raw, document string) bool {
	if raw == "about:blank" {
		return true
	}
	const prefix = "data:text/html;charset=utf-8;base64,"
	if !strings.HasPrefix(raw, prefix) {
		return false
	}
	return raw[len(prefix):] == base64.StdEncoding.EncodeToString([]byte(document))
}

// WebURL accepts only explicit web links, never a local file, script, or
// custom protocol. The application must still control navigation.
func WebURL(s string) (string, bool) {
	s = strings.TrimSpace(s)
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || strings.ContainsAny(s, "\r\n\t\\") {
		return "", false
	}
	return u.String(), true
}

func validImage(cfg image.Config, kind string) bool {
	switch kind {
	case "png", "jpeg", "gif", "webp":
		return cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= 8192 && cfg.Height <= 8192 && int64(cfg.Width)*int64(cfg.Height) <= 16777216
	}
	return false
}

func imageURL(data []byte) string {
	if len(data) == 0 || len(data) > maxImage {
		return ""
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		if svg := svgImage(data); svg != nil && len(svg) <= 350<<10 {
			return "data:" + svgMIME + ";base64," + base64.StdEncoding.EncodeToString(svg)
		}
		return ""
	}
	if !validImage(cfg, kind) {
		return ""
	}
	if len(data) > 220<<10 {
		// Bound large image previews, rather than embedding megabytes in a web page.
		im, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return ""
		}
		w, h := cfg.Width, cfg.Height
		if longest := max(w, h); longest > 1200 {
			w = max(1, w*1200/longest)
			h = max(1, h*1200/longest)
		}
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), im, im.Bounds(), draw.Over, nil)
		var encoded bytes.Buffer
		if err = jpeg.Encode(&encoded, dst, &jpeg.Options{Quality: 75}); err != nil {
			return ""
		}
		if encoded.Len() > 350<<10 {
			return ""
		}
		data, kind = encoded.Bytes(), "jpeg"
	}
	return "data:image/" + kind + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// Preserve the HTML tree and cascade. CSP and native rules enforce resource
// policy independently of the references recognized during rendering.
func Render(source string, inline map[string][]byte, allow, dark bool) (Document, error) {
	return RenderWithResources(source, inline, allow, dark, mc.ExternalResources{})
}

func RenderWithResources(source string, inline map[string][]byte, allow, dark bool, external mc.ExternalResources) (Document, error) {
	if source == "" || len(source) > maxHTML {
		return Document{}, errors.New("invalid HTML preview size")
	}
	root, err := html.Parse(strings.NewReader(source))
	if err != nil {
		return Document{}, err
	}
	d := Document{Links: make(map[string]string)}
	resources := resourceList{external: external}
	remaining := maxDocument
	cache := map[string]string{}
	cid := func(raw string) string {
		id, err := url.PathUnescape(raw)
		if err != nil {
			return ""
		}
		id = strings.Trim(id, "<>")
		data, ok := cache[id]
		if !ok {
			data = imageURL(inline[id])
			cache[id] = data
		}
		if len(data) > remaining {
			return ""
		}
		remaining -= len(data)
		if data != "" {
			if d.Embedded == nil {
				d.Embedded = make(map[string]bool)
			}
			d.Embedded[id] = true
		}
		return data
	}
	var head *html.Node
	budget := 512
	var clean func(*html.Node, bool)
	clean = func(n *html.Node, linkify bool) {
		if linkify && n.Type == html.TextNode {
			d.linkText(n, &budget)
			return
		}
		if n.Type == html.ElementNode {
			if n.Namespace != "" {
				n.Parent.RemoveChild(n)
				return
			}
			tag := n.Data
			switch tag {
			case "script", "iframe", "frame", "frameset", "object", "embed", "applet", "portal", "fencedframe", "form", "input", "button", "select", "textarea", "base", "meta", "template", "noscript", "audio", "video", "track":
				n.Parent.RemoveChild(n)
				return
			case "link":
				if !external.Styles || !stylesheetLink(n, &resources) {
					n.Parent.RemoveChild(n)
				}
				return
			case "body":
				linkify = true
			case "a", "code", "title", "xmp", "plaintext", "noembed", "noframes":
				linkify = false
			case "head":
				head = n
			case "style":
				linkify = false
				if n.FirstChild != nil {
					raw := n.FirstChild.Data
					n.FirstChild.Data = parseStyle(raw, false).rewrite(raw, &d, &resources, cid, allow, false)
				}
			}
			var style mailStyle
			styleIndex := -1
			for i, attr := range n.Attr {
				if attr.Key == "style" {
					styleIndex = i
					style = parseStyle(attr.Val, true)
					break
				}
			}
			pixel := allow && hiddenPixel(n, style.properties)
			attrs := n.Attr[:0]
			for i, a := range n.Attr {
				if a.Namespace != "" || strings.HasPrefix(a.Key, "on") || strings.HasPrefix(a.Key, "data-mailvell-") {
					continue
				}
				switch a.Key {
				case "target", "ping", "download", "referrerpolicy", "attributionsrc", "srcdoc", "action", "formaction", "autofocus", "contenteditable", "manifest", "nonce", "is", "poster", "lowsrc", "dynsrc":
					continue
				case "class":
					var kept []string
					for _, name := range strings.Fields(a.Val) {
						if !strings.HasPrefix(strings.ToLower(name), "mailvell-") {
							kept = append(kept, name)
						}
					}
					if len(kept) == 0 {
						continue
					}
					a.Val = strings.Join(kept, " ")
				case "style":
					if i != styleIndex {
						continue
					}
					a.Val = style.rewrite(a.Val, &d, &resources, cid, allow, pixel)
				case "href":
					dest, ok := linkTarget(a.Val)
					if !ok || (tag != "a" && tag != "area") {
						continue
					}
					a.Val = d.addLink(dest)
				case "srcset":
					if tag != "img" && tag != "source" {
						continue
					}
					var remote bool
					a.Val, remote = resources.candidates(a.Val, pixel, allow, cid)
					if a.Val == "" {
						continue
					}
					if remote {
						d.Remote = true
						if allow {
							a.Key = "data-mailvell-srcset"
						}
					}
				case "src", "background":
					if a.Key == "src" && tag != "img" {
						continue
					}
					raw := strings.TrimSpace(a.Val)
					switch {
					case strings.HasPrefix(strings.ToLower(raw), "cid:"):
						a.Val = cid(raw[4:])
						if a.Val == "" {
							continue
						}
					case strings.HasPrefix(strings.ToLower(raw), "data:image/"):
					default:
						u, ok := WebURL(raw)
						if !ok {
							continue
						}
						a.Val = u
						// The reader restores only these sanitized image attributes after
						// first layout. Sender-supplied data-mailvell-* attributes are stripped.
						if allow {
							a.Val = resources.register(u, pixel)
							if a.Val == "" {
								continue
							}
							a.Key = "data-mailvell-" + a.Key
						}
						d.Remote = true
					}
				}
				attrs = append(attrs, a)
			}
			n.Attr = attrs
		}
		for child := n.FirstChild; child != nil; {
			next := child.NextSibling
			clean(child, linkify)
			child = next
		}
	}
	clean(root, false)
	if head == nil {
		return Document{}, errors.New("missing HTML head")
	}
	folded := foldQuotes(root)
	theme := "color-scheme:light;background:#ffffff;color:#18181b"
	if dark {
		theme = "color-scheme:dark;background:#18181b;color:#f4f4f5"
	}
	network := ""
	if allow {
		network = " " + ImageOrigin()
	}
	d.Resources = resources.byID
	styles, fonts := "", "'none'"
	if external.Styles {
		styles = " " + ImageOrigin()
	}
	if external.Fonts {
		fonts = ImageOrigin()
	}
	// Insert trusted nodes before all sender styles and resource references.
	nodes, err := html.ParseFragment(strings.NewReader(fmt.Sprintf(policy, styles, network, fonts, theme)), head)
	if err != nil {
		return Document{}, err
	}
	first := head.FirstChild
	for _, node := range nodes {
		head.InsertBefore(node, first)
	}
	if folded > 0 {
		d.Quotes = folded
		appendQuoteStyle(head)
	}
	var b strings.Builder
	b.WriteString("<!doctype html>")
	for child := root.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode {
			if err := html.Render(&b, child); err != nil {
				return Document{}, err
			}
		}
	}
	if b.Len() > maxDocument {
		return Document{}, errors.New("HTML exceeds preview limit")
	}
	d.HTML = b.String()
	return d, nil
}

func (d *Document) addLink(dest string) string {
	ref := fmt.Sprintf("https://mailvell-preview.invalid/link/%d", len(d.Links))
	d.Links[ref] = dest
	return ref
}
