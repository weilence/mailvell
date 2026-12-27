package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// openSettings shows the settings page with the given account selected.
// An unknown or empty ID falls back to the account that is open in the
// inbox, then to the first configured account.
func (a *app) openSettings(id string) {
	if a.locked.Peek() {
		return
	}
	cfg := *a.config.Peek()
	valid := false
	for _, ac := range cfg.Accounts {
		if ac.ID == id {
			valid = true
			break
		}
	}
	if !valid {
		id = ""
		for _, ac := range cfg.Accounts {
			if ac.ID == a.box.Peek().Account.ID {
				id = ac.ID
				break
			}
		}
		if id == "" && len(cfg.Accounts) > 0 {
			id = cfg.Accounts[0].ID
		}
	}
	a.settingsID.Set(id)
	a.prefsOpen.Set(false)
	a.storageOpen.Set(false)
	a.syncOpen.Set(false)
	a.enterMode("设置", "")
}

// settingsAccount resolves the account whose details the settings page and
// its forms act on. It is the only source for that target so a form can
// never attach an identity to a different mailbox.
func (a *app) settingsAccount() (mc.Account, bool) {
	cfg := a.config.Peek()
	id := a.settingsID.Peek()
	for _, ac := range cfg.Accounts {
		if ac.ID == id {
			return ac, true
		}
	}
	boxID := a.box.Peek().Account.ID
	for _, ac := range cfg.Accounts {
		if ac.ID == boxID {
			return ac, true
		}
	}
	if len(cfg.Accounts) > 0 {
		return cfg.Accounts[0], true
	}
	return mc.Account{}, false
}

// refreshAccount syncs the inbox of ac, switching to it when it is not the
// account already open.
func (a *app) refreshAccount(ac mc.Account) {
	if a.locked.Peek() {
		return
	}
	if a.box.Peek().Account.ID == ac.ID {
		a.sync(false)
		return
	}
	a.openForced(ac, "INBOX")
}

func (a *app) settings() {
	ui.Column().Style(wide, grow, s.Padding(24), s.Gap(16)).Children(func() {
		ui.Row().Style(wide, s.Align(s.Center)).Children(func() {
			ui.Text("设置").Style(a.heading(), grow)
			ui.Button("完成").Disabled(a.locked).OnClick(func() { a.switchMode("") })
		})
		ui.Row().Style(wide, grow, s.Gap(16), s.MinHeight(0)).Children(func() {
			a.settingsAccounts()
			ui.Column().Style(grow, s.Height(s.Fill), s.Padding(24), s.Gap(14), s.Radius(12), s.Background(s.Palette.Surface)).Children(func() {
				ui.Dynamic(func() {
					if a.prefsOpen.Get() {
						a.preferenceSettings()
						return
					}
					if a.storageOpen.Get() {
						a.cacheSettings()
						return
					}
					if a.syncOpen.Get() {
						a.syncSettings()
						return
					}
					_ = a.settingsID.Get()
					ac, ok := a.settingsAccount()
					if !ok {
						ui.Text("还没有邮箱账户").Style(a.heading())
						ui.Text("添加邮箱后，可以在这里管理收信、发信和独立发件身份。").Style(a.muted(), wide)
						ui.PrimaryButton("添加邮箱").Disabled(a.locked).OnClick(func() {
							a.enterMode("添加邮箱", "设置")
						})
						return
					}
					a.accountSettings(ac)
				})
			})
		})
	})
}

func (a *app) settingsAccounts() {
	item := s.Of(flat, wide, s.Justify(s.Start), s.Height(48), s.PaddingX(10))
	ui.Column().Style(s.Width(232), s.Height(s.Fill), s.Padding(10), s.Gap(4), s.Radius(12), s.Background(s.Palette.Surface)).Children(func() {
		ui.Dynamic(func() {
			el := ui.Button("").Label("阅读与外观").Tooltip("列表密度、字号与主题").Style(item).Disabled(a.locked).OnClick(func() {
				a.prefsOpen.Set(true)
				a.storageOpen.Set(false)
				a.syncOpen.Set(false)
			})
			if a.prefsOpen.Get() {
				el.Style(active)
			}
			el.Children(func() {
				ui.Column().Style(grow, s.Gap(0)).Children(func() {
					ui.Text("阅读与外观").Style(wide, s.MaxLines(1))
					ui.Text("列表密度、字号与主题").Style(a.muted(), wide, s.MaxLines(1))
				})
			})
		})
		ui.Dynamic(func() {
			el := ui.Button("").Label("存储与缓存").Tooltip("每个邮箱的自动离线范围与正文缓存上限").Style(item).Disabled(a.locked).OnClick(func() {
				a.prefsOpen.Set(false)
				a.storageOpen.Set(true)
				a.syncOpen.Set(false)
				a.refreshCacheUsage()
			})
			if a.storageOpen.Get() {
				el.Style(active)
			}
			el.Children(func() {
				ui.Column().Style(grow, s.Gap(0)).Children(func() {
					ui.Text("存储与缓存").Style(wide, s.MaxLines(1))
					ui.Text("自动离线范围与正文缓存上限").Style(a.muted(), wide, s.MaxLines(1))
				})
			})
		})
		ui.Dynamic(func() {
			el := ui.Button("").Label("同步与自动保存").Tooltip("后台同步节奏与草稿自动保存防抖").Style(item).Disabled(a.locked).OnClick(func() {
				a.prefsOpen.Set(false)
				a.storageOpen.Set(false)
				a.syncOpen.Set(true)
				a.syncPanelFor()
			})
			if a.syncOpen.Get() {
				el.Style(active)
			}
			el.Children(func() {
				ui.Column().Style(grow, s.Gap(0)).Children(func() {
					ui.Text("同步与自动保存").Style(wide, s.MaxLines(1))
					ui.Text("同步节奏与草稿防抖").Style(a.muted(), wide, s.MaxLines(1))
				})
			})
		})
		ui.Divider()
		ui.Text("邮箱账户").Style(a.muted(), s.PaddingX(10), s.PaddingY(6))
		ui.ScrollView().Style(wide, grow).Children(func() {
			ui.Column().Style(wide, s.Gap(2)).Children(func() {
				ui.Dynamic(func() {
					selected := a.settingsID.Get()
					prefs := a.prefsOpen.Get()
					syncOpen := a.syncOpen.Get()
					for _, ac := range a.config.Get().Accounts {
						el := ui.Button("").Label(accountName(ac)).Tooltip(ac.Email).Style(item).Disabled(a.locked).OnClick(func() {
							a.settingsID.Set(ac.ID)
							a.prefsOpen.Set(false)
							a.storageOpen.Set(false)
							a.syncOpen.Set(false)
						})
						if ac.ID == selected && !prefs && !a.storageOpen.Get() && !syncOpen {
							el.Style(active)
						}
						el.Children(func() {
							ui.Column().Style(grow, s.Gap(0)).Children(func() {
								ui.Text(accountName(ac)).Style(wide, s.MaxLines(1))
								ui.Text(ac.Email).Style(a.muted(), wide, s.MaxLines(1))
							})
						})
					}
					if len(a.config.Get().Accounts) == 0 {
						ui.Text("尚未添加邮箱").Style(a.muted(), s.Padding(10))
					}
				})
			})
		})
		ui.Divider()
		ui.Button("").Label("添加邮箱").Style(nav).Disabled(a.locked).OnClick(func() {
			a.enterMode("添加邮箱", "设置")
		}).Children(func() {
			ui.Icon(addIcon).Style(s.FontSize(17))
			ui.Text("添加邮箱")
		})
	})
}

func (a *app) accountSettings(ac mc.Account) {
	ui.Row().Style(wide, s.Align(s.Center), s.Gap(12)).Children(func() {
		ui.Column().Style(grow, s.Gap(3)).Children(func() {
			ui.Text("账户设置").Style(a.muted())
			ui.Text(accountName(ac)).Style(a.heading())
			ui.Text(ac.Email).Style(a.muted(), wide).Selectable()
		})
		ui.Button("编辑邮箱").Disabled(a.locked).OnClick(func() {
			a.editID = ac.ID
			a.enterMode("编辑邮箱", "设置")
		})
	})
	ui.Row().Style(wide, s.Gap(12)).Children(func() {
		a.endpointSummary("收信", "IMAP", ac.Incoming)
		a.endpointSummary("默认发信", "SMTP", ac.Outgoing)
	})
	ui.Divider()
	ui.Row().Style(wide, s.Align(s.Center)).Children(func() {
		ui.Text("独立发件身份").Style(a.font(16), s.FontWeight(s.Bold), grow)
		ui.PrimaryButton("添加发件身份").Disabled(a.locked).OnClick(func() {
			a.editID = ""
			a.enterMode("添加发件身份", "设置")
		})
	})
	var identities []mc.Identity
	for _, i := range a.config.Peek().Identities {
		if i.AccountID == ac.ID {
			identities = append(identities, i)
		}
	}
	if len(identities) == 0 {
		ui.Text("尚未添加独立发件身份").Style(a.muted())
		ui.Text("独立发件身份使用自己的发件地址和 SMTP 设置，收信继续共用当前邮箱。").Style(a.muted(), wide)
		return
	}
	ui.ScrollView().Style(wide, grow).Children(func() {
		ui.Column().Style(wide, s.Gap(8)).Children(func() {
			for _, i := range identities {
				a.identityRow(i)
			}
		})
	})
}

func endpointLabel(ep mc.Endpoint) string {
	if ep.Host == "" {
		return "未设置"
	}
	return ep.Address()
}

func (a *app) endpointSummary(label, protocol string, ep mc.Endpoint) {
	ui.Column().Style(grow, s.Width(0), s.Padding(14), s.Gap(4), s.Radius(10), s.Background(s.Palette.Background)).Children(func() {
		ui.Text(label + " · " + protocol).Style(a.muted())
		ui.Text(endpointLabel(ep)).Style(s.FontWeight(s.Bold), wide).Selectable()
		if ep.Security != "" {
			ui.Text("加密 · " + ep.Security).Style(a.muted())
		}
	})
}

func (a *app) preferenceSettings() {
	ui.Text("阅读与外观").Style(a.heading())
	ui.Text("调整邮件列表密度、界面字号和主题。摘要与附件标记只取自已缓存的邮件，不会额外下载正文或改变已读状态。").Style(a.muted(), wide)
	ui.Divider()
	ui.Column().Style(wide, s.Gap(14), s.MaxWidth(560)).Children(func() {
		row := func(label string, control func()) {
			ui.Row().Style(wide, s.Gap(12), s.Align(s.Center)).Children(func() {
				ui.Text(label).Style(a.muted(), s.Width(96))
				control()
			})
		}
		row("列表密度", func() {
			ui.SelectNamed(a.density, []string{densityComfortable, densityCompact}, func(v string) string {
				if v == densityCompact {
					return "紧凑（两行）"
				}
				return "舒适（三行，含正文摘要）"
			}).Label("列表密度").Style(grow)
		})
		row("字号", func() {
			ui.Select(a.textSize, []string{textSizeStandard, textSizeLarge, textSizeLargest}).Label("字号").Style(grow)
		})
		row("主题", func() {
			ui.Select(a.appearance, []string{appearanceSystem, appearanceLight, appearanceDark}).Label("主题").Style(grow)
		})
	})
	ui.Text("偏好随窗口栏宽一起保存在本机，正常退出后下次启动继续生效。").Style(a.muted(), wide)
}

func (a *app) identityRow(i mc.Identity) {
	name := i.Name
	if name == "" {
		name = i.Email
	}
	ui.Row().Style(wide, s.Align(s.Center), s.Gap(10), s.Padding(12), s.Radius(10), s.Background(s.Palette.Background)).Children(func() {
		ui.Column().Style(grow, s.Gap(3)).Children(func() {
			ui.Text(name).Style(s.FontWeight(s.Bold), s.MaxLines(1)).Tooltip(i.Email)
			ui.Text(i.Email+"  ·  SMTP "+endpointLabel(i.Outgoing)).Style(a.muted(), wide).Selectable()
		})
		ui.Button("编辑发件身份").Disabled(a.locked).OnClick(func() {
			a.editID = i.ID
			a.enterMode("编辑发件身份", "设置")
		})
	})
}
