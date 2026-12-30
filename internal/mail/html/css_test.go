package mailhtml

import (
	"html"
	"strings"
	"testing"
)

func TestStyleImageContexts(t *testing.T) {
	for _, css := range []string{
		`/*url(https://x.test/comment)*/`,
		`p{content:"url(https://x.test/text)"}`,
		`@import url(https://x.test/style);@font-face{src:url(https://x.test/font)}`,
		`[title="url(https://x.test/selector)"]{color:red}`,
		`p{background:image-set("data:image/png;base64,AA==" type("https://x.test/type") 1x)}`,
		`p{background:url(#fragment);color:blue}`,
		`p{background:u\72l(https://x.test/invalid url)}`,
		`p{background:url("https://x.test/unclosed)}`,
		`p{background:` + strings.Repeat("var(--a,", 65) + `url(https://x.test/deep)` + strings.Repeat(")", 65) + `}`,
	} {
		doc, err := Render("<style>"+css+"</style>", nil, true, false)
		if err != nil || doc.Remote || len(doc.Resources) != 0 || !strings.Contains(doc.HTML, css) {
			t.Errorf("unexpected rewrite for %q: %v, %v", css, err, doc.Resources)
		}
	}
}

func TestStyleImageRewrite(t *testing.T) {
	for _, decl := range []string{
		`background:u\72l(https://x.test/\61.png)`,
		`background-image:URL('https://x.test/a.png')`,
		`background-image:var(--logo, url("https://x.test/a.png"))`,
		`--logo:url(https://x.test/a.png);background:var(--logo)`,
		`background:image-set("https://x.test/a.png" type("image/png") 1x)`,
		`background:-webkit-image-set(/**/'https://x.test/a.png' 1x)`,
	} {
		for _, source := range []string{
			`<style>@media screen {p{color:blue;` + decl + `;padding:1px}}</style>`,
			`<p style="color:blue;` + html.EscapeString(decl) + `;padding:1px">`,
		} {
			for _, allow := range []bool{true, false} {
				doc, err := Render(source, nil, allow, false)
				if err != nil || !doc.Remote || allow && len(doc.Resources) != 1 || !allow && len(doc.Resources) != 0 {
					t.Errorf("source %s allow %v: %v, %v", source, allow, err, doc.Resources)
					continue
				}
				for id, r := range doc.Resources {
					if r.URL != "https://x.test/a.png" || !strings.Contains(doc.HTML, ImageOrigin()+"/"+id) || strings.Contains(doc.HTML, "x.test") || !strings.Contains(doc.HTML, ";padding:1px") {
						t.Error(source, doc.HTML, r)
					}
				}
			}
		}
	}
}

func TestStyleCandidatesAndCID(t *testing.T) {
	raw := `<style>p{background:image-set("https://x.test/a" 1x, "https://x.test/b" 2x, url(cid:logo) 3x);color:blue}</style><img src="https://x.test/b" width=1 height=1 hidden>`
	for _, allow := range []bool{false, true} {
		doc, err := Render(raw, map[string][]byte{"logo": testPNG(t)}, allow, false)
		if err != nil || !doc.Remote || !doc.Embedded["logo"] || !strings.Contains(doc.HTML, "data:image/png;base64,") || !strings.Contains(doc.HTML, " 3x);color:blue") {
			t.Fatal(doc.HTML, err)
		}
		if !allow {
			if len(doc.Resources) != 0 {
				t.Fatal("unauthorized resources")
			}
			continue
		}
		if len(doc.Resources) != 2 || strings.Contains(doc.HTML, "x.test") {
			t.Fatal(doc.Resources)
		}
		for _, r := range doc.Resources {
			if r.HiddenPixel != (r.URL == "https://x.test/b") {
				t.Fatal(r)
			}
		}
	}
}

func TestInlineStyleEvidence(t *testing.T) {
	for _, tc := range []struct {
		style  string
		hidden bool
	}{
		{`content:";display:none;"`, false},
		{`display:none!important;display:block`, true},
		{`display:/**/none`, true},
		{`display:none ! IMPORTANT;display:block!important`, false},
		{`display:n\6f ne; width:1px !important;width:100%`, true},
		{`display:none;width:var(--size)`, false},
		{`opacity:0%;visibility:visible`, true},
		{`display:"none"`, false},
	} {
		raw := `<img width=1 height=1 style='background:url(https://x.test/a);` + tc.style + `' style="">`
		doc, err := Render(raw, nil, true, false)
		if err != nil || len(doc.Resources) != 1 {
			t.Fatal(tc, err)
		}
		for _, r := range doc.Resources {
			if r.HiddenPixel != tc.hidden {
				t.Error(tc, r)
			}
		}
	}
}

func FuzzStyleReferences(f *testing.F) {
	for _, seed := range []string{
		`background:url(https://x.test/a)`,
		`background:image-set("https://x.test/a" 1x, url(cid:logo) 2x)`,
		`@media screen{p{background:u\72l(https://x.test/\61.png)}}`,
		`@import url(https://x.test);:;/*`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		for _, inline := range []bool{true, false} {
			style := parseStyle(raw, inline)
			pos := 0
			for _, ref := range style.images {
				if ref.start < pos || ref.end <= ref.start || ref.end > len(raw) {
					t.Fatal("invalid CSS source span", ref)
				}
				pos = ref.end
			}
			style.rewrite(raw, &Document{}, &resourceList{}, func(string) string { return "" }, true, false)
		}
	})
}

func TestStyleBudget(t *testing.T) {
	const image = "p{background:url(https://x.test/a)}"
	dense := strings.Repeat(";", maxStyleTokens+1)
	if len(parseStyle(image+dense, false).images) != 0 {
		t.Fatal("unbounded token count")
	}
	if len(parseStyle(image+"/*"+dense+"*/", false).images) != 1 {
		t.Fatal("large comments should not exhaust the token budget")
	}
	if len(parseStyle(image+strings.Repeat(" ", maxDocument), false).images) != 0 {
		t.Fatal("unbounded input")
	}
}
