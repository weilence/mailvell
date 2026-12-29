package ui

import (
	"regexp"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mailhtml"
)

type plainBlock struct {
	depth int
	text  string
}

func quoteLine(line string) (int, string) {
	level := 0
	for level < 8 {
		next, ok := strings.CutPrefix(strings.TrimLeft(line, " \t"), ">")
		if !ok {
			break
		}
		line = strings.TrimPrefix(next, " ")
		level++
	}
	return level, line
}

// Keep deeper markers and oversized tails as literal text so untrusted mail
// cannot produce an arbitrarily deep or large native widget tree.
func plainBlocks(body string) []plainBlock {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	var blocks []plainBlock
	var buf strings.Builder
	depth := -1
	for {
		line, rest, more := strings.Cut(body, "\n")
		level, line := quoteLine(line)
		if level == depth {
			buf.WriteByte('\n')
		} else {
			if depth >= 0 {
				blocks = append(blocks, plainBlock{depth, buf.String()})
				buf.Reset()
				if len(blocks) >= 512 {
					return append(blocks, plainBlock{0, body})
				}
			}
			depth = level
		}
		buf.WriteString(line)
		if !more {
			return append(blocks, plainBlock{depth, buf.String()})
		}
		body = rest
	}
}

var plainURL = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s\p{Z}\p{C}<>"'“”‘’，。！？、；：（）【】《》]+`)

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

func plainRuns(text string, budget *int) {
	splitPlainRuns(text, budget, func(label, dest string) {
		if dest == "" {
			ui.Text(label)
			return
		}
		ui.Link(label, dest).Style(s.Underline(true), s.TextColor(s.LightDark(s.Hex("#155BB4"), s.Hex("#86BCFF")))).Tooltip(dest)
	})
}

func splitPlainRuns(text string, budget *int, emit func(string, string)) {
	start := 0
	for _, span := range plainURL.FindAllStringIndex(text, *budget) {
		i := span[0]
		if i > 0 && strings.ContainsRune("@/", rune(text[i-1])) {
			continue
		}
		label := trimPlainURL(text[i:span[1]])
		if len(label) < 5 || len(label) > 8192 {
			continue
		}
		target := label
		if strings.EqualFold(label[:4], "www.") {
			target = "https://" + label
		}
		dest, ok := mailhtml.WebURL(target)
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

func (v *View) plainBody(body string) {
	blocks := plainBlocks(body)
	ui.Column().Style(wide).Selectable().Children(func() {
		for len(blocks) > 0 {
			if blocks[0].depth == 0 {
				v.plainSection(blocks[:1])
				blocks = blocks[1:]
				continue
			}
			// Fold a contiguous quote as a unit, keeping inline replies visible.
			n := 1
			for n < len(blocks) && blocks[n].depth > 0 {
				n++
			}
			v.quoteSection(blocks[:n])
			blocks = blocks[n:]
		}
	})
}

func (v *View) quoteSection(quote []plainBlock) {
	open := ui.NewSignal(false)
	ui.Row().Style(wide, s.PaddingY(3)).Children(func() {
		ui.Button(func() string {
			if open.Get() {
				return "收起引用"
			}
			return "展开引用"
		}).Style(flat, v.muted(), s.Background(s.Palette.SurfaceHover), s.Radius(6), s.Height(26)).OnClick(func() { open.Set(!open.Peek()) })
	})
	ui.Show(open.Get, func() {
		ui.Column().Label("引用内容").Style(wide).Children(func() { v.plainSection(quote) })
	})
}

func (v *View) plainSection(blocks []plainBlock) {
	links := 512
	var render func(int)
	render = func(depth int) {
		for len(blocks) > 0 && blocks[0].depth >= depth {
			if blocks[0].depth > depth {
				rule := s.LightDark(s.Hex("#7095BE"), s.Hex("#729DCB"))
				if depth%2 == 1 {
					rule = s.LightDark(s.Hex("#9483B7"), s.Hex("#AC95D8"))
				}
				ui.Column().Style(wide, s.BorderWidth(0, 0, 0, 2), s.BorderColor(rule), s.PaddingLeft(10)).Children(func() { render(depth + 1) })
				continue
			}
			block := blocks[0]
			blocks = blocks[1:]
			paragraph := ui.RichText(func() { plainRuns(block.text, &links) }).Style(wide, v.font(16), s.LineHeight(1.5))
			if depth > 0 {
				paragraph.Style(s.TextColor(s.Palette.TextMuted))
			}
		}
	}
	render(0)
}
