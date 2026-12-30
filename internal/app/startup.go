package app

import (
	"errors"
	"fmt"
	"path/filepath"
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
	newEncryptedProfile
	restoreProfile
)

var errRecovery = errors.New("未完成本地数据恢复")
var errPickCanceled = errors.New("已取消选择备份")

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
	title, message, detail   string
	plain, migration, locked bool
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
	case errors.Is(err, errRecovery):
		p.locked = true
		p.title = "无法切换本地数据"
		p.message = err.Error()
	case errors.Is(err, vault.ErrLocked):
		p.locked = true
		p.title = "无法解锁本地数据"
		p.message = serviceHint() + " 请确认正在使用原系统账户，再选择「恢复」。"
		if errors.Is(err, vault.ErrReference) {
			p.message = "本地密钥引用缺失或损坏。请恢复原密钥引用，或选择与原密钥匹配的本地备份。"
		}
		if errors.Is(err, vault.ErrMismatch) {
			p.message = "系统钥匙串中的主密钥缺失或不匹配。找回原密钥后，可以选择「恢复」。"
		}
		p.message += " 如果无法找回原密钥，可以备份旧文件并重新开始。"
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
	screen := &startupWindow{open: func(action startupAction, progress func(int, int)) (*startupData, error) {
		if action == restoreProfile {
			dirs, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "选择 Mailvell 本地备份目录", Directory: true, DefaultPath: filepath.Dir(l.root.Config), ButtonLabel: "备份当前数据并恢复"})
			if err != nil {
				return nil, fmt.Errorf("%w：无法选择备份目录", errRecovery)
			}
			if len(dirs) == 0 {
				return nil, errPickCanceled
			}
			l.restoreFrom = dirs[0]
			defer func() { l.restoreFrom = "" }()
		}
		return l.open(action, progress)
	}, exit: mygo.App.Quit, done: func(d *startupData) { ready(d); w.Close() }}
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
	recoverOptions := ui.NewSignal(false)
	confirmNew := ui.NewSignal(false)
	ready := ui.NewSignal[*startupData](nil)
	handedOff := false
	ui.OnCleanup(func() {
		if d := ready.Peek(); d != nil && !handedOff {
			_ = d.disk.Close()
		}
	})
	var run func(startupAction)
	run = func(action startupAction) {
		if w.busy {
			return
		}
		w.busy = true
		details.Set(false)
		progress.Set("正在打开本地数据…")
		if action == newEncryptedProfile || action == restoreProfile {
			progress.Set("正在准备本地配置并备份旧文件…")
		}
		if action == migrateProfile {
			progress.Set("正在迁移本地数据，请勿关闭应用…")
		}
		go func() {
			data, err := w.open(action, func(n, total int) {
				host.Post(func() { progress.Set(fmt.Sprintf("正在迁移原信和附件 · %d / %d", n, total)) })
			})
			host.Post(func() {
				w.busy = false
				if errors.Is(err, errPickCanceled) {
					progress.Set("")
					return
				}
				if errors.Is(err, errMigration) {
					run(migrateProfile)
					return
				}
				if err != nil {
					msg.Set(promptFor(err))
					progress.Set("")
					return
				}
				if data.backupDir != "" {
					ready.Set(data)
					return
				}
				w.done(data)
			})
		}()
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(26), s.Gap(16), s.Background(s.Palette.Background)).Children(func() {
		ui.Dynamic(func() {
			if data := ready.Get(); data != nil {
				ui.Text("旧数据已备份").Style(s.FontSize(21), s.FontWeight(s.Bold))
				ui.Text("已准备好加密配置。请妥善保留以下目录，读取旧数据仍需原主密钥。").Style(s.Width(s.Fill))
				ui.Text(data.backupDir).Selectable().Style(s.Width(s.Fill), s.Grow(1))
				ui.Row().Style(s.Gap(10)).Children(func() {
					ui.PrimaryButton("进入 Mailvell").OnClick(func() { handedOff = true; w.done(data) })
					ui.Button("打开备份目录").OnClick(func() { go mygo.Shell.OpenPath(data.backupDir) })
				})
				return
			}
			if status := progress.Get(); status != "" {
				ui.Text(status).Style(s.FontSize(18), s.FontWeight(s.Bold))
				ui.Text("请等待操作完成。").Style(s.TextColor(s.Palette.TextMuted))
				return
			}
			p := msg.Get()
			ui.Text(p.title).Style(s.FontSize(21), s.FontWeight(s.Bold))
			ui.Text(p.message).Style(s.Width(s.Fill))
			if p.locked {
				ui.Row().Children(func() {
					ui.Button("详细信息").Style(s.PaddingX(8), s.TextColor(s.Palette.TextMuted)).OnClick(func() { details.Set(!details.Peek()) })
				})
			}
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Show(details.Get, func() { ui.Text(p.detail).Style(s.Width(s.Fill), s.TextColor(s.Palette.TextMuted)).Selectable() })
			})
			ui.Row().Style(s.Gap(10)).Children(func() {
				if p.locked {
					ui.PrimaryButton("恢复").OnClick(func() { recoverOptions.Set(true) })
					ui.Button("备份并重新开始").OnClick(func() { confirmNew.Set(true) })
				} else {
					ui.Button("重试").OnClick(func() {
						if p.migration {
							run(migrateProfile)
						} else {
							run(retryStartup)
						}
					})
				}
				if p.plain {
					ui.Button("使用明文存储").OnClick(func() { confirm.Set(true) })
				}
				if p.migration {
					ui.Button("取消迁移并打开原数据").OnClick(func() { run(cancelMigration) })
				}
				if !p.locked {
					ui.Button("详细信息").OnClick(func() { details.Set(!details.Peek()) })
				}
				ui.Button("退出").OnClick(w.exit)
			})
		})
		ui.AlertDialog(recoverOptions, "恢复本地数据", "找回原钥匙串密钥后可重新解锁。也可选择 Mailvell 之前生成的本地备份目录，验证成功后会先备份当前文件，再切换到所选配置。两种方式都需要对应的原主密钥。",
			ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "选择备份目录", OnClick: func() { run(restoreProfile) }}, ui.AlertButton{Label: "重试解锁", OnClick: func() { run(retryStartup) }})
		ui.AlertDialog(confirmNew, "备份并重新开始？", "将旧配置、邮件缓存和草稿移入本机备份目录，创建新的加密密钥和空白配置。需要重新添加邮箱，服务器邮件不受影响。没有原主密钥，仍无法读取备份中的草稿和待归档邮件。",
			ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "确认备份并重新开始", Destructive: true, OnClick: func() { run(newEncryptedProfile) }})
		ui.AlertDialog(confirm, "使用明文存储？", "邮件、草稿、附件、邮箱密码、授权码和 OAuth 刷新令牌将明文保存在本机，能读取文件的程序可能获得邮箱访问权限。以后可在设置的「存储与缓存」中开启加密。", ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "确认使用明文", Destructive: true, OnClick: func() { run(choosePlain) }})
	})
	if errors.Is(initial, errMigration) {
		host.Post(func() { run(migrateProfile) })
	}
}
