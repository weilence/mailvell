package app

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// testNativeWindow is a headless native window adapter. It records the
// production window options (parent, modality, title, size), runs the same
// OnClose/OnClosed lifecycle, and creates a MyGo Tester lazily for its view.
type testNativeWindow struct {
	host       *testWindowHost
	spec       windowSpec
	destroyed  bool
	tester     *ui.Tester
	children   []*testNativeWindow
	onClose    []func(*mygo.CloseEvent)
	onClosed   []func()
	focusCount int
	minimized  int
	closeCalls int
	lastClose  *mygo.CloseEvent
}

func (w *testNativeWindow) raw() *mygo.Window { return nil }
func (w *testNativeWindow) Focus() {
	if !w.destroyed {
		w.focusCount++
	}
}
func (w *testNativeWindow) Minimize() {
	if !w.destroyed {
		w.minimized++
	}
}
func (w *testNativeWindow) IsDestroyed() bool { return w.destroyed }
func (w *testNativeWindow) OnClose(fn func(*mygo.CloseEvent)) func() {
	w.onClose = append(w.onClose, fn)
	return func() {}
}
func (w *testNativeWindow) OnClosed(fn func()) func() {
	w.onClosed = append(w.onClosed, fn)
	return func() {}
}

// Close fires the close event and destroys the window only when no listener
// prevented it, matching MyGo's Window.Close/OnClose contract.
func (w *testNativeWindow) Close() {
	if w.destroyed {
		return
	}
	w.closeCalls++
	e := &mygo.CloseEvent{}
	w.lastClose = e
	callbacks := append([]func(*mygo.CloseEvent){}, w.onClose...)
	for _, fn := range callbacks {
		fn(e)
	}
	if e.DefaultPrevented() {
		return
	}
	w.destroy()
}

func (w *testNativeWindow) destroy() {
	if w.destroyed {
		return
	}
	w.destroyed = true
	// MyGo destroys owned child windows before the owner's OnClosed fires.
	for _, child := range append([]*testNativeWindow{}, w.children...) {
		if !child.destroyed {
			child.destroy()
		}
	}
	if w.tester != nil {
		w.tester.Close()
	}
	callbacks := append([]func(){}, w.onClosed...)
	for _, fn := range callbacks {
		fn()
	}
}

// testerNow builds the window's view after the creation call returns, like
// MyGo running a new window's first frame on the event loop.
func (w *testNativeWindow) testerNow() *ui.Tester {
	if w.tester == nil {
		if w.destroyed {
			w.host.t.Fatalf("cannot open a tester for destroyed window %q", w.spec.title)
		}
		if w.spec.content == nil {
			w.host.t.Fatalf("window %q has no content", w.spec.title)
		}
		w.tester = ui.NewTester(w.spec.content, float32(w.spec.width), float32(w.spec.height))
		w.tester.Frame()
	}
	return w.tester
}

type testWindowHost struct {
	t       *testing.T
	main    *testNativeWindow
	windows []*testNativeWindow
}

func installTestWindows(t *testing.T, a *app) *testWindowHost {
	t.Helper()
	h := &testWindowHost{t: t}
	h.main = &testNativeWindow{host: h, spec: windowSpec{title: "Mailvell", width: 1280, height: 820}}
	a.mainWin = h.main
	h.main.OnClosed(func() { a.mainClosed(h.main) })
	a.newWindow = func(spec windowSpec) nativeWindow {
		w := &testNativeWindow{host: h, spec: spec}
		h.windows = append(h.windows, w)
		if parent, ok := spec.parent.(*testNativeWindow); ok {
			parent.children = append(parent.children, w)
		}
		return w
	}
	t.Cleanup(func() {
		for _, w := range h.windows {
			if w.tester != nil {
				w.tester.Close()
			}
		}
	})
	return h
}

func (h *testWindowHost) last() *testNativeWindow {
	if len(h.windows) == 0 {
		h.t.Fatal("no child window was opened")
	}
	return h.windows[len(h.windows)-1]
}

func (h *testWindowHost) lastTester() *ui.Tester {
	return h.last().testerNow()
}

func (h *testWindowHost) count() int { return len(h.windows) }

func (h *testWindowHost) byTitle(title string) *testNativeWindow {
	for i := len(h.windows) - 1; i >= 0; i-- {
		if h.windows[i].spec.title == title {
			return h.windows[i]
		}
	}
	return nil
}

// closeFromTitleBar models the native macOS button or clicks the custom one.
func (w *testNativeWindow) closeFromTitleBar(t *testing.T, label string) {
	t.Helper()
	if !w.spec.frameless {
		if _, ok := w.testerNow().Find(label); ok {
			t.Fatalf("duplicate window control %q", label)
		}
		w.Close()
		return
	}
	if err := w.testerNow().Click(label); err != nil {
		t.Fatal(err)
	}
}
