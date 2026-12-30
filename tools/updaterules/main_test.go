package main

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestExtractRules(t *testing.T) {
	easy := easyRules(`.example.com/open/*$image
/mail.example.com/receipt?
.example.com/click/
.example.com/
||example.com^
@@||example.com/open/
.example.com/open/*$image,domain=other.example
.example.com/open/*/more
/banner.gif`)
	if !slices.Equal(easy, []string{".example.com /open/", "mail.example.com /receipt?"}) {
		t.Fatal(easy)
	}
	open := trockerRules(`export const DEFAULT_OPEN_TRACKERS = [
 '*://*.example.com/open/*', '*://example.com/*', '*://example.com/*/other*'
 ];
 export const DEFAULT_CLICK_TRACKERS = ['*://example.com/click/*'];`)
	if !slices.Equal(open, []string{"*.example.com /open/"}) {
		t.Fatal(open)
	}
}

func TestConvertPinnedSource(t *testing.T) {
	data := []byte(".example.com/z/\n.example.com/a/\n.example.com/z/")
	s := sources[0]
	if _, err := s.convert(data); err == nil {
		t.Fatal("accepted wrong digest")
	}
	s.sha = fmt.Sprintf("%x", sha256.Sum256(data))
	out, err := s.convert(data)
	if err != nil || !strings.HasSuffix(string(out), ".example.com /a/\n.example.com /z/\n") || !strings.Contains(string(out), s.notice) || !strings.Contains(string(out), s.sha) {
		t.Fatal(err, string(out))
	}
}
