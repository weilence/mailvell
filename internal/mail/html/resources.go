package mailhtml

import (
	"crypto/rand"
	"net/url"
	"runtime"
	"strings"

	mc "github.com/weilence/mailvell/internal/mailcore"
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
	styles     int
	external   mc.ExternalResources
	base       *url.URL
	dependency func(resourceKind, string) string
	byURL      map[string]string
	byID       map[string]ImageResource
}

func (l *resourceList) register(u string, pixel bool) string { return l.add(imageKind, u, pixel) }
func (l *resourceList) add(kind resourceKind, u string, pixel bool) string {
	u, _, _ = strings.Cut(u, "#")
	if l.dependency != nil {
		return l.dependency(kind, u)
	}
	key := u
	if kind != imageKind {
		key = kind.destination() + ":" + u
	}
	if id := l.byURL[key]; id != "" {
		if pixel {
			l.byID[id] = ImageResource{URL: u, HiddenPixel: true}
		}
		return ImageOrigin() + "/" + id
	}
	if kind == styleKind {
		if l.styles >= maxSheets {
			return ""
		}
		l.styles++
	}
	if len(l.byID) >= 256 {
		return ""
	}
	if l.byID == nil {
		l.byID = make(map[string]ImageResource)
		l.byURL = make(map[string]string)
	}
	id := rand.Text()
	l.byURL[key] = id
	l.byID[id] = ImageResource{URL: u, HiddenPixel: pixel, kind: kind}
	return ImageOrigin() + "/" + id
}
