package drafts

import (
	"context"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/mailcache"
)

type fakeTimers struct {
	next   int
	timers map[int]func()
	delay  time.Duration
}

func newFakeTimers() *fakeTimers {
	return &fakeTimers{timers: make(map[int]func())}
}

func (f *fakeTimers) schedule(delay time.Duration, fn func()) func() {
	f.next++
	id := f.next
	f.delay = delay
	f.timers[id] = fn
	return func() { delete(f.timers, id) }
}

func (f *fakeTimers) fireAll() {
	pending := make([]func(), 0, len(f.timers))
	for id, fn := range f.timers {
		pending = append(pending, fn)
		delete(f.timers, id)
	}
	for _, fn := range pending {
		fn()
	}
}

func TestEditorDebouncesPersistsAndDeletes(t *testing.T) {
	saves := make(chan mailcache.Draft, 4)
	deletes := make(chan string, 4)
	events := make(chan Event, 8)
	service := NewService(Backend{
		Save: func(ctx context.Context, d mailcache.Draft) (mailcache.Draft, error) {
			saves <- d
			return d, nil
		},
		Delete: func(ctx context.Context, id string) error {
			deletes <- id
			return nil
		},
	}, func() time.Duration { return 750 * time.Millisecond })
	defer service.Stop(nil)

	timers := newFakeTimers()
	body := "第一版"
	dirty := true
	editor := NewEditor(EditorOptions{
		Service:  service,
		Schedule: timers.schedule,
		Snapshot: func() (mailcache.Draft, bool) {
			return mailcache.Draft{Subject: "主题", Body: body}, dirty
		},
		Notify: func(ev Event) { events <- ev },
	})
	editor.Edited()
	if len(timers.timers) != 1 || timers.delay != 750*time.Millisecond {
		t.Fatalf("autosave debounce = %v with %d timers", timers.delay, len(timers.timers))
	}
	timers.fireAll()
	first := receive(t, saves, "first save")
	if first.ID == "" || first.Body != "第一版" {
		t.Fatalf("first saved draft = %+v", first)
	}
	if ev := receive(t, events, "first save result"); ev.Kind != EventSaved {
		t.Fatalf("first result = %+v", ev)
	}

	body = "第二版"
	editor.Edited()
	timers.fireAll()
	second := receive(t, saves, "second save")
	if second.ID != first.ID || second.Body != "第二版" {
		t.Fatalf("second saved draft = %+v, want id %s", second, first.ID)
	}
	if ev := receive(t, events, "second save result"); ev.Kind != EventSaved {
		t.Fatalf("second result = %+v", ev)
	}

	// Returning to the opening content deletes the saved copy instead of
	// persisting an unchanged draft.
	dirty = false
	editor.Edited()
	timers.fireAll()
	if id := receive(t, deletes, "clean-draft delete"); id != first.ID {
		t.Fatalf("deleted id = %q, want %q", id, first.ID)
	}

	// A discard cancels the pending timer, marks the editor finished, and
	// deletes the persisted draft.
	body = "第三版"
	dirty = true
	editor.Edited()
	editor.Discard()
	if len(timers.timers) != 0 || !editor.Finished() {
		t.Fatal("discard left an autosave timer or did not finish the editor")
	}
	if id := receive(t, deletes, "discard delete"); id != first.ID {
		t.Fatalf("discard deleted id = %q, want %q", id, first.ID)
	}
	editor.Edited()
	if len(timers.timers) != 0 {
		t.Fatal("finished editor scheduled another autosave")
	}
}
