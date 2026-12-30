package mailhtml

import (
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/publicsuffix"
)

var plainURL = regexp.MustCompile(`(?i)\b(?:https?://|www\.|(?:[a-z0-9][a-z0-9-]*\.)+[a-z]{2,}\b)[^\s\p{Z}\p{C}<>"'“”‘’，。！？、；：（）【】《》]*`)

func trimPlainURL(raw string) string {
	extraParen := strings.Count(raw, ")") - strings.Count(raw, "(")
	extraBracket := strings.Count(raw, "]") - strings.Count(raw, "[")
	return strings.TrimRightFunc(raw, func(r rune) bool {
		switch r {
		case ')':
			extraParen--
			return extraParen >= 0
		case ']':
			extraBracket--
			return extraBracket >= 0
		}
		return strings.ContainsRune(".,;:!?}", r)
	})
}

// Default to HTTPS for common web address forms, never for arbitrary
// relative paths, file names with unknown suffixes or custom schemes.
func linkTarget(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "//") {
		return WebURL("https:" + raw)
	}

	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return WebURL(raw)
	}
	u, err := url.Parse("https://" + raw)
	if err != nil || u.User != nil || !strings.Contains(u.Hostname(), ".") || strings.ContainsAny(u.Hostname(), "_\\") || strings.HasPrefix(u.Hostname(), ".") {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	suffix, icann := publicsuffix.PublicSuffix(host)
	if !strings.HasPrefix(host, "www.") && (!icann || suffix == host) {
		return "", false
	}
	return WebURL("https://" + raw)
}

// SplitLinks emits visible text and validated browser targets for both reader formats.
func SplitLinks(text string, budget *int, emit func(string, string)) {
	if *budget <= 0 {
		emit(text, "")
		return
	}
	start := 0
	for _, span := range plainURL.FindAllStringIndex(text, *budget) {
		i := span[0]
		if i > 0 && strings.ContainsRune("@/.-_", rune(text[i-1])) {
			continue
		}
		label := trimPlainURL(text[i:span[1]])
		if len(label) > 8192 {
			continue
		}
		dest, ok := linkTarget(label)
		if !ok {
			continue
		}
		if start < i {
			emit(text[start:i], "")
		}
		emit(label, dest)
		*budget--
		start = i + len(label)
	}
	if start < len(text) || text == "" {
		emit(text[start:], "")
	}
}

// Replace a text node only when it contains a link. New nodes are created
// directly so text supplied by the sender is never interpreted as markup.
func (d *Document) linkText(n *html.Node, budget *int) {
	if *budget == 0 || !strings.ContainsAny(n.Data, ".:") {
		return
	}
	replaced := false
	SplitLinks(n.Data, budget, func(label, dest string) {
		if dest == "" && !replaced && len(label) == len(n.Data) {
			return
		}
		node := &html.Node{Type: html.TextNode, Data: label}
		if dest != "" {
			link := &html.Node{Type: html.ElementNode, Data: "a", Attr: []html.Attribute{{Key: "href", Val: d.addLink(dest)}}}
			link.AppendChild(node)
			node = link
		}
		replaced = true
		n.Parent.InsertBefore(node, n)
	})
	if replaced {
		n.Parent.RemoveChild(n)
	}
}
