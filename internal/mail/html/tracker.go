package mailhtml

import (
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// ImageResource stays in Go. A single URL may be referenced by multiple
// elements, including backgrounds encountered before the hidden pixel.
type ImageResource struct {
	kind        resourceKind
	URL         string
	HiddenPixel bool
}

func tinyDimension(value string) bool {
	v := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(value)), "px")
	n, err := strconv.ParseFloat(v, 64)
	return err == nil && n >= 0 && n <= 1
}

// Only combine evidence on the same element. Stylesheets and ancestors can
// hide whole responsive layouts, so do not infer tracking from those alone.
func hiddenPixel(n *html.Node, props map[string]cssProperty) bool {
	var width, height string
	var hidden bool
	for _, attr := range n.Attr {
		switch attr.Key {
		case "width":
			width = attr.Val
		case "height":
			height = attr.Val
		case "hidden":
			hidden = true
		}
	}
	if v, ok := props["width"]; ok {
		width = v.value
	}
	if v, ok := props["height"]; ok {
		height = v.value
	}
	opacity, err := strconv.ParseFloat(strings.TrimSuffix(props["opacity"].value, "%"), 64)
	visibility := props["visibility"].value
	hidden = hidden || props["display"].value == "none" || visibility == "hidden" || visibility == "collapse" || err == nil && opacity == 0
	return hidden && tinyDimension(width) && tinyDimension(height)
}

const hiddenPixelReason = "图片尺寸不超过 1×1 像素且被显式隐藏"

// These identify open receipts, not every image served by a mail provider.
// Sources and example formats are documented in docs/architecture/security.md.
func trackerReason(u *url.URL, pixel bool) string {
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	domain := func(name string) bool { return host == name || strings.HasSuffix(host, "."+name) }
	switch u.Path {
	case "/track/open.php":
		if domain("list-manage.com") {
			return "Mailchimp 邮件打开回执"
		}
	case "/wf/open":
		if domain("sendgrid.net") || u.Query().Get("upn") != "" {
			return "SendGrid 邮件打开回执"
		}
	case "/open":
		if host == "ea.pstmrk.it" && u.Query().Get("m") != "" {
			return "Postmark 邮件打开回执"
		}
	}
	if reason := bundledRules().match(host, u); reason != "" {
		return reason
	}
	if pixel {
		return hiddenPixelReason
	}
	return ""
}
