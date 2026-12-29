package mailhtml

import (
	"strings"

	"golang.org/x/net/html"
)

const (
	quoteAttr     = "data-mailvell-quote"
	quoteClass    = "mailvell-quote"
	maxQuoteDepth = 8
)

var clientQuoteClasses = map[string]bool{
	"gmail_quote":           true,
	"gmail_quote_container": true,
	"protonmail_quote":      true,
	"yahoo_quoted":          true,
}

const quoteStyle = `details.mailvell-quote{margin:8px 0}details.mailvell-quote>summary{display:list-item!important;cursor:pointer!important;user-select:none;color:inherit!important;opacity:.72}details.mailvell-quote:not([open])>summary>.mailvell-quote-open{display:inline!important}details.mailvell-quote:not([open])>summary>.mailvell-quote-close{display:none!important}details.mailvell-quote[open]>summary>.mailvell-quote-open{display:none!important}details.mailvell-quote[open]>summary>.mailvell-quote-close{display:inline!important}`

func hasClass(n *html.Node, classes map[string]bool) bool {
	for _, a := range n.Attr {
		if a.Key != "class" {
			continue
		}
		for _, name := range strings.Fields(a.Val) {
			if classes[strings.ToLower(name)] {
				return true
			}
		}
	}
	return false
}

func containsBlockquote(n *html.Node) bool {
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode && child.Data == "blockquote" {
			return true
		}
		if containsBlockquote(child) {
			return true
		}
	}
	return false
}

func isQuoteBlock(n *html.Node, insideQuote bool) bool {
	if n.Type != html.ElementNode || n.Data != "blockquote" {
		return false
	}
	if insideQuote || hasClass(n, clientQuoteClasses) {
		return true
	}
	for _, a := range n.Attr {
		if a.Key == "type" && strings.EqualFold(strings.TrimSpace(a.Val), "cite") {
			return true
		}
	}
	return false
}

func isQuoteContainer(n *html.Node) bool {
	return n.Type == html.ElementNode && n.Data != "blockquote" &&
		hasClass(n, clientQuoteClasses) && containsBlockquote(n)
}

// primaryBlockquotes returns the outermost blockquotes inside a client
// wrapper. They belong to the same quote layer as the wrapper, so walking into
// them must not create a second fold for that layer.
func primaryBlockquotes(root *html.Node) map[*html.Node]bool {
	out := make(map[*html.Node]bool)
	var walk func(*html.Node)
	walk = func(parent *html.Node) {
		for child := parent.FirstChild; child != nil; child = child.NextSibling {
			if child.Type != html.ElementNode {
				continue
			}
			if child.Data == "blockquote" {
				out[child] = true
				continue
			}
			walk(child)
		}
	}
	walk(root)
	return out
}

func appendTrustedQuote(n *html.Node, parent *html.Node) {
	details := &html.Node{
		Type: html.ElementNode,
		Data: "details",
		Attr: []html.Attribute{{Key: "class", Val: quoteClass}, {Key: quoteAttr}},
	}
	summary := &html.Node{Type: html.ElementNode, Data: "summary"}
	for _, label := range []struct{ class, text string }{
		{"mailvell-quote-open", "展开引用"},
		{"mailvell-quote-close", "收起引用"},
	} {
		span := &html.Node{Type: html.ElementNode, Data: "span", Attr: []html.Attribute{{Key: "class", Val: label.class}}}
		span.AppendChild(&html.Node{Type: html.TextNode, Data: label.text})
		summary.AppendChild(span)
	}
	details.AppendChild(summary)
	parent.InsertBefore(details, n)
	parent.RemoveChild(n)
	details.AppendChild(n)
}

// foldQuotes wraps explicit mail quote structures after sanitizing. Inside a
// confirmed quote every nested blockquote becomes its own layer. A client
// wrapper and its primary blockquote share one layer; ordinary top-level
// blockquotes stay untouched.
func foldQuotes(root *html.Node) int {
	var body *html.Node
	for child := root.FirstChild; child != nil && body == nil; child = child.NextSibling {
		if child.Type == html.ElementNode && child.Data == "html" {
			for c := child.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode && c.Data == "body" {
					body = c
					break
				}
			}
		}
	}
	if body == nil {
		return 0
	}
	var walk func(*html.Node, bool, map[*html.Node]bool, int) int
	walk = func(parent *html.Node, insideQuote bool, skip map[*html.Node]bool, depth int) int {
		if depth >= maxQuoteDepth {
			return 0
		}
		count := 0
		for child := parent.FirstChild; child != nil; {
			next := child.NextSibling
			switch {
			case child.Type == html.ElementNode && skip[child]:
				// The wrapper and this blockquote are one quote layer. Keep
				// looking inside it for genuine nested quote layers.
				count += walk(child, true, nil, depth)
			case isQuoteContainer(child):
				primary := primaryBlockquotes(child)
				appendTrustedQuote(child, parent)
				count++
				count += walk(child, true, primary, depth+1)
			case isQuoteBlock(child, insideQuote):
				appendTrustedQuote(child, parent)
				count++
				count += walk(child, true, nil, depth+1)
			default:
				count += walk(child, insideQuote, skip, depth)
			}
			child = next
		}
		return count
	}
	return walk(body, false, nil, 0)
}

func appendQuoteStyle(head *html.Node) {
	style := &html.Node{
		Type: html.ElementNode,
		Data: "style",
		Attr: []html.Attribute{{Key: "data-mailvell-trusted", Val: "quote"}},
	}
	style.AppendChild(&html.Node{Type: html.TextNode, Data: quoteStyle})
	head.AppendChild(style)
}
