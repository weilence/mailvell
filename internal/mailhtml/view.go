package mailhtml

import (
	"errors"
	"os"
	"runtime"
	"sync/atomic"

	"github.com/egoist/mygo"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

var usedWebView atomic.Bool

// ExitAfterRun is called only after the desktop event loop and all application
// cleanup (including deferred database closes) have returned successfully.
// On Windows with MyGo beta.16, terminating on the WebView2 UI thread can
// fail fast (0xc0000409) even with an empty, already destroyed WebView.
// Keep that thread parked while a different thread performs normal process exit.
func ExitAfterRun() {
	if runtime.GOOS == "windows" && usedWebView.Load() {
		runtime.LockOSThread()
		go os.Exit(0)
		select {}
	}
}

// A private reader session sets the upper bound on network access. Each
// sandboxed message further restricts image access through its own CSP.
// Windows WebView2 does not intercept WebSockets. The leading CSP also
// denies scripts and all connection APIs.
func NewView(proxy mc.ImageProxySettings) (*mygo.WebView, error) {
	// NativeHandle can trigger the first frame before the window factory
	// returns. Resolve the owner from the view being built, even on that frame.
	win := mygo.CurrentWindow()
	if win == nil {
		return nil, errors.New("native HTML preview is unavailable")
	}
	opts := mygo.SessionOptions{Ephemeral: true}
	id := "mailvell-local"
	rules := `[{"trigger":{"url-filter":".*"},"action":{"type":"block"}},
 {"trigger":{"url-filter":"^about:blank","resource-type":["document"]},"action":{"type":"ignore-previous-rules"}},
 {"trigger":{"url-filter":"^about:srcdoc","resource-type":["document"]},"action":{"type":"ignore-previous-rules"}},
 {"trigger":{"url-filter":"^data:","resource-type":["image","document"]},"action":{"type":"ignore-previous-rules"}}`
	if proxy.Validate() == nil {
		if proxy.Mode == mc.ImageProxyManual {
			opts.Proxy = &mygo.SessionProxyConfig{HTTPProxy: proxy.URL}
		}
		id = "mailvell-images"
		rules += `,{"trigger":{"url-filter":"^https?://","resource-type":["image"]},"action":{"type":"ignore-previous-rules"}},
 {"trigger":{"url-filter":".*"},"action":{"type":"block-cookies"}}`
	}
	list, err := mygo.CompileContentRules(id, rules+"]")
	if err != nil {
		return nil, err
	}
	session, err := mygo.NewSessionWithOptions(opts)
	if err != nil {
		return nil, err
	}
	usedWebView.Store(true)
	return win.NewWebView(mygo.WebViewOptions{
		URL: "about:blank", BackgroundColor: "light-dark(#ffffff, #18181b)",
		Page: mygo.PageOptions{Untrusted: true, DevTools: mygo.DevToolsDisabled, Session: session, ContentRules: []*mygo.ContentRules{list}},
	})
}

// Navigation only returns a destination for a gesture on a link belonging
// to this exact document. The WebView itself never follows external links.
func (d Document) Navigation(e *mygo.NavigateEvent) string {
	if !e.UserInitiated && PreviewNavigation(e.URL, d.HTML) {
		return ""
	}
	e.PreventDefault()
	if !e.UserInitiated {
		return ""
	}
	return d.Links[e.URL]
}
