package mailcore

import (
	"strings"
)

// PreviewText condenses decoded body text into one line for list previews.
// Quoted lines and the attribution line of a reply are left out so the
// preview shows the new text. The result is at most 140 runes.
func PreviewText(body string) string {
	var lines []string
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, ">") || strings.HasSuffix(line, "写道：") {
			continue
		}
		lines = append(lines, line)
	}
	text := strings.Join(strings.Fields(strings.Join(lines, " ")), " ")
	if r := []rune(text); len(r) > 140 {
		text = string(r[:140]) + "…"
	}
	return text
}
