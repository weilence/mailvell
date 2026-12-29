package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
)

func (v *View) cacheUsageText(ac account.Account, p *CachePanel) string {
	limit := ac.CacheLimitBytes()
	if val, ok := ParseLimitKey(p.Limit.Get()); ok {
		limit = val
	}
	u := p.Usage.Get()
	switch {
	case u.Err != "":
		return "用量不可读 · " + u.Err + " · 上限 " + LimitLabel(LimitKey(limit))
	case !u.Checked:
		return "正在读取缓存用量…"
	}
	return "已缓存正文 " + FormatCacheSize(u.Used) + " / 上限 " + LimitLabel(LimitKey(limit))
}

func (v *View) cacheSettings() {
	ui.Text("存储与缓存").Style(v.heading())
	ui.Text("每个邮箱单独设置自动离线范围和正文缓存上限，修改后立即保存。关闭自动离线后不会在后台预取正文，打开邮件时仍会按需缓存。").Style(v.muted(), wide)
	if v.actions.CacheAvailable != nil && !v.actions.CacheAvailable() {
		ui.Text("本地缓存不可用：用量不可读，正文不会缓存；下方设置仍可保存。").Style(s.TextColor(s.Palette.Danger), wide)
	}
	ui.Divider()
	accounts := v.state.Config.Get().Accounts
	if len(accounts) == 0 {
		ui.Text("还没有邮箱账户").Style(v.muted())
		ui.Text("添加邮箱后，可以在这里分别设置每个账户的自动离线范围和正文缓存上限。").Style(v.muted(), wide)
		return
	}
	ui.ScrollView().Style(wide, grow).Children(func() {
		ui.Column().Style(wide, s.Gap(12)).Children(func() {
			for _, ac := range accounts {
				v.cacheSettingsAccount(ac)
			}
		})
	})
	ui.Text("缓存按账户分别计量；超过上限时回收该账户最久未打开的正文，摘要、正文预览、附件标记和搜索文本仍然保留。同一正文被多个账户引用时，每个账户各计一次，回收只解除当前账户的引用。").Style(v.muted(), wide)
}

func (v *View) cacheSettingsAccount(ac account.Account) {
	p := v.state.CachePanelFor(ac)
	ui.Column().Style(wide, s.Padding(14), s.Gap(10), s.Radius(10), s.Background(s.Palette.Background)).Children(func() {
		ui.Column().Style(wide, s.Gap(2)).Children(func() {
			ui.Text(accountName(ac)).Style(s.FontWeight(s.Bold), wide, s.MaxLines(1)).Tooltip(ac.Email)
			ui.Text(ac.Email).Style(v.muted(), wide, s.MaxLines(1)).Selectable()
		})
		ui.Row().Style(wide, s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Text("自动离线范围").Style(v.muted(), s.Width(120))
			ui.SelectNamed(p.Offline, OfflineKeys(), OfflineLabel).Label("自动离线范围 · " + accountName(ac)).Style(grow).Disabled(v.state.Locked)
		})
		ui.Row().Style(wide, s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Text("正文缓存上限").Style(v.muted(), s.Width(120))
			ui.SelectNamed(p.Limit, LimitKeys(), LimitLabel).Label("正文缓存上限 · " + accountName(ac)).Style(grow).Disabled(v.state.Locked)
		})
		ui.Text(func() string { return v.cacheUsageText(ac, p) }).Style(v.muted(), wide).Selectable()
		ui.Show(func() bool { return p.Note.Get() != "" }, func() {
			ui.Text(p.Note).Style(v.muted(), wide).Selectable()
		})
	})
	ui.Watch(p.Offline.Get, func(string, string) {
		if v.actions.QueueCacheSave != nil {
			v.actions.QueueCacheSave(ac.ID)
		}
	})
	ui.Watch(p.Limit.Get, func(string, string) {
		if v.actions.QueueCacheSave != nil {
			v.actions.QueueCacheSave(ac.ID)
		}
	})
}
