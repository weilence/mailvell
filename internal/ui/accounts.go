package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func setupHint(address string) string {
	email := strings.TrimSpace(address)
	if email == "" {
		return "填写邮件地址后，可使用浏览器登录或填写服务商授权码。"
	}
	if p, ok := account.LookupPreset(email); ok {
		return p.Hint
	}
	_, domain, ok := strings.Cut(strings.ToLower(email), "@")
	if !ok || !strings.Contains(domain, ".") {
		return "请输入完整的邮箱地址，例如 name@163.com。"
	}
	return "企业邮箱可选择 Google 或 Microsoft 365 登录，其他邮箱可手动设置。"
}

func (v *View) accounts() {
	ui.Column().Style(wide, grow, s.Padding(20, 24), s.Gap(16)).Children(func() {
		if v.actions.PlainStorage {
			ui.Text("明文模式 · 密码和授权码可填 env:MAILVELL_SECRET_WORK，文件只保存变量名。直接输入的密码和 OAuth 刷新令牌将明文保存。").Style(wide, v.muted())
		}
		ui.Row().Style(wide, grow, s.Gap(16), s.MinHeight(0)).Children(func() {
			v.accountsList()
			ui.Column().Style(grow, s.Height(s.Fill), s.Padding(24), s.Gap(14), s.Radius(12), s.Background(s.Palette.Surface)).Children(func() {
				ui.Dynamic(func() {
					selected := v.state.SettingsID.Get()
					if selected == RecoveryID {
						v.recoveryPanel()
						return
					}
					_ = v.state.Config.Get()
					if selected == NewAccountID && v.state.NewAccountEditor != nil {
						v.accountEditor(v.state.NewAccountEditor, account.Account{}, true)
						return
					}
					ac, ok := v.settingsAccount()
					if !ok {
						ui.Text("还没有邮箱账户").Style(v.heading())
						ui.Text("点击左侧「添加邮箱」，在右侧填写账号信息。").Style(v.muted(), wide)
						return
					}
					if ed := v.state.ActiveIdentityEditor.Get(); ed != nil && ed.AccountID == ac.ID {
						v.identityEditor(ed, ac)
						return
					}
					v.accountEditor(v.state.AccountEditorFor(ac), ac, false)
				})
			})
		})
		ui.AlertDialog(v.state.ConfirmAccounts, "放弃未保存的修改？", "关闭账号管理会放弃所有邮箱和发件身份尚未保存的修改。",
			ui.AlertButton{Label: "继续编辑"},
			ui.AlertButton{Label: "放弃并关闭", Destructive: true, OnClick: func() {
				if v.actions.DiscardAccounts != nil {
					v.actions.DiscardAccounts()
				}
			}},
		)
	})
}

// settingsAccount resolves the account whose details the account-management
// window and its forms act on.
func (v *View) settingsAccount() (account.Account, bool) {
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
	return account.Account{}, false
}

func (v *View) accountsList() {
	item := s.Of(flat, wide, s.Justify(s.Start), s.Height(48), s.PaddingX(10))
	ui.Column().Style(s.Width(232), s.Height(s.Fill), s.Padding(10), s.Gap(4), s.Radius(12), s.Background(s.Palette.Surface)).Children(func() {
		ui.Text("邮箱账户").Style(v.muted(), s.PaddingX(10), s.PaddingY(6))
		ui.ScrollView().Style(wide, grow).Children(func() {
			ui.Column().Style(wide, s.Gap(2)).Children(func() {
				ui.Dynamic(func() {
					selected := v.state.SettingsID.Get()
					if selected != NewAccountID && selected != RecoveryID {
						if ac, ok := v.settingsAccount(); ok {
							selected = ac.ID
						}
					}
					for _, ac := range v.state.Config.Get().Accounts {
						el := ui.Button("").Label(accountName(ac)).Tooltip(ac.Email).Style(item).Disabled(v.state.Locked).OnClick(func() {
							v.state.LeaveIdentityEdit()
							v.state.SettingsID.Set(ac.ID)
						})
						if ac.ID == selected {
							el.Style(active)
						}
						el.Children(func() {
							ui.Column().Style(grow, s.Gap(0)).Children(func() {
								ui.Text(accountName(ac)).Style(wide, s.MaxLines(1))
								ui.Text(ac.Email).Style(v.muted(), wide, s.MaxLines(1))
							})
						})
					}
					if draft := v.state.NewAccountEditor; draft != nil {
						el := ui.Button("").Label("新邮箱").Tooltip("新邮箱，尚未保存").Style(item).Disabled(v.state.Locked).OnClick(func() {
							v.state.LeaveIdentityEdit()
							v.state.SettingsID.Set(NewAccountID)
						})
						if selected == NewAccountID {
							el.Style(active)
						}
						el.Children(func() {
							ui.Column().Style(grow, s.Gap(0)).Children(func() {
								ui.Text(func() string {
									if email := strings.TrimSpace(draft.Email.Get()); email != "" {
										return email
									}
									return "新邮箱"
								}).Style(wide, s.MaxLines(1), s.FontWeight(s.Bold))
								ui.Text("未保存").Style(v.muted(), wide, s.MaxLines(1))
							})
						})
					}
					if len(v.state.Config.Get().Accounts) == 0 && v.state.NewAccountEditor == nil {
						ui.Text("尚未添加邮箱").Style(v.muted(), s.Padding(10))
					}
				})
			})
		})
		ui.Divider()
		if !v.actions.PlainStorage && v.actions.DiscoverAccounts != nil {
			ui.Button("从已保存的邮箱添加").Style(nav).Disabled(v.state.Locked).OnClick(v.actions.DiscoverAccounts)
			ui.Button("加密配置迁移").Style(nav).Disabled(v.state.Locked).OnClick(func() {
				v.state.LeaveIdentityEdit()
				v.state.Recovery.Set(&Recovery{File: true})
				v.state.SettingsID.Set(RecoveryID)
			})
		}
		ui.Button("").Label("添加邮箱").Style(nav).Disabled(v.state.Locked).OnClick(func() {
			v.state.StartNewAccount()
		}).Children(func() {
			ui.Icon(addIcon).Style(s.FontSize(17))
			ui.Text("添加邮箱")
		})
	})
}

func (v *View) accountEditor(ed *AccountEditor, saved account.Account, isNew bool) {
	ui.Column().Style(wide, grow, s.MinHeight(0), s.Gap(12)).Children(func() {
		ui.Row().Style(wide, s.Align(s.Center), s.Gap(12)).Children(func() {
			ui.Column().Style(grow, s.Width(0), s.Gap(2)).Children(func() {
				ui.Text(func() string {
					if isNew {
						return "新邮箱 · 尚未保存"
					}
					return "邮箱账号"
				}).Style(v.muted(), v.font(12))
				ui.Text(func() string {
					if name := strings.TrimSpace(ed.Name.Get()); name != "" {
						return name
					}
					if email := strings.TrimSpace(ed.Email.Get()); email != "" {
						return email
					}
					return "新邮箱"
				}).Style(v.heading(), wide, s.MaxLines(1))
			})
			ui.Watch(ed.MicrosoftConnection.Get, func(next, prev string) {
				if next != prev {
					ed.Error.Set("")
				}
			})
			ui.Watch(ed.GoogleConnection.Get, func(next, prev string) {
				if prev != "" && next != prev {
					ed.Secret.Set("")
					ed.Error.Set("")
				}
			})
			if isNew {
				ui.Button("取消").Disabled(v.state.Locked).OnClick(v.cancelNewAccount)
				ui.Watch(ed.Email.Get, func(next, prev string) {
					if next != prev && prev != "" {
						ed.Secret.Set("")
						ed.Error.Set("")
					}
				})
				browser := ui.NewMemo(func() oauth.Provider {
					if ed.Manual.Get() {
						return ""
					}
					p, _ := account.LookupPreset(ed.Email.Get())
					if p.Browser == oauth.Google && googleProtocol(ed.GoogleConnection.Get()) == account.Gmail {
						return oauth.Google
					}
					if p.BrowserOnly || strings.TrimSpace(ed.Secret.Get()) == "" {
						return p.Browser
					}
					return ""
				})
				ui.PrimaryButton(func() string {
					if ed.Manual.Get() {
						return "保存并添加"
					}
					switch browser.Get() {
					case oauth.Google:
						return "使用 Google 登录"
					case oauth.Outlook:
						return "使用 Outlook.com 登录"
					}
					return "验证并添加"
				}).Disabled(func() bool {
					if v.state.Locked.Get() {
						return true
					}
					if ed.Manual.Get() || browser.Get() != "" {
						return false
					}
					_, ok := account.LookupPreset(strings.TrimSpace(ed.Email.Get()))
					return !ok || strings.TrimSpace(ed.Secret.Get()) == ""
				}).OnClick(func() {
					v.submitAccount(ed, isNew, !ed.Manual.Peek(), browser.Peek())
				})
			} else {
				confirm := ui.NewSignal(false)
				ui.Button("删除账号").Style(s.TextColor(s.Palette.Danger)).Disabled(v.state.Locked).OnClick(func() { confirm.Set(true) })
				if !v.actions.PlainStorage && mc.Discoverable(saved) {
					ui.AlertDialog(confirm, "从本机移除账号？", saved.Email+" 的本机缓存和独立发件身份会删除。保留收发凭证可稍后重新添加。删除同步凭证也会影响其他设备，服务器邮件不受影响。",
						ui.AlertButton{Label: "取消"},
						ui.AlertButton{Label: "同时删除同步凭证", Destructive: true, OnClick: func() { v.actions.DeleteAccount(ed, true) }},
						ui.AlertButton{Label: "仅从本机移除", OnClick: func() { v.actions.DeleteAccount(ed, false) }},
					)
				} else {
					ui.AlertDialog(confirm, "从本机删除账号？", saved.Email+" 的本地邮件缓存、发件身份和登录凭证将被删除。草稿和附件会保留，发送前需重新选择发件人。服务器邮件不受影响。",
						ui.AlertButton{Label: "取消"},
						ui.AlertButton{Label: "确认删除", Destructive: true, OnClick: func() {
							if v.actions.DeleteAccount != nil {
								v.actions.DeleteAccount(ed, false)
							}
						}},
					)
				}
				dirty := ui.NewMemo(func() bool { return ed.changed(saved) })
				needsAuth := ui.NewMemo(func() bool { return ed.needsAuthorization(saved) })
				ui.Button("重置").Disabled(func() bool { return v.state.Locked.Get() || !dirty.Get() && ed.Error.Get() == "" }).OnClick(func() { ed.reset(saved) })
				ui.PrimaryButton(func() string {
					if needsAuth.Get() {
						return "重新授权并保存"
					}
					return "保存更改"
				}).Disabled(func() bool { return v.state.Locked.Get() || !dirty.Get() || ed.validationMessage(saved) != "" }).OnClick(func() {
					var provider oauth.Provider
					if needsAuth.Peek() {
						provider = saved.Grant.Provider
						if provider == "" {
							provider = saved.UpgradeProvider()
						}
					}
					v.submitAccount(ed, false, false, provider)
				})
			}
		})
		if isNew && !v.actions.PlainStorage {
			ui.Text("邮箱密码和授权码保存在系统凭证库中，系统支持并开启同步时可在其他设备使用。").Style(wide, v.muted(), v.font(12))
		}
		ui.Show(v.state.Authorizing.Get, func() {
			ui.Row().Style(wide, s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text("请在系统浏览器中完成授权，随后将验证邮箱连接。").Style(grow, v.muted())
				ui.Button("取消授权").OnClick(func() {
					if v.actions.CancelAuthorization != nil {
						v.actions.CancelAuthorization()
					}
				})
			})
		})
		message := ui.NewMemo(func() string {
			if msg := ed.validationMessage(saved); msg != "" {
				return msg
			}
			return ed.Error.Get()
		})
		ui.Show(func() bool { return message.Get() != "" }, func() {
			ui.Text(message.Get).Style(wide, s.TextColor(s.Palette.Danger), v.font(13), s.MaxLines(3)).
				Tooltip(message.Get).Selectable()
		})
		ui.ScrollView().Disabled(v.state.Locked).Style(wide, grow).Children(func() {
			ui.Column().Style(wide, s.Gap(16)).Children(func() {
				ui.Column().Style(wide, s.Gap(10)).Children(func() {
					v.editorField("显示名称", ed.Name, "可选", false)
					if isNew {
						v.editorField("邮件地址", ed.Email, "name@example.com", false)
					} else {
						v.savedConnection(ed, saved)
					}
					if isNew {
						ui.Dynamic(func() {
							if ed.Manual.Get() {
								return
							}
							v.browserLoginOptions(ed)
							v.quickPresetHint(ed)
							ui.Row().Style(wide, s.Align(s.Center), s.Gap(8)).Children(func() {
								ui.Button("手动设置").OnClick(func() {
									ed.Error.Set("")
									if p, ok := account.LookupPreset(strings.TrimSpace(ed.Email.Peek())); ok {
										ed.applyPreset(p)
									}
									ed.Manual.Set(true)
								})
								ui.Text("需要自定义 IMAP、SMTP 或分别填写密码时使用。").Style(v.muted(), wide, v.font(13))
							})
						})
					}
				})
				if isNew {
					ui.Dynamic(func() {
						if !ed.Manual.Get() {
							return
						}
						ui.Column().Style(wide, s.Gap(10)).Children(func() {
							ui.Row().Style(wide, s.Align(s.Center)).Children(func() {
								ui.Text("收发服务器设置").Style(v.font(14), s.FontWeight(s.Bold), grow)
								ui.Button("返回快速配置").OnClick(func() {
									ed.Error.Set("")
									ed.Manual.Set(false)
								})
							})
							v.serverEditor(ed, false)
							ui.Collapsible("发信与已发送", ed.DeliveryOpen, func() { v.deliveryOptions(ed.SentFolder, ed.ServerSaves) })
						})
					})
				} else {
					ui.Column().Style(wide, s.Gap(16)).Children(func() {
						if saved.Grant.ID == "" {
							ui.Show(func() bool { return !ed.Upgrade.Get() }, func() {
								ui.Collapsible("收发服务器设置", ed.ServersOpen, func() { v.serverEditor(ed, true) })
							})
						}
						ui.Dynamic(func() {
							if ed.MicrosoftConnection.Get() == graphOption {
								ui.Text("已发送副本由 Microsoft 自动保存。").Style(v.muted(), wide)
							} else if googleProtocol(ed.GoogleConnection.Get()) == account.Gmail {
								ui.Text("已发送副本由 Google 自动保存。").Style(v.muted(), wide)
							} else {
								ui.Collapsible("发信与已发送", ed.DeliveryOpen, func() { v.deliveryOptions(ed.SentFolder, ed.ServerSaves) })
							}
						})
					})
					ui.Divider()
					v.identitiesSection(saved)
				}
			})
		})
	})
}

func (v *View) editorField(label string, sig *ui.Signal[string], placeholder string, password bool) {
	ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(v.muted(), s.Width(120))
		input := ui.TextInput(sig)
		if placeholder != "" {
			input.Placeholder(placeholder)
		}
		if password {
			input.Password(true)
		}
		input.Label(label).Style(grow)
	})
}

func (v *View) stackedField(caption, label string, sig *ui.Signal[string], placeholder string, password bool) {
	ui.Column().Style(wide, s.Gap(3)).Children(func() {
		ui.Text(caption).Style(v.muted(), v.font(12))
		input := ui.TextInput(sig)
		if placeholder != "" {
			input.Placeholder(placeholder)
		}
		if password {
			input.Password(true)
		}
		input.Label(label).Style(wide)
	})
}

func (v *View) savedConnection(ed *AccountEditor, saved account.Account) {
	provider := saved.Grant.Provider
	if provider == "" {
		provider = saved.UpgradeProvider()
		ui.Dynamic(func() {
			if ed.Upgrade.Get() {
				ui.Text(saved.Email).Selectable()
			} else {
				v.editorField("邮件地址", ed.Email, "name@example.com", false)
			}
		})
		if provider != "" {
			preset, _ := account.OAuthPreset(provider, saved.Email)
			ui.Checkbox(ed.Upgrade, "改用 "+preset.Provider+" 登录").Disabled(func() bool { return ed.serverChanged(saved) }).Tooltip("请先保存或重置邮箱地址及服务器修改。授权后将替换收发密码。")
			ui.Watch(ed.Upgrade.Get, func(next, prev bool) {
				if !next && prev {
					ed.MicrosoftConnection.Set(microsoftOption(saved))
					ed.GoogleConnection.Set(googleOption(saved))
				}
			})
		}
	} else {
		ui.Text(saved.Email).Selectable()
	}
	ui.Text("连接设置").Style(v.font(14), s.FontWeight(s.Bold))
	ui.Dynamic(func() {
		if saved.Grant.ID == "" && !ed.Upgrade.Get() {
			ui.Text("IMAP + SMTP · 密码 / 授权码").Style(v.muted())
		} else {
			preset, _ := account.OAuthPreset(provider, saved.Email)
			if provider == oauth.Google {
				ui.Text("Google · OAuth 2.0").Style(v.muted())
				v.googleConnection(ed)
			} else {
				ui.Text(preset.Provider + " · OAuth 2.0").Style(v.muted())
				v.microsoftConnection(ed)
			}
			ui.Dynamic(func() {
				if v.state.Authorizing.Get() {
					ui.Text("正在授权…").Style(v.muted())
					return
				}
				if ed.needsAuthorization(saved) {
					ui.Text("需要重新授权").Style(s.TextColor(s.Palette.Accent))
					hint := "验证成功后将保存全部更改。"
					if ed.connectionChanged(saved) {
						hint = "验证成功后将保存全部更改并重新同步邮件。原协议缓存会保留，请先处理待同步和待归档任务。"
					}
					ui.Text(hint).Style(wide, v.muted(), v.font(12))
					return
				}
				expired := v.state.ExpiredGrants.Has(saved.Grant.ID)
				ui.Row().Style(wide, s.Align(s.Center), s.Gap(10)).Children(func() {
					if expired {
						ui.Text("授权失效").Style(s.TextColor(s.Palette.Danger))
					} else {
						ui.Text("已授权").Style(v.muted())
					}
					ui.Button("重新授权").Disabled(v.state.Locked).Tooltip("仅更新当前凭证，保留未保存的修改").OnClick(func() {
						if v.actions.SaveAccount != nil {
							v.actions.SaveAccount(AccountSubmission{ID: saved.ID, Editor: ed, Provider: provider, Protocol: saved.Protocol(), RefreshOnly: true}, nil)
						}
					})
				})
			})
		}
	})
	if saved.Protocol() == account.IMAP {
		ui.Show(func() bool { return !ed.needsAuthorization(saved) }, func() {
			ui.Text(func() string {
				return "收信 " + serverSummary(ed.Incoming) + "   ·   发信 " + serverSummary(ed.Outgoing)
			}).Style(v.muted(), wide, v.font(13))
		})
	}
}

func (v *View) googleConnection(ed *AccountEditor) {
	ui.Row().Style(wide, s.Align(s.Center), s.Gap(10)).Children(func() {
		ui.Text("Google 连接方式").Style(v.muted(), s.Width(120))
		ui.Select(ed.GoogleConnection, []string{gmailAPIOption, imapOption}).Label("Google 连接方式").Style(grow)
	})
	ui.Text(func() string {
		if googleProtocol(ed.GoogleConnection.Get()) == account.Gmail {
			return "支持 Gmail 标签、会话和在线搜索，需要启用 Gmail API。"
		}
		return "使用标准文件夹收发邮件。Google 登录需要完整邮件访问权限。"
	}).Style(v.muted(), wide, v.font(12))
}

func (v *View) microsoftConnection(ed *AccountEditor) {
	ui.Row().Style(wide, s.Align(s.Center), s.Gap(10)).Children(func() {
		ui.Text("微软连接方式").Style(v.muted(), s.Width(120))
		ui.Select(ed.MicrosoftConnection, []string{graphOption, imapOption}).Label("微软连接方式").Style(grow)
	})
	ui.Text(func() string {
		if ed.MicrosoftConnection.Get() == graphOption {
			return "通过 Microsoft Graph 收发邮件，无需开启 IMAP 和 SMTP。"
		}
		return "请在邮箱设置中启用 IMAP，并允许 SMTP 登录。"
	}).Style(v.muted(), wide, v.font(12))
}

func (v *View) browserLoginOptions(ed *AccountEditor) {
	ui.Show(func() bool {
		p, known := account.LookupPreset(ed.Email.Get())
		return p.Browser.Supports(account.Graph) || (!known && strings.Contains(ed.Email.Get(), "@"))
	}, func() { v.microsoftConnection(ed) })
	ui.Show(func() bool {
		p, known := account.LookupPreset(ed.Email.Get())
		return p.Browser == oauth.Google || (!known && strings.Contains(ed.Email.Get(), "@"))
	}, func() { v.googleConnection(ed) })
	ui.Show(func() bool { _, known := account.LookupPreset(ed.Email.Get()); return !known }, func() {
		ui.Row().Style(wide, s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("浏览器登录").Style(v.muted(), s.Width(96))
			for _, option := range []struct {
				name     string
				provider oauth.Provider
			}{
				{"Google", oauth.Google}, {"Outlook.com", oauth.Outlook}, {"Microsoft 365", oauth.Microsoft365},
			} {
				ui.Button(option.name).Disabled(func() bool {
					return v.state.Locked.Get() || strings.TrimSpace(ed.Email.Get()) == ""
				}).OnClick(func() { v.submitAccount(ed, true, false, option.provider) })
			}
		})
	})
	ui.Show(func() bool { p, known := account.LookupPreset(ed.Email.Get()); return !known || p.Browser != "" }, func() {
		ui.Text("通过系统浏览器授权收发邮件，无需提供登录密码。").Style(v.muted(), wide, v.font(12))
	})
	ui.Show(func() bool {
		p, known := account.LookupPreset(ed.Email.Get())
		return known && !p.BrowserOnly && (p.Browser != oauth.Google || googleProtocol(ed.GoogleConnection.Get()) == account.IMAP)
	}, func() {
		v.editorField("密码 / 授权码", ed.Secret, "服务商授权码或应用专用密码", true)
	})
}

func (v *View) quickPresetHint(ed *AccountEditor) {
	ui.Column().Style(wide, s.Padding(12), s.Gap(4), s.Radius(10), s.Background(s.Palette.Background)).Children(func() {
		ui.Text(func() string {
			if p, ok := account.LookupPreset(strings.TrimSpace(ed.Email.Get())); ok {
				return "已识别 · " + p.Provider
			}
			return "快速配置"
		}).Style(s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent), v.font(13))
		ui.Text(func() string { return setupHint(ed.Email.Get()) }).Style(wide, v.font(13))
		ui.Show(func() bool {
			_, ok := account.LookupPreset(strings.TrimSpace(ed.Email.Get()))
			return ok
		}, func() {
			ui.Text(func() string {
				p, _ := account.LookupPreset(strings.TrimSpace(ed.Email.Get()))
				if p.Browser == oauth.Google && googleProtocol(ed.GoogleConnection.Get()) == account.Gmail {
					return "Google 登录 · 使用 Gmail API 收发邮件"
				}
				if p.Browser.Supports(account.Graph) && ed.MicrosoftConnection.Get() == graphOption {
					return "Microsoft 登录 · 使用 Microsoft Graph 收发邮件"
				}
				if p.Browser != "" && strings.TrimSpace(ed.Secret.Get()) == "" {
					p, _ = account.OAuthPresetFor(p.Browser, account.IMAP, strings.TrimSpace(ed.Email.Get()))
				}
				return "收信 " + p.Incoming.Address() + "（" + p.Incoming.Security + "） · 发信 " + p.Outgoing.Address() + "（" + p.Outgoing.Security + "）"
			}).Style(v.muted(), wide, v.font(12))
		})
	})
}

func serverSummary(f ServerDraft) string {
	host := strings.TrimSpace(f.Host.Get())
	port := strings.TrimSpace(f.Port.Get())
	if host == "" {
		return "未设置"
	}
	if port == "" {
		return host
	}
	return host + ":" + port
}

func (v *View) serverEditor(ed *AccountEditor, existing bool) {
	ui.Column().Style(wide, s.Gap(10)).Children(func() {
		ui.Text(func() string {
			if existing {
				return "服务器或邮箱地址改变后，需要重新填写对应密码；密码留空时沿用已保存的凭证。"
			}
			return "登录名留空时使用邮箱地址；请填写收信和发信密码。"
		}).Style(v.muted(), wide, v.font(13))
		ui.Row().Style(wide, s.Gap(12)).Children(func() {
			v.serverEditPanel("IMAP", "收信", &ed.Incoming, existing)
			v.serverEditPanel("SMTP", "发信", &ed.Outgoing, existing)
		})
	})
}

func (v *View) serverEditPanel(protocol, label string, f *ServerDraft, existing bool) {
	hostPlaceholder := "imap.example.com"
	if protocol == "SMTP" {
		hostPlaceholder = "smtp.example.com"
	}
	passwordPlaceholder := "密码 / 授权码"
	if existing {
		passwordPlaceholder = "留空沿用已保存凭证"
	}
	ui.Column().Style(grow, s.Width(0), s.Padding(14), s.Gap(8), s.Radius(10), s.Background(s.Palette.Background)).Children(func() {
		ui.Text(label).Style(s.FontWeight(s.Bold), v.font(14))
		v.stackedField("服务器", protocol+" 服务器", f.Host, hostPlaceholder, false)
		ui.Row().Style(wide, s.Gap(8)).Children(func() {
			ui.Column().Style(grow, s.Gap(3)).Children(func() {
				ui.Text("端口").Style(v.muted(), v.font(12))
				ui.TextInput(f.Port).Label(label + "端口").Style(wide)
			})
			ui.Column().Style(grow, s.Gap(3)).Children(func() {
				ui.Text("加密").Style(v.muted(), v.font(12))
				ui.Select(f.Security, []string{"TLS", "STARTTLS"}).Label(label + "加密").Style(wide)
			})
		})
		v.stackedField("登录名", label+"登录名", f.Username, "留空使用邮箱地址", false)
		v.stackedField("密码", label+"密码", f.Password, passwordPlaceholder, true)
	})
}

func (v *View) deliveryOptions(sentFolder *ui.Signal[string], serverSaves *ui.Signal[bool]) {
	ui.Column().Style(wide, s.Gap(10)).Children(func() {
		v.editorField("已发送文件夹", sentFolder, "留空时根据服务商自动识别", false)
		ui.Checkbox(serverSaves, "服务商自动保存已发送邮件，跳过 IMAP 追加")
		ui.Text("勾选后 Mailvell 不再通过 IMAP 追加已发送副本；仅确认服务商已自动保存时勾选。").Style(v.muted(), wide, v.font(13))
	})
}

func (v *View) identitiesSection(ac account.Account) {
	ui.Column().Style(wide, s.Gap(10)).Children(func() {
		ui.Row().Style(wide, s.Align(s.Center)).Children(func() {
			ui.Text("独立发件身份").Style(v.font(16), s.FontWeight(s.Bold), grow)
			ui.PrimaryButton("添加发件身份").Disabled(v.state.Locked).OnClick(func() {
				v.state.BeginNewIdentity(ac.ID)
			})
		})
		var identities []account.Identity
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
		ui.Column().Style(wide, s.Gap(8)).Children(func() {
			for _, i := range identities {
				v.identityRow(i)
			}
		})
	})
}

func (v *View) submitAccount(ed *AccountEditor, isNew, quick bool, provider oauth.Provider) {
	if v.actions.SaveAccount == nil {
		return
	}
	email := strings.TrimSpace(ed.Email.Peek())
	protocol := account.IMAP
	if provider.Supports(account.Graph) && ed.MicrosoftConnection.Peek() == graphOption {
		protocol = account.Graph
	}
	if provider == oauth.Google {
		protocol = googleProtocol(ed.GoogleConnection.Peek())
	}
	sub := AccountSubmission{Protocol: protocol,
		Provider: provider,
		Editor:   ed, ID: ed.ID, Name: strings.TrimSpace(ed.Name.Peek()), Email: email,
		SentFolder: strings.TrimSpace(ed.SentFolder.Peek()), ServerSaves: ed.ServerSaves.Peek(),
		Incoming: ed.Incoming.endpoint(email), Outgoing: ed.Outgoing.endpoint(email),
		IMAPPassword: ed.Incoming.Password.Peek(), SMTPPassword: ed.Outgoing.Password.Peek(),
		PresetSecret: ed.Secret.Peek(), QuickPreset: isNew && quick,
	}
	v.actions.SaveAccount(sub, func() {
		ed.Secret.Set("")
		ed.Incoming.Password.Set("")
		ed.Outgoing.Password.Set("")
		ed.Error.Set("")
		if isNew && v.state.NewAccountEditor == ed {
			v.state.NewAccountEditor = nil
		}
	})
}

func (v *View) cancelNewAccount() {
	if v.state.Locked.Peek() {
		return
	}
	v.state.NewAccountEditor = nil
	next := ""
	cfg := v.state.Config.Peek()
	current := v.state.Box.Peek().Account.ID
	for _, ac := range cfg.Accounts {
		if ac.ID == current {
			next = current
			break
		}
	}
	if next == "" && len(cfg.Accounts) > 0 {
		next = cfg.Accounts[0].ID
	}
	v.state.SettingsID.Set(next)
}

func endpointLabel(ep account.Endpoint) string {
	if ep.Host == "" {
		return "未设置"
	}
	return ep.Address()
}

func (v *View) identityRow(i account.Identity) {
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
			v.state.BeginEditIdentity(i)
		})
	})
}

func (v *View) identityEditor(ed *IdentityEditor, ac account.Account) {
	ui.Column().Style(wide, grow, s.MinHeight(0), s.Gap(12)).Children(func() {
		ui.Row().Style(wide, s.Align(s.Center), s.Gap(12)).Children(func() {
			ui.Column().Style(grow, s.Width(0), s.Gap(2)).Children(func() {
				ui.Text(func() string {
					if ed.ID == "" {
						return "独立发件身份 · 尚未保存"
					}
					return "独立发件身份"
				}).Style(v.muted(), v.font(12))
				ui.Text(func() string { return identityDisplayName(ed) }).Style(v.heading(), wide, s.MaxLines(1))
			})
			ui.Button("取消").Disabled(v.state.Locked).OnClick(func() {
				v.state.CancelIdentityEdit()
			})
			ui.PrimaryButton("保存发件身份").Disabled(v.state.Locked).OnClick(func() {
				v.submitIdentity(ed)
			})
		})
		ui.Show(func() bool { return ed.Error.Get() != "" }, func() {
			ui.Text(ed.Error).Style(wide, s.TextColor(s.Palette.Danger), v.font(13), s.MaxLines(3)).
				Tooltip(func() string { return ed.Error.Get() }).Selectable()
		})
		ui.ScrollView().Style(wide, grow).Children(func() {
			ui.Column().Style(wide, s.Gap(12)).Children(func() {
				ui.Row().Style(wide, s.Align(s.Center), s.Gap(10), s.Padding(10),
					s.Radius(10), s.Background(s.Palette.Background)).Children(func() {
					ui.Text("邮箱账户").Style(v.muted(), s.Width(120))
					ui.Text(ac.Email).Selectable().Style(grow)
				})
				ui.Column().Style(wide, s.Gap(10)).Children(func() {
					ui.Text("发件身份").Style(v.font(14), s.FontWeight(s.Bold))
					v.editorField("发件邮箱地址", ed.Email, "alias@example.com", false)
					v.editorField("显示名称", ed.Name, "可选", false)
				})
				ui.Column().Style(wide, s.Gap(10)).Children(func() {
					ui.Text("SMTP 发信服务器").Style(v.font(14), s.FontWeight(s.Bold))
					v.identityServerPanel(&ed.Outgoing)
				})
				ui.Column().Style(wide, s.Gap(10)).Children(func() {
					ui.Text("发信与已发送").Style(v.font(14), s.FontWeight(s.Bold))
					if ac.Protocol() == account.Graph {
						ui.Checkbox(ed.ServerSaves, "由 SMTP 服务商保存已发送副本")
						ui.Text("Graph 无法导入独立 SMTP 副本，发信前请确认此选项。").Style(v.muted(), wide)
					} else if ac.Protocol() == account.Gmail {
						v.editorField("归档标签", ed.SentFolder, "留空保存到所有邮件，或输入自定义标签名称", false)
						ui.Checkbox(ed.ServerSaves, "SMTP 服务商已保存副本，跳过 Gmail 归档")
					} else {
						v.deliveryOptions(ed.SentFolder, ed.ServerSaves)
					}
				})
			})
		})
	})
}

func (v *View) identityServerPanel(f *ServerDraft) {
	ui.Column().Style(wide, s.Padding(14), s.Gap(8), s.Radius(10), s.Background(s.Palette.Background)).Children(func() {
		ui.Row().Style(wide, s.Gap(10)).Children(func() {
			ui.Column().Style(grow, s.Gap(3)).Children(func() {
				ui.Text("服务器").Style(v.muted(), v.font(12))
				ui.TextInput(f.Host).Placeholder("smtp.example.com").Label("SMTP 服务器").Style(wide)
			})
			ui.Column().Style(s.Width(100), s.Gap(3)).Children(func() {
				ui.Text("端口").Style(v.muted(), v.font(12))
				ui.TextInput(f.Port).Label("发信端口").Style(wide)
			})
		})
		ui.Row().Style(wide, s.Gap(10)).Children(func() {
			ui.Column().Style(grow, s.Gap(3)).Children(func() {
				ui.Text("加密").Style(v.muted(), v.font(12))
				ui.Select(f.Security, []string{"TLS", "STARTTLS"}).Label("发信加密").Style(wide)
			})
			ui.Column().Style(grow, s.Gap(3)).Children(func() {
				ui.Text("登录名").Style(v.muted(), v.font(12))
				ui.TextInput(f.Username).Placeholder("留空使用邮箱地址").Label("发信登录名").Style(wide)
			})
		})
		v.stackedField("密码（必填）", "发信密码", f.Password, "密码 / 授权码", true)
	})
}

func (v *View) submitIdentity(ed *IdentityEditor) {
	if v.actions.SaveIdentity == nil {
		return
	}
	email := strings.TrimSpace(ed.Email.Peek())
	if email == "" {
		ed.Error.Set("请填写发件邮箱地址")
		return
	}
	ed.Error.Set("")
	v.actions.SaveIdentity(IdentitySubmission{
		Editor: ed, AccountID: ed.AccountID, ID: ed.ID,
		Name: strings.TrimSpace(ed.Name.Peek()), Email: email,
		SentFolder: strings.TrimSpace(ed.SentFolder.Peek()), ServerSaves: ed.ServerSaves.Peek(),
		Outgoing: ed.Outgoing.endpoint(email), SMTPPassword: ed.Outgoing.Password.Peek(),
	}, func() {
		ed.Outgoing.Password.Set("")
		ed.Error.Set("")
		v.state.FinishIdentityEdit(ed)
	})
}
