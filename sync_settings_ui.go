package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

type syncSettingsPanel struct {
	inboxSafety, inboxPoll      *ui.Signal[string]
	selectedFolder, otherFolder *ui.Signal[string]
	folderList, idleWait        *ui.Signal[string]
	backoffBase, backoffMax     *ui.Signal[string]
	jobTimeout                  *ui.Signal[string]
	draftDebounce               *ui.Signal[string]
	note                        *ui.Signal[string]
}

type syncSettingsField struct {
	label, unit, hint string
	def               int
	signal            *ui.Signal[string]
	get               func(mc.SyncSettings) int
	set               func(*mc.SyncSettings, int)
}

func syncFieldText(v int) string {
	if v == 0 {
		return ""
	}
	return strconv.Itoa(v)
}

func newSyncSettingsPanel(settings mc.SyncSettings) *syncSettingsPanel {
	p := &syncSettingsPanel{
		inboxSafety:    ui.NewSignal(syncFieldText(settings.InboxIdleSafetySeconds)),
		inboxPoll:      ui.NewSignal(syncFieldText(settings.InboxPollSeconds)),
		selectedFolder: ui.NewSignal(syncFieldText(settings.SelectedFolderSeconds)),
		otherFolder:    ui.NewSignal(syncFieldText(settings.OtherFolderSeconds)),
		folderList:     ui.NewSignal(syncFieldText(settings.FolderListSeconds)),
		idleWait:       ui.NewSignal(syncFieldText(settings.IdleWaitSeconds)),
		backoffBase:    ui.NewSignal(syncFieldText(settings.BackoffBaseSeconds)),
		backoffMax:     ui.NewSignal(syncFieldText(settings.BackoffMaxSeconds)),
		jobTimeout:     ui.NewSignal(syncFieldText(settings.JobTimeoutSeconds)),
		draftDebounce:  ui.NewSignal(syncFieldText(settings.DraftDebounceMilliseconds)),
		note:           ui.NewSignal(""),
	}
	return p
}

func (p *syncSettingsPanel) fields() []syncSettingsField {
	return []syncSettingsField{
		{
			label: "收件箱 IDLE 安全核对", unit: "秒", signal: p.inboxSafety,
			def:  mc.DefaultInboxIdleSafetySeconds,
			hint: "默认 900 秒（15 分钟）；INBOX 未被选中且 IDLE 正常时仍定期核对，事件到达会立即同步。",
			get:  func(s mc.SyncSettings) int { return s.InboxIdleSafetySeconds },
			set:  func(s *mc.SyncSettings, v int) { s.InboxIdleSafetySeconds = v },
		},
		{
			label: "无 IDLE 收件箱轮询", unit: "秒", signal: p.inboxPoll,
			def:  mc.DefaultInboxPollSeconds,
			hint: "默认 180 秒（3 分钟）；INBOX 未被选中且服务器不支持或拒绝 IDLE 时使用。",
			get:  func(s mc.SyncSettings) int { return s.InboxPollSeconds },
			set:  func(s *mc.SyncSettings, v int) { s.InboxPollSeconds = v },
		},
		{
			label: "当前文件夹检查", unit: "秒", signal: p.selectedFolder,
			def:  mc.DefaultSelectedFolderSeconds,
			hint: "默认 180 秒（3 分钟）；只对当前选中文件夹使用高频检查。",
			get:  func(s mc.SyncSettings) int { return s.SelectedFolderSeconds },
			set:  func(s *mc.SyncSettings, v int) { s.SelectedFolderSeconds = v },
		},
		{
			label: "其他文件夹低频检查", unit: "秒", signal: p.otherFolder,
			def:  mc.DefaultOtherFolderSeconds,
			hint: "默认 900 秒（15 分钟）；离开当前文件夹后立即降级，使用 STATUS 或完整核对。",
			get:  func(s mc.SyncSettings) int { return s.OtherFolderSeconds },
			set:  func(s *mc.SyncSettings, v int) { s.OtherFolderSeconds = v },
		},
		{
			label: "文件夹列表刷新", unit: "秒", signal: p.folderList,
			def:  mc.DefaultFolderListSeconds,
			hint: "默认 900 秒（15 分钟）；与邮件状态检查独立，支持时合并 LIST-STATUS。",
			get:  func(s mc.SyncSettings) int { return s.FolderListSeconds },
			set:  func(s *mc.SyncSettings, v int) { s.FolderListSeconds = v },
		},
		{
			label: "IDLE 单次最长等待", unit: "秒", signal: p.idleWait,
			def:  mc.DefaultIdleWaitSeconds,
			hint: "默认 1200 秒（20 分钟），最大 1680 秒（28 分钟，低于 RFC 建议的 29 分钟）。",
			get:  func(s mc.SyncSettings) int { return s.IdleWaitSeconds },
			set:  func(s *mc.SyncSettings, v int) { s.IdleWaitSeconds = v },
		},
		{
			label: "失败退避起点", unit: "秒", signal: p.backoffBase,
			def:  mc.DefaultBackoffBaseSeconds,
			hint: "默认 5 秒；失败后的首次重试等待时间。",
			get:  func(s mc.SyncSettings) int { return s.BackoffBaseSeconds },
			set:  func(s *mc.SyncSettings, v int) { s.BackoffBaseSeconds = v },
		},
		{
			label: "失败退避上限", unit: "秒", signal: p.backoffMax,
			def:  mc.DefaultBackoffMaxSeconds,
			hint: "默认 300 秒（5 分钟）；必须不小于退避起点。",
			get:  func(s mc.SyncSettings) int { return s.BackoffMaxSeconds },
			set:  func(s *mc.SyncSettings, v int) { s.BackoffMaxSeconds = v },
		},
		{
			label: "同步任务超时", unit: "秒", signal: p.jobTimeout,
			def:  mc.DefaultJobTimeoutSeconds,
			hint: "默认 180 秒（3 分钟）；仅同步任务整体超时，不暴露内部 TCP/SMTP 超时。",
			get:  func(s mc.SyncSettings) int { return s.JobTimeoutSeconds },
			set:  func(s *mc.SyncSettings, v int) { s.JobTimeoutSeconds = v },
		},
		{
			label: "草稿自动保存防抖", unit: "毫秒", signal: p.draftDebounce,
			def:  mc.DefaultDraftDebounceMilliseconds,
			hint: "默认 800 毫秒；停止输入后延迟保存，关闭、发送和放弃仍立即落盘。",
			get:  func(s mc.SyncSettings) int { return s.DraftDebounceMilliseconds },
			set:  func(s *mc.SyncSettings, v int) { s.DraftDebounceMilliseconds = v },
		},
	}
}

func (p *syncSettingsPanel) setValues(settings mc.SyncSettings) {
	for _, field := range p.fields() {
		field.signal.Set(syncFieldText(field.get(settings)))
	}
}

func (p *syncSettingsPanel) parse() (mc.SyncSettings, error) {
	var settings mc.SyncSettings
	for _, field := range p.fields() {
		raw := strings.TrimSpace(field.signal.Peek())
		if raw == "" {
			// Unset: the effective value comes from DefaultSyncSettings.
			continue
		}
		value, err := strconv.ParseInt(raw, 10, 32)
		if err != nil {
			var numErr *strconv.NumError
			if errors.As(err, &numErr) && numErr.Err == strconv.ErrRange {
				return settings, fmt.Errorf("%s超出可保存范围（%s）", field.label, field.unit)
			}
			return settings, fmt.Errorf("%s必须是整数（%s）", field.label, field.unit)
		}
		if value == 0 {
			return settings, fmt.Errorf("%s不能为 0；留空可使用默认值", field.label)
		}
		field.set(&settings, int(value))
	}
	if err := settings.Validate(); err != nil {
		return settings, err
	}
	return settings, nil
}

func (a *app) syncPanelFor() *syncSettingsPanel {
	if a.syncPanel != nil {
		return a.syncPanel
	}
	settings := mc.SyncSettings{}
	if cfg := a.config.Peek(); cfg != nil && cfg.Sync != nil {
		settings = cfg.Sync.Overrides()
	}
	a.syncPanel = newSyncSettingsPanel(settings)
	return a.syncPanel
}

func (a *app) syncSettings() {
	p := a.syncPanelFor()
	ui.Text("同步与自动保存").Style(a.heading())
	ui.Text("设置全局后台同步节奏和草稿自动保存防抖。保存后立即应用到运行中的同步工作协程，不重建连接，不丢失待同步操作或队列。").Style(a.muted(), wide)
	ui.Text("同步间隔单位为秒，草稿防抖单位为毫秒；所有时间都有安全上下限。输入框留空表示未设置，按默认值运行；只有明确填写的值才会保存。").Style(a.muted(), wide)
	ui.Divider()
	fields := p.fields()
	group := func(title, desc string, rows []syncSettingsField) {
		ui.Column().Style(wide, s.Padding(14), s.Gap(8), s.Radius(10), s.Background(s.Palette.Background)).Children(func() {
			ui.Text(title).Style(s.FontWeight(s.Bold), wide)
			if desc != "" {
				ui.Text(desc).Style(a.muted(), wide)
			}
			for _, field := range rows {
				field := field
				ui.Row().Style(wide, s.Gap(12), s.Align(s.Center)).Children(func() {
					ui.Column().Style(grow, s.Gap(1)).Children(func() {
						ui.Text(field.label).Style(wide)
						ui.Text(field.hint).Style(a.muted(), wide)
					})
					ui.TextInput(field.signal).Label(field.label).Placeholder(strconv.Itoa(field.def)).Style(s.Width(104)).Disabled(a.locked).
						OnChange(func() { p.note.Set("") })
					ui.Text(field.unit).Style(a.muted(), s.Width(38))
				})
			}
		})
	}
	ui.ScrollView().Style(wide, grow).Children(func() {
		ui.Column().Style(wide, s.Gap(12)).Children(func() {
			group("收件箱", "每账户的 INBOX 保持 IDLE；事件会立即触发同步。", fields[0:2])
			group("文件夹检查与目录发现", "当前文件夹高频，离开后立即降级；目录列表按独立周期刷新。", fields[2:5])
			group("IDLE 与失败退避", "IDLE 单次等待由最近到期任务提前终止；失败按退避策略重连。", fields[5:8])
			group("高级", "同步任务整体超时；不暴露内部 TCP/SMTP 超时细节。", fields[8:9])
			group("草稿", "只影响普通输入后的自动保存延迟；强制保存路径保持不变。", fields[9:10])
		})
	})
	ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.PrimaryButton("保存并应用").Disabled(a.locked).OnClick(func() { a.saveSyncSettingsFromPanel() })
		ui.Button("恢复默认").Disabled(a.locked).OnClick(func() { a.restoreDefaultSyncSettings() })
	})
	ui.Text(p.note).Style(a.muted(), wide).Selectable()
}

func (a *app) saveSyncSettingsFromPanel() {
	p := a.syncPanelFor()
	settings, err := p.parse()
	if err != nil {
		p.note.Set("无法保存 · " + err.Error())
		return
	}
	a.persistSyncSettings(p, settings, false)
}

func (a *app) restoreDefaultSyncSettings() {
	p := a.syncPanelFor()
	p.note.Set("正在恢复默认…")
	a.persistSyncSettings(p, mc.SyncSettings{}, true)
}

func (a *app) persistSyncSettings(p *syncSettingsPanel, settings mc.SyncSettings, restoring bool) {
	if a.locked.Peek() {
		return
	}
	a.runProgress("保存同步设置", true, func(ctx context.Context, post func(func())) (func(), error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cfg := *a.config.Peek()
		next, err := a.store.PutSyncSettings(cfg, settings)
		if err != nil {
			post(func() { p.note.Set("保存失败 · " + err.Error()) })
			return nil, err
		}
		return func() {
			saved := mc.SyncSettings{}
			if next.Sync != nil {
				saved = next.Sync.Overrides()
			}
			p.setValues(saved)
			if restoring {
				p.note.Set("已恢复默认并立即生效")
			} else {
				p.note.Set("已保存并立即生效")
			}
			a.updateConfig(next)
		}, nil
	})
}
