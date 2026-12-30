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
func hiddenPixel(n *html.Node) bool {
	var width, height, style string
	var hidden, display, visibility, transparent bool
	for _, attr := range n.Attr {
		switch attr.Key {
		case "width":
			width = attr.Val
		case "height":
			height = attr.Val
		case "hidden":
			hidden = true
		case "style":
			style = attr.Val
		}
	}
	for decl := range strings.SplitSeq(strings.ToLower(style), ";") {
		name, value, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(value), "!important"))
		switch strings.TrimSpace(name) {
		case "width":
			width = value
		case "height":
			height = value
		case "display":
			display = value == "none"
		case "visibility":
			visibility = value == "hidden" || value == "collapse"
		case "opacity":
			opacity, err := strconv.ParseFloat(value, 64)
			transparent = err == nil && opacity == 0
		}
	}
	return (hidden || display || visibility || transparent) && tinyDimension(width) && tinyDimension(height)
}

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
	if pixel {
		return "图片尺寸不超过 1×1 像素且被显式隐藏"
	}
	return bundledRules().match(host, u)
}
