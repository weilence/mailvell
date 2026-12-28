package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestPlainBlocks(t *testing.T) {
	got := plainBlocks("a > b\r\n  indent\r\n> line\r\n>\r\n> next\r\n>> deep\n> > still deep\n>>> third\n> back\nend")
	want := []plainBlock{{0, "a > b\n  indent"}, {1, "line\n\nnext"}, {2, "deep\nstill deep"}, {3, "third"}, {1, "back"}, {0, "end"}}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
	long := plainBlocks(strings.Repeat(">", 100) + " deep")
	if len(long) != 1 || long[0].depth != 8 || strings.Count(long[0].text, ">") != 92 {
		t.Fatal(long)
	}
}

func TestPlainReaderLinksAndQuotes(t *testing.T) {
	const url = "https://example.org/wiki/Go_(lang)?x=1&y=2#part"
	const body = "正文\n> 引用\n>> 第二层\n> > > 第三层\n> 返回\n继续\n> Read (" + url + "). 以及 www.example.org。链接：http://example.org/help！\nfile:///secret javascript:alert(1) https://a@bad.example user@www.example.net"
	for _, dark := range []bool{false, true} {
		v := NewView(NewState(&mc.Config{}, &Mailbox{}), Actions{})
		tt := ui.NewTesterWith(func() { v.messageContent(Key{}, &mc.Message{Body: body}, ui.NewSignal(false)) }, 640, 520, ui.TesterOptions{Dark: dark})
		defer tt.Close()
		if tt.HasExactText("引用") || !tt.HasExactText("继续") || tt.HasText(url) {
			t.Fatal(tt.Texts())
		}
		if err := tt.Click("展开引用"); err != nil || !tt.HasExactText("引用") || tt.HasText(url) {
			t.Fatal(err, tt.Texts())
		}
		if err := tt.Click("展开引用"); err != nil {
			t.Fatal(err, tt.Texts())
		}
		if len(tt.OpenedURLs()) != 0 {
			t.Fatal("automatic navigation")
		}
		pos := func(label string) float32 {
			r, ok := tt.Find(label)
			if !ok {
				t.Fatal(label, tt.Texts())
			}
			return r.X
		}
		if !(pos("正文") < pos("引用") && pos("引用") < pos("第二层") && pos("第二层") < pos("第三层") && pos("返回") == pos("引用") && pos("继续") == pos("正文")) {
			t.Fatal("quote indentation", tt.Texts())
		}
		for _, label := range []string{url, "www.example.org", "http://example.org/help"} {
			if err := tt.Click(label); err != nil {
				t.Fatal(err, tt.Texts())
			}
		}
		if !slices.Equal(tt.OpenedURLs(), []string{url, "https://www.example.org", "http://example.org/help"}) {
			t.Fatal(tt.OpenedURLs())
		}
		for _, label := range []string{"file:///secret", "javascript:alert(1)", "https://a@bad.example", "www.example.net"} {
			if _, ok := tt.AccessByRole(ui.RoleLink, label); ok {
				t.Fatal(label)
			}
		}
		if len(tt.Untracked())+len(tt.StaticEffects()) > 0 {
			t.Fatal(tt.Untracked(), tt.StaticEffects())
		}
	}
}

func TestWrappedQuoteRules(t *testing.T) {
	const body = ">>> On Monday, at 12:30, Example Team <team@example.org>\r\n>>> wrote:\r\n>>>> We can share the complete schedule after the next\r\n>>>> meeting.\r\n>>>> The final version should include a short list of\r\n>>>> changes\r\n>>>> for the next release."
	for _, dark := range []bool{false, true} {
		for _, width := range []int{360, 660} {
			v := NewView(NewState(&mc.Config{}, &Mailbox{}), Actions{})
			tt := ui.NewTesterWith(func() { v.plainBody(body) }, float32(width), 400, ui.TesterOptions{Dark: dark})
			defer tt.Close()
			if err := tt.Click("展开引用"); err != nil {
				t.Fatal(err)
			}
			box, ok := tt.Find("引用内容")
			if !ok {
				t.Fatal(tt.Texts())
			}
			img := tt.Image()
			if dir := os.Getenv("MAILVELL_READER_PREVIEW"); dir != "" && width == 360 {
				name := "quoted-light.png"
				if dark {
					name = "quoted-dark.png"
				}
				f, err := os.Create(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(f, img)
				f.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			// Each rule must continue through both native wrapping and hard breaks.
			for _, x := range []int{0, 12, 24, 36} {
				rule := img.RGBAAt(x%24, int(box.Y)+1)
				first, last := -1, -1
				for y := int(box.Y); y < int(box.Y+box.H); y++ {
					if img.RGBAAt(x, y) == rule {
						if first < 0 {
							first = y
						}
						last = y
					}
				}
				if first < 0 || last-first < 90 {
					t.Fatalf("missing rule x=%d first=%d last=%d", x, first, last)
				}
				for y := first; y <= last; y++ {
					if img.RGBAAt(x, y) != rule {
						t.Fatalf("interrupted rule x=%d y=%d dark=%v width=%d", x, y, dark, width)
					}
				}
			}
			if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
				t.Fatal(tt.Untracked(), tt.StaticEffects())
			}
		}
	}
}

func TestKeepExplicitReplies(t *testing.T) {
	for _, body := range []string{
		">>> This paragraph is a complete thought ending here.\n> yes\n>>> Next",
		">>> This is a long question with an unfinished phrase\nmy reply\n>>> Next",
		">>> This is a long question with an unfinished phrase\n> reply\n>>> Next",
		">>> This is a long question with an unfinished phrase\n> reply\n> More",
		">>> This is a long question with an unfinished phrase\n>\n>>> Next",
	} {
		blocks := plainBlocks(body)
		if len(blocks) < 2 || blocks[1].depth >= 3 {
			t.Fatal("lost reply", blocks)
		}
	}
}

func TestPlainQuoteAttribution(t *testing.T) {
	const body = "新回复\n\nExample <team@example.org> 于某日写道：\n\n> Earlier\n>> On Monday at 12:30 the original sender wrote to <\n> test@example.org>\n>> wrote:\n>>> Oldest"
	v := NewView(NewState(&mc.Config{}, &Mailbox{}), Actions{})
	tt := ui.NewTester(func() { v.plainBody(body) }, 540, 440)
	defer tt.Close()
	for range 2 {
		if !tt.HasText("新回复") || !tt.HasText("写道") || tt.HasText("Oldest") {
			t.Fatal(tt.Texts())
		}
		if err := tt.Click("展开引用"); err != nil || !tt.HasText("写道") || !tt.HasText("Oldest") {
			t.Fatal(err, tt.Texts())
		}
		if err := tt.Click("收起引用"); err != nil {
			t.Fatal(err)
		}
	}
	if got := plainBlocks(body); len(got) != 6 || got[3].depth != 1 || !strings.Contains(got[3].text, "test@example.org>") {
		t.Fatal(got)
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
