package mailhtml

import (
	"crypto/rand"
	"encoding/binary"
	"mime"
	"net/url"
	"strings"
	"unicode/utf8"

	"golang.org/x/image/font/sfnt"
	"golang.org/x/net/html"
)

const maxSheets = 8
const maxImports = 2

func (k resourceKind) destination() string {
	switch k {
	case styleKind:
		return "style"
	case fontKind:
		return "font"
	default:
		return "image"
	}
}

func (a ImageAccess) permits(k resourceKind) bool {
	switch k {
	case styleKind:
		return a.External.Styles
	case fontKind:
		return a.External.Fonts
	default:
		return !a.BlockImages
	}
}

func stylesheetLink(n *html.Node, l *resourceList) bool {
	var href, rel, media string
	for _, a := range n.Attr {
		switch a.Key {
		case "href":
			href = strings.TrimSpace(a.Val)
		case "rel":
			rel = strings.TrimSpace(a.Val)
		case "media":
			media = a.Val
		case "disabled":
			return false
		}
	}
	if !strings.EqualFold(rel, "stylesheet") {
		return false
	}
	if strings.HasPrefix(href, "//") {
		href = "https:" + href
	}
	u, ok := WebURL(href)
	if !ok {
		return false
	}
	local := l.add(styleKind, u, false)
	if local == "" {
		return false
	}
	n.Attr = []html.Attribute{{Key: "rel", Val: "stylesheet"}, {Key: "data-mailvell-href", Val: local}}
	if media != "" {
		n.Attr = append(n.Attr, html.Attribute{Key: "media", Val: media})
	}
	return true
}

func (s *Images) external(item *resource, base *url.URL, res hopResult) (imageData, error) {
	typ, params, err := mime.ParseMediaType(res.header.Get("Content-Type"))
	if err != nil {
		return imageData{}, errBlocked
	}
	if item.kind == fontKind {
		return validateFont(typ, res.data)
	}
	if typ != "text/css" || !utf8.Valid(res.data) || params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8") {
		return imageData{}, errBlocked
	}
	raw := string(res.data)
	style := parseStyle(raw, false)
	card := item.card
	s.mu.Lock()
	defer s.mu.Unlock()
	if card.ctx.Err() != nil || card.styleBytes+len(raw) > 512<<10 {
		return imageData{}, errBlocked
	}
	card.styleBytes += len(raw)
	// A stylesheet can discover new resources only inside its live card.
	ids := make(map[string]string, len(card.keys))
	for key := range card.keys {
		r := s.resources[key]
		if r.exception == "" {
			ids[r.kind.destination()+":"+r.url] = key
		}
	}
	l := resourceList{base: base, external: card.access.External}
	l.dependency = func(k resourceKind, u string) string {
		if !card.access.permits(k) || base.Scheme == "https" && !strings.HasPrefix(u, "https:") {
			return ""
		}
		name := k.destination() + ":" + u
		if k == styleKind && (item.depth >= maxImports || card.styles >= maxSheets || u == base.String()) {
			return ""
		}
		if id := ids[name]; id != "" {
			return ImageOrigin() + "/" + id
		}
		if len(card.keys) >= 256 {
			return ""
		}
		if k == styleKind {
			card.styles++
		}
		id := rand.Text()
		ids[name] = id
		card.keys[id] = struct{}{}
		s.resources[id] = &resource{card: card, url: u, kind: k, depth: item.depth + 1}
		return ImageOrigin() + "/" + id
	}
	var doc Document
	rewritten := style.rewrite(raw, &doc, &l, nil, !card.access.BlockImages, false)
	if doc.Remote && card.access.BlockImages && !card.remote {
		card.remote = true
		s.notify(card)
	}
	return imageData{"text/css; charset=utf-8", []byte(rewritten)}, nil
}

func validateFont(typ string, b []byte) (imageData, error) {
	if len(b) < 12 {
		return imageData{}, errBlocked
	}
	var format string
	switch string(b[:4]) {
	case "wOFF", "wOF2":
		format = "font/woff"
		size := 44
		if b[3] == '2' {
			format = "font/woff2"
			size = 48
		}
		if len(b) < size || int(binary.BigEndian.Uint32(b[8:])) != len(b) || binary.BigEndian.Uint16(b[12:]) == 0 || binary.BigEndian.Uint32(b[16:]) > 16<<20 {
			return imageData{}, errBlocked
		}
	case "OTTO", "\x00\x01\x00\x00":
		format = "font/ttf"
		if b[0] == 'O' {
			format = "font/otf"
		}
		if _, err := sfnt.Parse(b); err != nil {
			return imageData{}, errBlocked
		}
	default:
		return imageData{}, errBlocked
	}
	if typ != format && typ != "application/octet-stream" && !(format == "font/woff" && typ == "application/font-woff") {
		return imageData{}, errBlocked
	}
	return imageData{format, b}, nil
}

// An image inside a downloaded sheet is absent from the DOM. Reissue the
// affected local sheets from the leaves up, without fetching their CSS again.
func (s *Images) retryStyles(card *imageCard) {
	for depth := maxImports; depth >= 0; depth-- {
		var pairs []string
		for old, next := range card.retry {
			pairs = append(pairs, old, next)
		}
		rewrite := strings.NewReplacer(pairs...)
		for key := range card.keys {
			r := s.resources[key]
			if r.kind != styleKind || r.depth != depth || r.result.data == nil {
				continue
			}
			before := string(r.result.data)
			after := rewrite.Replace(before)
			if before == after {
				continue
			}
			next := &resource{kind: styleKind, depth: depth, url: r.url, card: card, result: imageData{r.result.mime, []byte(after)}}

			s.replaceKeys(card, next, []string{key})
		}
	}
}
