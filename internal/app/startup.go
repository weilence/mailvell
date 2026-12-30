package app

import (
	"errors"
	"fmt"
	"runtime"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/vault"
)

type startupAction int

const (
	retryStartup startupAction = iota
	choosePlain
	migrateProfile
	cancelMigration
)

type migrationFailure struct{ cause error }

func (e *migrationFailure) Error() string {
	return "迁移失败，原数据已保留。请检查剩余磁盘空间、系统凭证服务和邮件文件是否完整。"
}
func (e *migrationFailure) Unwrap() error { return e.cause }

func serviceHint() string {
	switch runtime.GOOS {
	case "windows":
		return "请检查 Windows 凭据管理器。"
	case "darwin":
		return "请解锁 macOS 登录钥匙串。"
	default:
		return "请启动并解锁支持 Secret Service 的密钥环，例如 GNOME Keyring。"
	}
}

type startupPrompt struct {
	title, message, detail string
	plain, migration       bool
}

func promptFor(err error) startupPrompt {
	p := startupPrompt{title: "无法打开 Mailvell", message: "请检查本地配置和缓存目录是否可读写，然后重试。", detail: err.Error()}
	var failure *migrationFailure
	switch {
	case errors.As(err, &failure):
		p.title = "无法完成本地数据迁移"
		p.message = failure.Error()
		p.detail = failure.cause.Error()
		p.migration = true
	case errors.Is(err, vault.ErrProvision):
		p.title = "无法创建本地加密密钥"
		p.message = serviceHint() + " 可以重试，或选择使用明文存储。"
		p.plain = true
	case errors.Is(err, vault.ErrLocked):
		p.title = "无法解锁本地数据"
		p.message = serviceHint() + " 请使用原系统账户和密钥引用。未解锁前无法关闭加密，请勿删除已有文件。"
		if errors.Is(err, vault.ErrReference) {
			p.message = "本地密钥引用缺失或损坏。请恢复原配置目录中的 keyref，勿删除已有邮件。"
		}
		if errors.Is(err, vault.ErrMismatch) {
			p.message = "本地密钥缺失或不匹配。请恢复原系统账户中的密钥和对应的 keyref，勿删除已有邮件。"
		}
	case errors.Is(err, errMigration):
		p.title = "正在准备迁移本地数据"
		p.message = "请勿关闭应用。"
	case errors.Is(err, errRequest), errors.Is(err, errDatabase), errors.Is(err, errConfig), errors.Is(err, errBusy):
		p.message = err.Error()
	}
	return p
}

type startupWindow struct {
	busy bool
	open func(startupAction, func(int, int)) (*startupData, error)
	done func(*startupData)
	exit func()
}

func showStartup(l *launcher, initial error, ready func(*startupData)) {
	var w *mygo.Window
	screen := &startupWindow{open: l.open, exit: mygo.App.Quit, done: func(d *startupData) { ready(d); w.Close() }}
	w = mygo.NewWindow(mygo.WindowOptions{Title: "Mailvell · 本地存储", Width: 580, Height: 355, MinWidth: 520, MinHeight: 330, Content: ui.View(func() { screen.render(initial) })})
	w.OnClose(func(e *mygo.CloseEvent) {
		if screen.busy {
			e.PreventDefault()
		}
	})
	w.OnClosed(func() {
		if len(mygo.Windows()) == 0 {
			mygo.App.Quit()
		}
	})
}

func (w *startupWindow) render(initial error) {
	host := ui.Current()
	msg := ui.NewSignal(promptFor(initial))
	progress := ui.NewSignal("")
	details := ui.NewSignal(false)
	confirm := ui.NewSignal(false)
	var run func(startupAction)
	run = func(action startupAction) {
		if w.busy {
			return
		}
		w.busy = true
		details.Set(false)
		progress.Set("正在打开本地数据…")
		if action == migrateProfile {
			progress.Set("正在迁移本地数据，请勿关闭应用…")
		}
		go func() {
			data, err := w.open(action, func(n, total int) {
				host.Post(func() { progress.Set(fmt.Sprintf("正在迁移原信和附件 · %d / %d", n, total)) })
			})
			host.Post(func() {
				w.busy = false
				if errors.Is(err, errMigration) {
					run(migrateProfile)
					return
				}
				if err != nil {
					msg.Set(promptFor(err))
					progress.Set("")
					return
				}
				w.done(data)
			})
		}()
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(26), s.Gap(16), s.Background(s.Palette.Background)).Children(func() {
		ui.Dynamic(func() {
			if status := progress.Get(); status != "" {
				ui.Text(status).Style(s.FontSize(18), s.FontWeight(s.Bold))
				ui.Text("完成后将自动打开邮箱。").Style(s.TextColor(s.Palette.TextMuted))
				return
			}
			p := msg.Get()
			ui.Text(p.title).Style(s.FontSize(21), s.FontWeight(s.Bold))
			ui.Text(p.message).Style(s.Width(s.Fill))
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Show(details.Get, func() { ui.Text(p.detail).Style(s.Width(s.Fill), s.TextColor(s.Palette.TextMuted)).Selectable() })
			})
			ui.Row().Style(s.Gap(10)).Children(func() {
				ui.Button("重试").OnClick(func() {
					if p.migration {
						run(migrateProfile)
					} else {
						run(retryStartup)
					}
				})
				if p.plain {
					ui.Button("使用明文存储").OnClick(func() { confirm.Set(true) })
				}
				if p.migration {
					ui.Button("取消迁移并打开原数据").OnClick(func() { run(cancelMigration) })
				}
				ui.Button("详细信息").OnClick(func() { details.Set(!details.Peek()) })
				ui.Button("退出").OnClick(w.exit)
			})
		})
		ui.AlertDialog(confirm, "使用明文存储？", "邮件、草稿、附件、邮箱密码、授权码和 OAuth 刷新令牌将明文保存在本机，能读取文件的程序可能获得邮箱访问权限。以后可在设置的「存储与缓存」中开启加密。", ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "确认使用明文", Destructive: true, OnClick: func() { run(choosePlain) }})
	})
	if errors.Is(initial, errMigration) {
		host.Post(func() { run(migrateProfile) })
	}
}
