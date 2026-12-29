package ui

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
)

// HeadlessCard is an immutable observation of a card plus the same input
// commands the WebView would send. No HTML or fallback UI is constructed.
type HeadlessCard struct {
	Key                   Key
	Open, Selected, Retry bool
	Body                  string
	Toggle, Viewed        func()
}

func (v *View) HeadlessCards() []HeadlessCard { return slices.Clone(v.headless) }

func (c *conversation) observeCards(host *ui.Context, s readerSnapshot) []HeadlessCard {
	var result []HeadlessCard
	for i, card := range s.Items {
		command := func(action string, n int) func() {
			text := fmt.Sprintf("mailvell:%d:%s:%d", card.ID, action, n)
			return func() {
				host.Post(func() {
					if c.ctx != nil && c.ctx.Err() == nil {
						c.command(text)
					}
				})
			}
		}
		item := HeadlessCard{Key: c.cards[i].row.Key, Open: card.Open, Selected: s.Selected == card.ID, Retry: card.Retry,
			Toggle: command("toggle", 0), Viewed: command("viewed", s.Focus)}
		if card.Message != nil {
			item.Body = card.Message.Body
		}
		result = append(result, item)
	}
	return result
}
