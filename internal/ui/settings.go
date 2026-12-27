package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func (v *View) settings() {
	ui.Column().Style(wide, grow, s.Padding(24), s.Gap(16)).Children(func() {
		ui.Row().Style(wide, s.Align(s.Center)).Children(func() {
			ui.Text("设置").Style(v.heading(), grow)
			ui.Button("完成").Disabled(v.state.Locked).OnClick(func() {
				if v.actions.CloseSettings != nil {
					v.actions.CloseSettings()
				}
			})
		})
		ui.Row().Style(wide, grow, s.Gap(16), s.MinHeight(0)).Children(func() {
			v.settingsAccounts()
			ui.Column().Style(grow, s.Height(s.Fill), s.Padding(24), s.Gap(14), s.Radius(12), s.Background(s.Palette.Surface)).Children(func() {
				ui.Dynamic(func() {
					if v.state.PrefsOpen.Get() {
						v.preferenceSettings()
						return
					}
					if v.state.StorageOpen.Get() {
						v.cacheSettings()
						return
					}
					if v.state.SyncOpen.Get() {
						v.syncSettings()
						return
					}
					_ = v.state.SettingsID.Get()
					_ = v.state.Config.Get()
					ac, ok := v.settingsAccount()
					if !ok {
						ui.Text("还没有邮箱账户").Style(v.heading())
						ui.Text("添加邮箱后，可以在这里管理收信、发信和独立发件身份。").Style(v.muted(), wide)
						ui.PrimaryButton("添加邮箱").Disabled(v.state.Locked).OnClick(func() {
							if v.actions.AddAccountFromSettings != nil {
								v.actions.AddAccountFromSettings()
							}
						})
						return
					}
					v.accountSettings(ac)
				})
			})
		})
	})
}

// settingsAccount resolves the account whose details the settings page and
// its forms act on.
func (v *View) settingsAccount() (mc.Account, bool) {
	cfg := v.state.Config.Peek()
	for _, ac := range cfg.Accounts {
		if ac.ID == v.state.SettingsID.Peek() {
			return ac, true
		}
	}
	for _, ac := range cfg.Accounts {
		if ac.ID == v.state.Box.Peek().Account.ID {
			return ac, true
		}
	}
	if len(cfg.Accounts) > 0 {
		return cfg.Accounts[0], true
	}
	return mc.Account{}, false
}

func (v *View) settingsAccounts() {
	item := s.Of(flat, wide, s.Justify(s.Start), s.Height(48), s.PaddingX(10))
	ui.Column().Style(s.Width(232), s.Height(s.Fill), s.Padding(10), s.Gap(4), s.Radius(12), s.Background(s.Palette.Surface)).Children(func() {
		ui.Dynamic(func() {
			el := ui.Button("").Label("阅读与外观").Tooltip("列表密度、字号与主题").Style(item).Disabled(v.state.Locked).OnClick(func() {
				v.state.PrefsOpen.Set(true)
				v.state.StorageOpen.Set(false)
				v.state.SyncOpen.Set(false)
			})
			if v.state.PrefsOpen.Get() {
				el.Style(active)
			}
			el.Children(func() {
				ui.Column().Style(grow, s.Gap(0)).Children(func() {
					ui.Text("阅读与外观").Style(wide, s.MaxLines(1))
					ui.Text("列表密度、字号与主题").Style(v.muted(), wide, s.MaxLines(1))
				})
			})
		})
		ui.Dynamic(func() {
			el := ui.Button("").Label("存储与缓存").Tooltip("每个邮箱的自动离线范围与正文缓存上限").Style(item).Disabled(v.state.Locked).OnClick(func() {
				v.state.PrefsOpen.Set(false)
				v.state.StorageOpen.Set(true)
				v.state.SyncOpen.Set(false)
				if v.actions.RefreshCacheUsage != nil {
					v.actions.RefreshCacheUsage()
				}
			})
			if v.state.StorageOpen.Get() {
				el.Style(active)
			}
			el.Children(func() {
				ui.Column().Style(grow, s.Gap(0)).Children(func() {
					ui.Text("存储与缓存").Style(wide, s.MaxLines(1))
					ui.Text("自动离线范围与正文缓存上限").Style(v.muted(), wide, s.MaxLines(1))
				})
			})
		})
		ui.Dynamic(func() {
			el := ui.Button("").Label("同步与自动保存").Tooltip("后台同步节奏与草稿自动保存防抖").Style(item).Disabled(v.state.Locked).OnClick(func() {
				v.state.PrefsOpen.Set(false)
				v.state.StorageOpen.Set(false)
				v.state.SyncOpen.Set(true)
				v.state.SyncPanelFor()
			})
			if v.state.SyncOpen.Get() {
				el.Style(active)
			}
			el.Children(func() {
				ui.Column().Style(grow, s.Gap(0)).Children(func() {
					ui.Text("同步与自动保存").Style(wide, s.MaxLines(1))
					ui.Text("同步节奏与草稿防抖").Style(v.muted(), wide, s.MaxLines(1))
				})
			})
		})
		ui.Divider()
		ui.Text("邮箱账户").Style(v.muted(), s.PaddingX(10), s.PaddingY(6))
		ui.ScrollView().Style(wide, grow).Children(func() {
			ui.Column().Style(wide, s.Gap(2)).Children(func() {
				ui.Dynamic(func() {
					selected := v.state.SettingsID.Get()
					prefs := v.state.PrefsOpen.Get()
					syncOpen := v.state.SyncOpen.Get()
					for _, ac := range v.state.Config.Get().Accounts {
						el := ui.Button("").Label(accountName(ac)).Tooltip(ac.Email).Style(item).Disabled(v.state.Locked).OnClick(func() {
							v.state.SettingsID.Set(ac.ID)
							v.state.PrefsOpen.Set(false)
							v.state.StorageOpen.Set(false)
							v.state.SyncOpen.Set(false)
						})
						if ac.ID == selected && !prefs && !v.state.StorageOpen.Get() && !syncOpen {
							el.Style(active)
						}
						el.Children(func() {
							ui.Column().Style(grow, s.Gap(0)).Children(func() {
								ui.Text(accountName(ac)).Style(wide, s.MaxLines(1))
								ui.Text(ac.Email).Style(v.muted(), wide, s.MaxLines(1))
							})
						})
					}
					if len(v.state.Config.Get().Accounts) == 0 {
						ui.Text("尚未添加邮箱").Style(v.muted(), s.Padding(10))
					}
				})
			})
		})
		ui.Divider()
		ui.Button("").Label("添加邮箱").Style(nav).Disabled(v.state.Locked).OnClick(func() {
			if v.actions.AddAccountFromSettings != nil {
				v.actions.AddAccountFromSettings()
			}
		}).Children(func() {
			ui.Icon(addIcon).Style(s.FontSize(17))
			ui.Text("添加邮箱")
		})
	})
}

func (v *View) accountSettings(ac mc.Account) {
	ui.Row().Style(wide, s.Align(s.Center), s.Gap(12)).Children(func() {
		ui.Column().Style(grow, s.Gap(3)).Children(func() {
			ui.Text("账户设置").Style(v.muted())
			ui.Text(accountName(ac)).Style(v.heading())
			ui.Text(ac.Email).Style(v.muted(), wide).Selectable()
		})
		ui.Button("编辑邮箱").Disabled(v.state.Locked).OnClick(func() {
			if v.actions.EditAccount != nil {
				v.actions.EditAccount(ac.ID)
			}
		})
	})
	ui.Row().Style(wide, s.Gap(12)).Children(func() {
		v.endpointSummary("收信", "IMAP", ac.Incoming)
		v.endpointSummary("默认发信", "SMTP", ac.Outgoing)
	})
	ui.Divider()
	ui.Row().Style(wide, s.Align(s.Center)).Children(func() {
		ui.Text("独立发件身份").Style(v.font(16), s.FontWeight(s.Bold), grow)
		ui.PrimaryButton("添加发件身份").Disabled(v.state.Locked).OnClick(func() {
			if v.actions.AddIdentity != nil {
				v.actions.AddIdentity(ac.ID)
			}
		})
	})
	var identities []mc.Identity
	for _, i := range v.state.Config.Peek().Identities {
		if i.AccountID == ac.ID {
			identities = append(identities, i)
		}
	}
	if len(identities) == 0 {
		ui.Text("尚未添加独立发件身份").Style(v.muted())
		ui.Text("独立发件身份使用自己的发件地址和 SMTP 设置，收信继续共用当前邮箱。").Style(v.muted(), wide)
		return
	}
	ui.ScrollView().Style(wide, grow).Children(func() {
		ui.Column().Style(wide, s.Gap(8)).Children(func() {
			for _, i := range identities {
				v.identityRow(i)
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

func (v *View) endpointSummary(label, protocol string, ep mc.Endpoint) {
	ui.Column().Style(grow, s.Width(0), s.Padding(14), s.Gap(4), s.Radius(10), s.Background(s.Palette.Background)).Children(func() {
		ui.Text(label + " · " + protocol).Style(v.muted())
		ui.Text(endpointLabel(ep)).Style(s.FontWeight(s.Bold), wide).Selectable()
		if ep.Security != "" {
			ui.Text("加密 · " + ep.Security).Style(v.muted())
		}
	})
}

func (v *View) preferenceSettings() {
	ui.Text("阅读与外观").Style(v.heading())
	ui.Text("调整邮件列表密度、界面字号和主题。摘要与附件标记只取自已缓存的邮件，不会额外下载正文或改变已读状态。").Style(v.muted(), wide)
	ui.Divider()
	ui.Column().Style(wide, s.Gap(14), s.MaxWidth(560)).Children(func() {
		row := func(label string, control func()) {
			ui.Row().Style(wide, s.Gap(12), s.Align(s.Center)).Children(func() {
				ui.Text(label).Style(v.muted(), s.Width(96))
				control()
			})
		}
		row("列表密度", func() {
			ui.SelectNamed(v.state.Density, []string{DensityComfortable, DensityCompact}, func(val string) string {
				if val == DensityCompact {
					return "紧凑（两行）"
				}
				return "舒适（三行，含正文摘要）"
			}).Label("列表密度").Style(grow)
		})
		row("字号", func() {
			ui.Select(v.state.TextSize, []string{TextSizeStandard, TextSizeLarge, TextSizeLargest}).Label("字号").Style(grow)
		})
		row("主题", func() {
			ui.Select(v.state.Appearance, []string{AppearanceSystem, AppearanceLight, AppearanceDark}).Label("主题").Style(grow)
		})
	})
	ui.Text("偏好随窗口栏宽一起保存在本机，正常退出后下次启动继续生效。").Style(v.muted(), wide)
}

func (v *View) identityRow(i mc.Identity) {
	name := i.Name
	if name == "" {
		name = i.Email
	}
	ui.Row().Style(wide, s.Align(s.Center), s.Gap(10), s.Padding(12), s.Radius(10), s.Background(s.Palette.Background)).Children(func() {
		ui.Column().Style(grow, s.Gap(3)).Children(func() {
			ui.Text(name).Style(s.FontWeight(s.Bold), s.MaxLines(1)).Tooltip(i.Email)
			ui.Text(i.Email+"  ·  SMTP "+endpointLabel(i.Outgoing)).Style(v.muted(), wide).Selectable()
		})
		ui.Button("编辑发件身份").Disabled(v.state.Locked).OnClick(func() {
			if v.actions.EditIdentity != nil {
				v.actions.EditIdentity(i.AccountID, i.ID)
			}
		})
	})
}
