package drafts

import (
	"errors"
	"time"

	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
)

// Timer schedules a debounce callback and returns its cancellation function.
type Timer func(delay time.Duration, fn func()) (cancel func())

// Snapshot returns the current draft fields and whether the content differs
// from the editor's opening state. The ID is assigned by the Editor.
type Snapshot func() (storage.Draft, bool)

type EventKind int

const (
	EventSaved EventKind = iota
	EventSaveFailed
	EventDeleteFailed
	EventDeleted
)

// Event is delivered on the editor's UI thread through EditorOptions.Post.
type Event struct {
	Kind          EventKind
	Err           error
	SetSaveError  bool
	WasRecovered  bool
	FailedVersion int
}

// EditorOptions connects one compose editor to the draft service without
// depending on a UI toolkit. Schedule and Post are supplied by the host window;
// all other functions are plain application callbacks.
type EditorOptions struct {
	Service   *Service
	ID        string
	Recovered bool
	Schedule  Timer
	Snapshot  Snapshot
	Sending   func() bool
	Available func() bool
	Post      func(func())
	Notify    func(Event)
	Report    func(error)
}

// Editor owns the local-draft lifecycle of one compose window: dirty versions,
// debounce timer, snapshots, serialized saves, deletes, and discarded state.
// It never imports a UI package and is safe to test with a fake timer.
type Editor struct {
	service   *Service
	schedule  Timer
	snapshot  Snapshot
	sending   func() bool
	available func() bool
	post      func(func())
	notify    func(Event)
	report    func(error)

	id        string
	recovered bool
	finished  bool
	mayClose  bool
	closed    bool

	version       int
	queuedVersion int
	savedVersion  int
	timer         func()
}

func NewEditor(opts EditorOptions) *Editor {
	e := &Editor{
		service: opts.Service, schedule: opts.Schedule, snapshot: opts.Snapshot,
		sending: opts.Sending, available: opts.Available, post: opts.Post, notify: opts.Notify,
		report: opts.Report,
		id:     opts.ID, recovered: opts.Recovered,
	}
	if e.available == nil {
		e.available = func() bool { return e.service != nil }
	}
	if e.sending == nil {
		e.sending = func() bool { return false }
	}
	if e.post == nil {
		e.post = func(fn func()) { fn() }
	}
	if e.notify == nil {
		e.notify = func(Event) {}
	}
	if e.report == nil {
		e.report = func(error) {}
	}
	return e
}

func (e *Editor) ID() string        { return e.id }
func (e *Editor) Recovered() bool   { return e.recovered }
func (e *Editor) Finished() bool    { return e.finished }
func (e *Editor) AllowClose() bool  { return e.mayClose }
func (e *Editor) Closed() bool      { return e.closed }
func (e *Editor) HasTimer() bool    { return e.timer != nil }
func (e *Editor) SavedVersion() int { return e.savedVersion }

// MarkRecovered marks a draft restored from storage. It is persisted even
// before the next edit because its content predates this window.
func (e *Editor) MarkRecovered() { e.recovered = true }

// SetID attaches a previously persisted draft ID during recovery. Call it
// before the editor is flushed for the first time.
func (e *Editor) SetID(id string) { e.id = id }

func (e *Editor) cancelTimer() {
	if e.timer != nil {
		e.timer()
		e.timer = nil
	}
}

func (e *Editor) scheduleSave() {
	if e.schedule == nil || !e.available() {
		return
	}
	cancel := e.schedule(e.service.Debounce(), func() {
		e.timer = nil
		e.Flush()
	})
	if cancel != nil {
		e.timer = cancel
	}
}

// Edited records a content change, invalidates older saves, and restarts the
// debounce timer. Forced paths (close, send, discard) call Flush directly.
func (e *Editor) Edited() {
	if e.finished || e.mayClose || e.closed {
		return
	}
	e.cancelTimer()
	e.version++
	if !e.available() || e.schedule == nil {
		return
	}
	e.scheduleSave()
}

// Reschedule applies a changed global debounce setting to an already pending
// timer without changing its version or forcing an immediate save.
func (e *Editor) Reschedule() {
	if e.timer == nil || e.finished || e.mayClose || e.closed {
		return
	}
	e.cancelTimer()
	if !e.available() || e.schedule == nil {
		return
	}
	e.scheduleSave()
}

// Flush queues a snapshot without blocking the caller. Save and delete
// completions are posted back through EditorOptions.Post.
func (e *Editor) Flush() {
	e.cancelTimer()
	if e.finished || e.mayClose || !e.available() || e.service == nil || e.snapshot == nil {
		return
	}
	rec, dirty := e.snapshot()
	if !e.recovered && !dirty {
		e.DeleteSaved()
		return
	}
	if e.id == "" {
		e.id = mc.NewID()
	}
	rec.ID = e.id
	version := e.version
	if version > e.queuedVersion {
		e.queuedVersion = version
	}
	ok := e.service.save(rec, func(_ storage.Draft, err error) {
		e.post(func() { e.completeSave(version, err) })
	})
	if !ok && !e.closed {
		e.notify(Event{Kind: EventSaveFailed, Err: errors.New("本地草稿存储已关闭"), FailedVersion: version})
	}
}

func (e *Editor) completeSave(version int, err error) {
	if e.finished {
		return
	}
	if err != nil {
		if !e.closed {
			e.notify(Event{Kind: EventSaveFailed, Err: err, FailedVersion: version})
		}
		return
	}
	if e.closed {
		return
	}
	if version > e.savedVersion {
		e.savedVersion = version
	}
	e.notify(Event{Kind: EventSaved, WasRecovered: e.recovered})
	if e.version > e.queuedVersion && e.timer == nil && !e.sending() {
		e.Edited()
	}
}

// DeleteSaved queues deletion of the persisted draft, if any. A failure is
// reported with SetSaveError so the editor can show it when still open.
func (e *Editor) DeleteSaved() {
	e.cancelTimer()
	if e.id == "" || e.service == nil {
		return
	}
	e.service.delete(e.id, func(err error) {
		if err == nil {
			e.post(func() {
				if !e.closed && !e.finished {
					e.notify(Event{Kind: EventDeleted})
				}
			})
			return
		}
		e.report(err)
		e.post(func() {
			e.notify(Event{Kind: EventDeleteFailed, Err: err, SetSaveError: true})
		})
	})
}

// Discard marks the editor finished, cancels pending timers, and queues
// deletion of its saved draft. A deletion failure is reported but the editor
// still remains discarded in this window.
func (e *Editor) Discard() {
	e.finished = true
	e.cancelTimer()
	if e.id == "" || e.service == nil {
		return
	}
	e.service.delete(e.id, func(err error) {
		if err == nil {
			return
		}
		e.report(err)
	})
}

// AllowClose marks the draft as intentionally closing (for example after a
// successful send).
func (e *Editor) MarkAllowClose() {
	e.mayClose = true
}

// MarkClosed cancels timers when the host view is torn down.
func (e *Editor) MarkClosed() {
	e.closed = true
	e.cancelTimer()
}
