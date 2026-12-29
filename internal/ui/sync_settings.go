package ui

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (v *View) syncSettings() {
	p := v.state.SyncPanelFor()
	ui.Text("同步与自动保存").Style(v.heading())
	ui.Text("设置全局后台同步节奏和草稿自动保存防抖。保存后立即应用到运行中的同步工作协程，不重建连接，不丢失待同步操作或队列。").Style(v.muted(), wide)
	ui.Text("同步间隔单位为秒，草稿防抖单位为毫秒；所有时间都有安全上下限。输入框留空表示未设置，按默认值运行；只有明确填写的值才会保存。").Style(v.muted(), wide)
	ui.Divider()
	fields := p.Fields()
	group := func(title, desc string, rows []SyncField) {
		ui.Column().Style(wide, s.Padding(14), s.Gap(8), s.Radius(10), s.Background(s.Palette.Background)).Children(func() {
			ui.Text(title).Style(s.FontWeight(s.Bold), wide)
			if desc != "" {
				ui.Text(desc).Style(v.muted(), wide)
			}
			for _, field := range rows {
				field := field
				ui.Row().Style(wide, s.Gap(12), s.Align(s.Center)).Children(func() {
					ui.Column().Style(grow, s.Gap(1)).Children(func() {
						ui.Text(field.Label).Style(wide)
						ui.Text(field.Hint).Style(v.muted(), wide)
					})
					ui.TextInput(field.Signal).Label(field.Label).Placeholder(strconv.Itoa(field.Def)).Style(s.Width(104)).Disabled(v.state.Locked).
						OnChange(func() { p.Note.Set("") })
					ui.Text(field.Unit).Style(v.muted(), s.Width(38))
				})
			}
		})
	}
	ui.ScrollView().Style(wide, grow).Children(func() {
		ui.Column().Style(wide, s.Gap(12)).Children(func() {
			group("收件箱", "IMAP 支持 IDLE 时收到通知立即同步，其他情况定期轮询。", fields[0:2])
			group("文件夹检查与目录发现", "当前文件夹高频，离开后立即降级；目录列表按独立周期刷新。", fields[2:5])
			group("IDLE 与失败退避", "IDLE 单次等待由最近到期任务提前终止；失败按退避策略重连。", fields[5:8])
			group("高级", "同步任务整体超时；不暴露内部 TCP/SMTP 超时细节。", fields[8:9])
			group("草稿", "只影响普通输入后的自动保存延迟；强制保存路径保持不变。", fields[9:10])
		})
	})
	ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.PrimaryButton("保存并应用").Disabled(v.state.Locked).OnClick(func() {
			if v.actions.SaveSyncSettings == nil {
				return
			}
			settings, err := p.Parse()
			if err != nil {
				p.Note.Set("无法保存 · " + err.Error())
				return
			}
			v.actions.SaveSyncSettings(settings)
		})
		ui.Button("恢复默认").Disabled(v.state.Locked).OnClick(func() {
			if v.actions.RestoreDefaultSyncSettings != nil {
				v.actions.RestoreDefaultSyncSettings()
			}
		})
	})
	ui.Text(p.Note).Style(v.muted(), wide).Selectable()
}
