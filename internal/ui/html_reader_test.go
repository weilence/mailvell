package ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	mc "github.com/weilence/mailvell/internal/mailcore"
)

func syntheticReader(n int) readerSnapshot {
	s := readerSnapshot{Thread: 1, Selected: 1, Focus: 1, Scale: 1}
	for i := 1; i <= n; i++ {
		item := readerItem{ID: i, Row: mc.Summary{Subject: "Test", From: "Alex <user@example.org>", To: "Team <team@example.org>", Seen: true}}
		if i == 1 {
			item.Open = true
			item.Message = &mc.Message{HTML: "<p>Hello</p>"}
		}
		s.Items = append(s.Items, item)
	}
	return s
}

// Structural budgets apply on any machine, regardless of timer resolution.
func TestReaderIncrementalBudget(t *testing.T) {
	for _, n := range []int{1, 27, 500} {
		s := syntheticReader(n)
		initial, prev, _ := s.patch(nil)
		if len(initial.Order) != n || len(initial.Cards) != n {
			t.Fatal("incomplete first render")
		}
		copyOfMessage := *s.Items[0].Message
		s.Items[0].Message = &copyOfMessage
		repeat, _, _ := s.patch(prev)
		if !repeat.unchanged(prev) {
			t.Fatal("duplicate patch")
		}
		s.Focus++
		focus, _, _ := s.patch(prev)
		if focus.unchanged(prev) || len(focus.Cards) != 0 || focus.Order != nil {
			t.Fatal("navigation rebuilt content")
		}
		s.Items[n-1].Row.Preview = "Updated"
		p, _, links := s.patch(prev)
		b, err := json.Marshal(p)
		if err != nil || len(b) > 1024 || p.Order != nil || len(p.Cards) != 1 || p.Cards[0].ID != n || p.Cards[0].Body != nil || len(links) > 0 {
			t.Fatal("one header update exceeded budget", n, len(b), err)
		}
		clearPatch, _, _ := (readerSnapshot{}).patch(prev)
		if clearPatch.Order == nil || len(clearPatch.Order) != 0 {
			t.Fatal("empty selection did not remove previous DOM")
		}
	}
}

func TestReaderCoalescing(t *testing.T) {
	updates := make(chan readerSnapshot, 1)
	hit := syntheticReader(1)
	pending := syntheticReader(1)
	pending.Items[0].Message = nil
	queueReaderUpdate(updates, pending)
	select {
	case header := <-updates:
		if header.Selected != 1 || header.Items[0].Message != nil {
			t.Fatal("missing header")
		}
	default:
		t.Fatal("delayed header")
	}
	queueReaderUpdate(updates, pending)
	queueReaderUpdate(updates, hit)
	if len(updates) != 1 || (<-updates).Items[0].Message == nil {
		t.Fatal("body was delayed")
	}
	queueReaderUpdate(updates, hit)
	queueReaderUpdate(updates, readerSnapshot{})
	if len(updates) != 1 || (<-updates).Thread != 0 {
		t.Fatal("stale selection")
	}
}

func BenchmarkReaderPatch(b *testing.B) {
	for _, n := range []int{1, 27, 500} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			s := syntheticReader(n)
			_, prev, _ := s.patch(nil)
			b.ReportAllocs()
			var size int
			for b.Loop() {
				s.Items[n-1].Row.Seen = !s.Items[n-1].Row.Seen
				p, next, _ := s.patch(prev)
				data, err := json.Marshal(p)
				if err != nil {
					b.Fatal(err)
				}
				size = len(data)
				prev = next
			}
			b.ReportMetric(float64(size), "wire-B/op")
		})
	}
}

func TestReaderSwapScope(t *testing.T) {
	s := syntheticReader(1)
	s.scope = Key{Box: "test-account", Folder: "private-folder", Validity: 3}
	_, prev, _ := s.patch(nil)
	for _, scope := range []Key{s.scope, {Box: "second-account", Folder: s.scope.Folder, Validity: 3}, {Box: s.scope.Box, Folder: "other-folder", Validity: 3}, {Box: s.scope.Box, Folder: s.scope.Folder, Validity: 4}} {
		next := s
		next.scope = scope
		patch, _, _ := next.patch(prev)
		if patch.Reset != (scope != s.scope) {
			t.Fatal("incorrect mailbox boundary")
		}
		data, err := json.Marshal(patch)
		if err != nil || strings.Contains(string(data), scope.Box) || strings.Contains(string(data), scope.Folder) {
			t.Fatal("mailbox identity crossed the bridge", err)
		}
	}
}
