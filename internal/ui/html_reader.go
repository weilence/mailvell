package ui

import (
	"context"
	"math"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/mailhtml"
)

func (v *View) htmlPreview(k Key, m *mailcore.Message, images *ui.Signal[bool]) {
	host := ui.Current()
	// Keep the last layout while the replacement WebView loads its own
	// document and images under the new permission policy.
	initial := v.imageHeights[k]
	if initial == 0 {
		initial = 160
	}
	height := ui.NewSignal(initial)
	ui.OnCleanup(func() {
		if images.Peek() || m.RemoteImagesAllowed {
			v.imageHeights[k] = height.Peek()
		}
	})
	type options struct {
		allow, dark bool
		proxy       mailcore.ImageProxySettings
	}
	ui.DynamicOn(func() options {
		cfg := v.state.Config.Get()
		return options{m.RemoteImagesAllowed || images.Get() || cfg.AllowsRemoteImages(k.Box, m.Summary.From), host.Theme().Dark, cfg.EffectiveImageProxy()}
	}, func(o options) {
		invalidProxy := o.allow && o.proxy.Validate() != nil
		allow := o.allow && !invalidProxy
		doc, err := mailhtml.Render(m.HTML, m.InlineImages, allow, o.dark)
		if err == nil && v.actions.NewHTMLView != nil {
			if doc.Remote {
				if invalidProxy {
					ui.Text("图片代理配置不受支持，请在网络与代理中重新设置。").Style(v.muted())
				} else if !allow {
					v.remotePicturesNotice(k, m.Summary.From, func() {
						if v.actions.GrantImages != nil {
							v.actions.GrantImages(k)
						}
						images.Set(true)
					})
				}
			}
			web, err := v.actions.NewHTMLView(allow, o.proxy)
			if err == nil && web != nil {
				v.mountHTML(web, doc, m, o.dark, height)
				return
			}
		}
		ui.Text("HTML 预览不可用，显示纯文本").Style(v.muted())
		v.plainBody(m.Body)
	})
}

func (v *View) mountHTML(web *mygo.WebView, doc mailhtml.Document, m *mailcore.Message, dark bool, height *ui.Signal[float32]) {
	host := ui.Current()
	life, cancel := context.WithCancel(context.Background())
	ui.OnCleanup(func() { cancel(); web.Destroy() })
	page := web.Page()
	failed := ui.NewSignal(false)
	ready := false
	generation := 0

	measured := false
	measure := func() {
		if !ready || life.Err() != nil {
			return
		}
		generation++
		seq := generation
		go func() {
			// Let the native web view catch up with the new layout first.
			select {
			case <-life.Done():
				return
			case <-time.After(80 * time.Millisecond):
			}
			ctx, stop := context.WithTimeout(life, 5*time.Second)
			defer stop()
			// This constant is our own layout measurement, not sender code.
			value, e := page.EvalContext(ctx, "Math.max(document.body.getBoundingClientRect().height,document.body.scrollHeight)")
			h, ok := value.(float64)
			if e != nil || !ok || math.IsNaN(h) || math.IsInf(h, 0) || h <= 0 || h > 100000 {
				return
			}
			host.Post(func() {
				if life.Err() == nil && seq == generation {
					measured = true
					failed.Set(false)
					height.Set(float32(math.Ceil(h)) + 2)
				}
			})
		}()
	}
	page.OnDidFinishLoad(func() {
		host.Post(func() {
			if life.Err() == nil {
				ready = true
				measure()
			}
		})
	})
	page.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if dest := doc.Navigation(e); dest != "" {
			host.Post(func() {
				if life.Err() == nil {
					host.OpenURL(dest)
				}
			})
		}
	})
	ui.Show(failed.Get, func() {
		ui.Text("HTML 预览加载失败，显示纯文本").Style(v.muted())
		v.plainBody(m.Body)
	}, func() {
		el := ui.WebView(web).Label("HTML 邮件正文").Style(wide, s.Height(height.Get))
		size := el.Size()
		ui.Watch(func() float32 { return size.Get().Width }, func(w, prev float32) {
			if w > 0 && w != prev {
				measure()
			}
		})
	})
	if dark {
		_ = web.SetBackgroundColor("#18181b")
	} else {
		_ = web.SetBackgroundColor("#ffffff")
	}
	page.LoadHTML(doc.HTML, "")
	go func() {
		select {
		case <-life.Done():
			return
		case <-time.After(8 * time.Second):
		}
		host.Post(func() {
			if life.Err() == nil && !measured {
				failed.Set(true)
			}
		})
	}()
}

// The privacy notice is a full-width banner between the message metadata and
// the HTML body. It vanishes when the user permits network images.
func (v *View) remotePicturesNotice(k Key, from string, load func()) {
	foreground := s.TextColor(s.LightDark(s.Hex("#674500"), s.Hex("#F6D891")))
	background := s.Background(s.LightDark(s.Hex("#FFF3D4"), s.Hex("#40341E")))
	border := s.BorderColor(s.LightDark(s.Hex("#E9D3A0"), s.Hex("#67532D")))
	actionStyle := s.Of(flat, foreground, v.font(13), s.FontWeight(s.Bold), s.Height(30), s.PaddingX(8),
		s.Hover(s.Background(s.LightDark(s.Hex("#F4E3B8"), s.Hex("#594727")))))

	ui.Row().Label("远程图片提示").Style(wide, s.Align(s.Center), s.Wrap(true), s.Gap(6), s.Padding(8, 10), s.Radius(8), s.BorderWidth(1), border, background).Children(func() {
		ui.Icon(glyph("M12 3 L20 6 V12 C20 17 16 20 12 22 C8 20 4 17 4 12 V6 Z M12 8 V13 M12 16 h.01")).Style(foreground, s.FontSize(18))
		ui.Text("远程图片未加载").
			Style(foreground, v.font(13), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(120))
		ui.Button("加载图片").Style(actionStyle).
			Tooltip("记住这封邮件的图片授权，直到正文缓存被清除。每次打开时图片服务器都可能获知你的 IP 地址和阅读行为。").
			OnClick(load)
		if v.actions.SetImageSender != nil && mailcore.ImageSenderAddress(from) != "" {

			ui.Button("始终允许此发件人").Style(actionStyle).
				Disabled(v.state.Locked).
				Tooltip("对 " + mailcore.ImageSenderAddress(from) + " 保存远程图片例外；发件地址可能被冒用。可在邮件隐私设置中移除。").
				OnClick(func() { v.actions.SetImageSender(k.Box, from, true) })
		}
	})
}
