package ui

import (
	"regexp"
	"strings"

	"github.com/weilence/mailvell/internal/mail/html"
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
// cannot produce an arbitrarily deep or large render tree.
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
