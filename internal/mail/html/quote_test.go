package mailhtml

import (
	stdhtml "html"
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
)

func parseHTML(t *testing.T, source string) *xhtml.Node {
	t.Helper()
	root, err := xhtml.Parse(strings.NewReader(source))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func elementsByTag(root *xhtml.Node, tag string) []*xhtml.Node {
	var out []*xhtml.Node
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode && n.Data == tag {
			out = append(out, n)
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(root)
	return out
}

func hasAttr(n *xhtml.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

func attrValue(n *xhtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func nodeText(n *xhtml.Node) string {
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.TextNode {
			b.WriteString(n.Data)
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(n)
	return b.String()
}

func ownText(n *xhtml.Node) string {
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(parent *xhtml.Node) {
		for child := parent.FirstChild; child != nil; child = child.NextSibling {
			if child.Type == xhtml.ElementNode && child.Data == "details" {
				continue
			}
			if child.Type == xhtml.TextNode {
				b.WriteString(child.Data)
			}
			walk(child)
		}
	}
	walk(n)
	return b.String()
}

func detailsDepth(n *xhtml.Node) int {
	depth := 0
	for parent := n.Parent; parent != nil; parent = parent.Parent {
		if parent.Type == xhtml.ElementNode && parent.Data == "details" {
			depth++
		}
	}
	return depth
}

func TestFoldExplicitClientQuoteContainers(t *testing.T) {
	raw := `<html><head><style>.gmail_quote{border-left:2px solid #ccc}</style></head><body>` +
		`<p>Visible reply before quote</p>` +
		`<div class="gmail_quote gmail_quote_container" style="margin:0" onclick="steal()">` +
		`<div class="gmail_attr">On Monday, Ada wrote:</div>` +
		`<blockquote class="gmail_quote" style="margin:0 0 0 .8ex">Outer quoted text` +
		`<blockquote>Inner nested quote</blockquote></blockquote>` +
		`<div class="gmail_quote"><blockquote>Recognized nested container</blockquote></div>` +
		`<img src="https://example.org/pixel" alt="Synthetic image">` +
		`<script>steal()</script></div>` +
		`<p>Visible inline reply after quote</p><a href="https://example.org/doc">Doc</a></body></html>`
	doc, err := Render(raw, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	root := parseHTML(t, doc.HTML)
	details := elementsByTag(root, "details")
	if len(details) != 3 {
		t.Fatalf("expected the wrapper and two nested quote layers, got %d in %s", len(details), doc.HTML)
	}
	quote := details[0]
	for i, detail := range details {
		if !hasAttr(detail, "data-mailvell-quote") || hasAttr(detail, "open") || attrValue(detail, "class") != "mailvell-quote" {
			t.Fatalf("trusted quote %d attributes = %+v", i, detail.Attr)
		}
		var summary *xhtml.Node
		for child := detail.FirstChild; child != nil; child = child.NextSibling {
			if child.Type == xhtml.ElementNode && child.Data == "summary" {
				summary = child
				break
			}
		}
		if summary == nil || !strings.Contains(nodeText(summary), "展开引用") || !strings.Contains(nodeText(summary), "收起引用") {
			t.Fatalf("summary %d = %+v", i, summary)
		}
	}
	if detailsDepth(quote) != 0 || detailsDepth(details[1]) != 1 || detailsDepth(details[2]) != 1 {
		t.Fatal("same-layer Gmail wrapper produced an extra fold or nested quotes lost their parent")
	}
	blockquotes := elementsByTag(quote, "blockquote")
	if len(blockquotes) != 3 || !strings.Contains(nodeText(quote), "Outer quoted text") || !strings.Contains(nodeText(quote), "Inner nested quote") || !strings.Contains(nodeText(quote), "Recognized nested container") {
		t.Fatalf("nested quote content missing: %s", doc.HTML)
	}
	if !strings.Contains(ownText(quote), "Outer quoted text") || strings.Contains(ownText(quote), "Inner nested quote") || strings.Contains(ownText(quote), "Recognized nested container") {
		t.Fatal("the primary Gmail blockquote was folded as a second layer or nested text leaked into the outer layer")
	}
	if strings.Contains(ownText(details[1]), "Outer quoted text") || strings.Contains(ownText(details[2]), "Inner nested quote") {
		t.Fatal("nested quote layers include the wrong text")
	}
	if !strings.Contains(doc.HTML, `class="gmail_quote gmail_quote_container"`) || !strings.Contains(doc.HTML, `style="margin:0"`) || !strings.Contains(doc.HTML, `border-left:2px solid #ccc`) {
		t.Fatal("original quote styles were not preserved")
	}
	if strings.Contains(doc.HTML, "steal") || strings.Contains(doc.HTML, "onclick") {
		t.Fatal("active quote content survived sanitizing")
	}
	if !strings.Contains(nodeText(root), "Visible reply before quote") || !strings.Contains(nodeText(root), "Visible inline reply after quote") {
		t.Fatal("normal body or inline reply was folded")
	}
	if strings.Contains(nodeText(quote), "Visible reply before quote") || strings.Contains(nodeText(quote), "Visible inline reply after quote") {
		t.Fatal("normal body or inline reply was included in the quote fold")
	}
	if !strings.Contains(doc.HTML, `href="https://mailvell-preview.invalid/link/0"`) || doc.Links["https://mailvell-preview.invalid/link/0"] != "https://example.org/doc" {
		t.Fatal("quote folding changed link rewriting")
	}
	if !doc.Remote || !strings.Contains(doc.HTML, "img-src data:;") || !strings.Contains(doc.HTML, `src="https://example.org/pixel"`) {
		t.Fatal("quote folding changed remote image handling")
	}
	allowed, err := Render(raw, nil, true, false)
	if err != nil || !strings.Contains(allowed.HTML, "img-src data: "+ImageOrigin()+";") {
		t.Fatal("allowed images did not follow the existing permission path", err)
	}
	dark, err := Render(raw, nil, false, true)
	if err != nil || !strings.Contains(dark.HTML, "color-scheme:dark;background:#18181b;color:#f4f4f5") || !strings.Contains(dark.HTML, "details.mailvell-quote") {
		t.Fatal("quote folding lost the dark theme", err)
	}
	if !strings.Contains(stdhtml.UnescapeString(doc.HTML), "script-src 'none'") {
		t.Fatal("quote folding relaxed the script policy")
	}
	if !strings.Contains(doc.HTML, `data-mailvell-trusted="quote"`) || !strings.Contains(doc.HTML, "details.mailvell-quote") {
		t.Fatal("trusted summary styles missing")
	}
}

func TestFoldStandardCitationAndLeaveOrdinaryBlockquotes(t *testing.T) {
	raw := `<html><body><p>Normal reply</p>` +
		`<blockquote type="cite" style="color:navy"><p>Cited original</p></blockquote>` +
		`<blockquote type="example"><p>Non-email example</p></blockquote>` +
		`<blockquote class="forum-quote"><p>Ordinary forum quote</p></blockquote>` +
		`<div class="quote"><p>Generic styled quote</p></div>` +
		`<div data-mailvell-quote="forged" class="mailvell-quote">Sender marker</div>` +
		`</body></html>`
	doc, err := Render(raw, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	root := parseHTML(t, doc.HTML)
	details := elementsByTag(root, "details")
	if len(details) != 1 {
		t.Fatalf("expected only the citation to fold, got %d in %s", len(details), doc.HTML)
	}
	cited := elementsByTag(details[0], "blockquote")
	if len(cited) != 1 || attrValue(cited[0], "type") != "cite" || !strings.Contains(nodeText(details[0]), "Cited original") {
		t.Fatal("citation was not folded as a unit", doc.HTML)
	}
	if strings.Contains(nodeText(details[0]), "Ordinary") || strings.Contains(nodeText(details[0]), "forum") {
		t.Fatal("ordinary blockquote was folded into the citation", doc.HTML)
	}
	for _, text := range []string{"Normal reply", "Non-email example", "Ordinary forum quote", "Generic styled quote"} {
		if !strings.Contains(nodeText(root), text) {
			t.Fatal("visible content missing", text, doc.HTML)
		}
	}
	if strings.Contains(doc.HTML, "data-mailvell-quote=\"forged\"") {
		t.Fatal("sender-supplied trusted quote attribute survived", doc.HTML)
	}
	for _, n := range elementsByTag(root, "div") {
		if strings.TrimSpace(nodeText(n)) == "Sender marker" && (hasAttr(n, "data-mailvell-quote") || strings.Contains(attrValue(n, "class"), "mailvell-")) {
			t.Fatal("sender-supplied trusted quote class survived", doc.HTML)
		}
	}
	if len(elementsByTag(root, "details")) != 1 {
		t.Fatal("sender supplied details changed the fold count")
	}
}

func TestFoldNestedBlockquotesInsideStandardCitation(t *testing.T) {
	raw := `<html><body><p>Reply before citation</p><blockquote type="cite">` +
		`<p>Outer citation</p><blockquote><p>Inner citation</p>` +
		`<blockquote><p>Deepest citation</p></blockquote></blockquote></blockquote>` +
		`<blockquote><p>Independent ordinary blockquote</p></blockquote></body></html>`
	doc, err := Render(raw, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	root := parseHTML(t, doc.HTML)
	details := elementsByTag(root, "details")
	if len(details) != 3 {
		t.Fatalf("expected three citation layers, got %d in %s", len(details), doc.HTML)
	}
	for i, layer := range details {
		if detailsDepth(layer) != i {
			t.Fatalf("citation layer %d has details depth %d", i+1, detailsDepth(layer))
		}
	}
	if !strings.Contains(ownText(details[0]), "Outer citation") || strings.Contains(ownText(details[0]), "Inner citation") {
		t.Fatal("outer citation layer boundaries are wrong")
	}
	if !strings.Contains(ownText(details[1]), "Inner citation") || strings.Contains(ownText(details[1]), "Deepest citation") {
		t.Fatal("inner citation layer boundaries are wrong")
	}
	if !strings.Contains(ownText(details[2]), "Deepest citation") {
		t.Fatal("deepest citation content missing")
	}
	if strings.Contains(nodeText(details[0]), "Independent ordinary blockquote") {
		t.Fatal("independent ordinary blockquote was folded into the citation")
	}
}

func TestFoldEveryNestedQuoteLayer(t *testing.T) {
	raw := `<html><body><p>C reply body</p><div class="gmail_quote gmail_quote_container">` +
		`<div class="gmail_attr">On Tuesday, B wrote:</div>` +
		`<blockquote class="gmail_quote"><p>B reply body</p>` +
		`<div class="gmail_quote gmail_quote_container"><div class="gmail_attr">On Monday, A wrote:</div>` +
		`<blockquote class="gmail_quote"><p>A original body</p>` +
		`<blockquote><p>Older quoted body</p></blockquote>` +
		`</blockquote></div>` +
		`</blockquote></div></body></html>`
	doc, err := Render(raw, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	root := parseHTML(t, doc.HTML)
	details := elementsByTag(root, "details")
	if len(details) != 3 {
		t.Fatalf("three quote layers need three controls, got %d in %s", len(details), doc.HTML)
	}
	if detailsDepth(details[0]) != 0 || detailsDepth(details[1]) != 1 || detailsDepth(details[2]) != 2 {
		t.Fatal("nested quote controls are not recursively nested")
	}
	want := []struct {
		layer    *xhtml.Node
		own      []string
		notOwned []string
	}{
		{details[0], []string{"On Tuesday, B wrote:", "B reply body"}, []string{"A original body", "Older quoted body"}},
		{details[1], []string{"On Monday, A wrote:", "A original body"}, []string{"B reply body", "Older quoted body"}},
		{details[2], []string{"Older quoted body"}, []string{"A original body", "B reply body"}},
	}
	for i, tc := range want {
		text := ownText(tc.layer)
		for _, visible := range tc.own {
			if !strings.Contains(text, visible) {
				t.Fatalf("quote layer %d missing %q: %q", i+1, visible, text)
			}
		}
		for _, hidden := range tc.notOwned {
			if strings.Contains(text, hidden) {
				t.Fatalf("quote layer %d includes text from another layer %q: %q", i+1, hidden, text)
			}
		}
	}
	if !strings.Contains(nodeText(root), "C reply body") || strings.Contains(nodeText(details[0]), "C reply body") {
		t.Fatal("the current reply must remain outside the first quote layer")
	}
}

func TestFoldQuoteDepthIsBounded(t *testing.T) {
	raw := `<html><body><p>Reply</p>` +
		strings.Repeat(`<blockquote type="cite">`, 12) + `Deepest synthetic quote` +
		strings.Repeat(`</blockquote>`, 12) + `</body></html>`
	doc, err := Render(raw, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	details := elementsByTag(parseHTML(t, doc.HTML), "details")
	if len(details) != maxQuoteDepth {
		t.Fatalf("quote depth cap produced %d layers, want %d", len(details), maxQuoteDepth)
	}
	if !strings.Contains(nodeText(details[len(details)-1]), "Deepest synthetic quote") {
		t.Fatal("content beyond the fold depth cap was lost")
	}
}
