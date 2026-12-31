package ui

import (
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// The conversation outlives individual browser instances. Reconnect a new
// surface with a complete snapshot, never a delta from the discarded DOM.
func (c *conversation) surface() {
	v := c.view
	if v.actions.NewReaderView == nil {
		// Reserve the native surface in controller-only tests.
		ui.Box().Style(wide, grow)
		host := ui.Current()
		ui.OnCleanup(func() { v.headless = nil })
		c.send = func(s readerSnapshot) {
			v.headless = c.observeCards(host, s)
			if s.Thread == 0 {
				c.displayedSubject.Set("")
			} else {
				c.showSubject(s.Thread)
			}
		}
		return
	}
	var latest readerSnapshot
	var deliver func(readerSnapshot)
	// MyGo may mount the replacement before running the old cleanup.
	var generation int
	c.send = func(s readerSnapshot) {
		latest = s
		if deliver != nil {
			deliver(s)
		}
	}
	ui.DynamicOn(func() mc.ImageProxySettings { return v.state.Config.Get().EffectiveImageProxy() }, func(proxy mc.ImageProxySettings) {
		const unavailable = 2 // initial launch plus one automatic restart
		attempt := ui.NewSignal(0)
		host := ui.Current()
		ui.DynamicOn(attempt.Get, func(n int) {
			generation++
			current := generation
			deliver = nil
			alive := true
			ui.OnCleanup(func() {
				alive = false
				if current == generation {
					deliver = nil
				}
			})
			valid := func() bool { return alive && current == generation && attempt.Peek() == n }
			if n == unavailable {
				v.readerError(func() { c.unavailable.Set(false); attempt.Set(0) })
				return
			}
			fail := func() {
				if !valid() {
					return
				}
				v.state.readerReady.Set(false)
				c.displayedSubject.Set("")
				c.unavailable.Set(n+1 == unavailable)
				attempt.Set(n + 1)
			}
			web, err := v.actions.NewReaderView()
			if err != nil || web == nil {
				host.Post(fail)
				return
			}
			send := c.mount(web, proxy, fail)
			host.Post(func() {
				if !valid() {
					return
				}
				v.state.readerReady.Set(false)
				c.unavailable.Set(false)
				c.displayedSubject.Set("")
				deliver = send
				if latest.Thread != 0 {
					snapshot := latest
					pos := v.state.BodyPosition.Peek()
					if card := c.find(pos.Key); card != nil {
						snapshot.resume = &readerAnchor{ID: card.id, Offset: int(max(0, min(pos.Offset, 1e7)))}
					}
					send(snapshot)
				}
			})
		})
	})
}

func (v *View) readerError(retry func()) {
	ui.Column().Style(wide, grow, s.Align(s.Center), s.Justify(s.Center), s.Gap(12), s.Padding(24)).Children(func() {
		ui.Text("邮件阅读器暂时不可用").Style(v.heading())
		hint := "请重试。若问题持续，请更新系统的网页组件并重启应用。"
		switch runtime.GOOS {
		case "windows":
			hint = "若重试后仍无法打开，请安装或修复 Microsoft Edge WebView2 运行时，然后重启应用。"
		case "darwin":
			hint = "若重试后仍无法打开，请通过系统设置更新 macOS，然后重启应用。"
		}
		ui.Text(hint).Style(v.muted(), wide)
		ui.PrimaryButton("重试阅读器").OnClick(retry)
		if runtime.GOOS == "windows" {
			ui.Link("获取 WebView2 运行时", "https://developer.microsoft.com/microsoft-edge/webview2/")
		}
	})
}
