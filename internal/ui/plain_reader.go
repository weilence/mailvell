package ui

import (
	"strings"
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
