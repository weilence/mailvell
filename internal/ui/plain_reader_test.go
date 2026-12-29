package ui

import (
	"slices"
	"strings"
	"testing"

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
	card, links := renderBody(readerItem{Message: &mc.Message{Body: body}}, false)
	if !slices.Equal(links, []string{url, "https://www.example.org", "http://example.org/help"}) || card.Plain[3].Depth != 3 {
		t.Fatal(links, card.Plain)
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
	blocks := plainBlocks(body)
	if blocks[0].depth != 0 || !strings.Contains(blocks[0].text, "写道") || blocks[len(blocks)-1].depth != 3 {
		t.Fatal(blocks)
	}
}
