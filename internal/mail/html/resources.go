package mailhtml

import (
	"crypto/rand"
	"regexp"
	"runtime"
	"strings"
)

const imageScheme = "mailvell-resource"

// WebView2 uses a synthetic origin for MyGo schemes. The native content
// filter and protocol handler still see the original scheme on all platforms.
func ImageOrigin() string {
	if runtime.GOOS == "windows" {
		return "http://mailvell-resource.localhost"
	}
	return imageScheme + "://localhost"
}

type resourceList struct {
	byURL map[string]string
	byID  map[string]ImageResource
}

func (l *resourceList) local(raw string, pixel bool) string {
	if l.byURL[raw] != "" {
		return l.register(raw, pixel)
	}
	u, ok := WebURL(raw)
	if !ok {
		return ""
	}
	return l.register(u, pixel)
}

func (l *resourceList) register(u string, pixel bool) string {
	u, _, _ = strings.Cut(u, "#")
	if id := l.byURL[u]; id != "" {
		if pixel {
			l.byID[id] = ImageResource{URL: u, HiddenPixel: true}
		}
		return ImageOrigin() + "/" + id
	}
	if len(l.byID) >= 256 {
		return ""
	}
	if l.byID == nil {
		l.byID = make(map[string]ImageResource)
		l.byURL = make(map[string]string)
	}
	id := rand.Text()
	l.byURL[u] = id
	l.byID[id] = ImageResource{URL: u, HiddenPixel: pixel}
	return ImageOrigin() + "/" + id
}

// Only rewrite simple explicit URL tokens. CSP and ContentRules independently
// block any unparsed CSS, including escaped URLs and external imports.
var cssRemote = regexp.MustCompile(`(?i)url\s*\(\s*(?:"(https?://[^"]*)"|'(https?://[^']*)'|(https?://[^\s"'()]+))\s*\)`)

func (l *resourceList) background(raw string, pixel bool) string {
	return cssRemote.ReplaceAllStringFunc(raw, func(token string) string {
		parts := cssRemote.FindStringSubmatch(token)
		local := l.local(parts[1]+parts[2]+parts[3], pixel)
		if local == "" {
			return "none"
		}
		return `url("` + local + `")`
	})
}

// A candidate URL ends at ASCII whitespace, not the first comma (notably
// for data: URLs). Leave descriptor selection to the browser.
func (l *resourceList) candidates(raw string, pixel bool) string {
	const space = " \t\n\r\f"
	var out []string
	for {
		raw = strings.TrimLeft(raw, space+",")
		if raw == "" {
			break
		}
		end := strings.IndexAny(raw, space)
		if end < 0 {
			end = len(raw)
		}
		token := raw[:end]
		raw = raw[end:]
		var desc string
		if !strings.HasSuffix(token, ",") {
			desc, raw, _ = strings.Cut(raw, ",")
		}
		token = strings.TrimRight(token, ",")
		if !strings.HasPrefix(strings.ToLower(token), "data:image/") {
			token = l.local(token, pixel)
		}
		if token != "" {
			out = append(out, token+desc)
		}
	}
	return strings.Join(out, ", ")
}
