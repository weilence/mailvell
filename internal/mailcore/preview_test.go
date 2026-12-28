package mailcore

import (
	"strings"
	"testing"
)

func TestPreviewText(t *testing.T) {
	body := "\n\n2026-12-14 09:30  June <june@example.org> 写道：\n> 引用内容\n\n  这是   新内容。 \n\n第二段\t内容\n"
	if got := PreviewText(body); got != "这是 新内容。 第二段 内容" {
		t.Fatalf("unexpected preview %q", got)
	}
	long := PreviewText(strings.Repeat("长", 200))
	if r := []rune(long); len(r) != 141 || !strings.HasSuffix(long, "…") {
		t.Fatalf("preview was not limited: %d runes", len(r))
	}
}
