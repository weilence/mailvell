package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (v *View) settings() {
	ui.Column().Style(wide, grow, s.Padding(20, 24), s.Gap(16)).Children(func() {
		ui.Row().Style(wide, grow, s.Gap(16), s.MinHeight(0)).Children(func() {
			v.settingsCategories()
			ui.Column().Style(grow, s.Height(s.Fill), s.Padding(24), s.Gap(14), s.Radius(12), s.Background(s.Palette.Surface)).Children(func() {
				ui.Dynamic(func() {
					if v.state.NetworkOpen.Get() {
						v.networkSettings()
						return
					}
					if v.state.PrivacyOpen.Get() {
						v.privacySettings()
						return
					}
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
					v.preferenceSettings()
				})
			})
		})
	})
}

func (v *View) settingsCategories() {
	item := s.Of(flat, wide, s.Justify(s.Start), s.Height(48), s.PaddingX(10))
	ui.Column().Style(s.Width(232), s.Height(s.Fill), s.Padding(10), s.Gap(4), s.Radius(12), s.Background(s.Palette.Surface)).Children(func() {
		ui.Dynamic(func() {
			el := ui.Button("").Label("阅读与外观").Tooltip("启动时的行为、列表密度、字号与主题").Style(item).Disabled(v.state.Locked).OnClick(func() {
				v.state.PrefsOpen.Set(true)
				v.state.StorageOpen.Set(false)
				v.state.SyncOpen.Set(false)
				v.state.PrivacyOpen.Set(false)
				v.state.NetworkOpen.Set(false)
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
			el := ui.Button("").Label("存储与缓存").Tooltip("本地数据加密、自动离线范围与正文缓存上限").Style(item).Disabled(v.state.Locked).OnClick(func() {
				v.state.PrefsOpen.Set(false)
				v.state.StorageOpen.Set(true)
				v.state.SyncOpen.Set(false)
				v.state.PrivacyOpen.Set(false)
				v.state.NetworkOpen.Set(false)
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
					ui.Text("本地加密、离线范围与缓存上限").Style(v.muted(), wide, s.MaxLines(1))
				})
			})
		})
		ui.Dynamic(func() {
			el := ui.Button("").Label("同步与自动保存").Tooltip("后台同步节奏与草稿自动保存防抖").Style(item).Disabled(v.state.Locked).OnClick(func() {
				v.state.PrefsOpen.Set(false)
				v.state.StorageOpen.Set(false)
				v.state.SyncOpen.Set(true)
				v.state.PrivacyOpen.Set(false)
				v.state.NetworkOpen.Set(false)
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
		ui.Dynamic(func() {
			el := ui.Button("").Label("邮件隐私").Tooltip("远程图片模式、发件人例外与命令行访问").Style(item).Disabled(v.state.Locked).OnClick(func() {
				v.state.PrefsOpen.Set(false)
				v.state.StorageOpen.Set(false)
				v.state.SyncOpen.Set(false)
				v.state.PrivacyOpen.Set(true)
				v.state.NetworkOpen.Set(false)
			})
			if v.state.PrivacyOpen.Get() {
				el.Style(active)
			}
			el.Children(func() {
				ui.Column().Style(grow, s.Gap(0)).Children(func() {
					ui.Text("邮件隐私").Style(wide, s.MaxLines(1))
					ui.Text("远程图片模式与可信发件人").Style(v.muted(), wide, s.MaxLines(1))
				})
			})
		})
		ui.Dynamic(func() {
			el := ui.Button("").Label("网络与代理").Tooltip("远程图片连接设置").Style(item).Disabled(v.state.Locked).OnClick(func() {
				v.state.PrefsOpen.Set(false)
				v.state.StorageOpen.Set(false)
				v.state.SyncOpen.Set(false)
				v.state.PrivacyOpen.Set(false)
				v.state.NetworkOpen.Set(true)
			})
			if v.state.NetworkOpen.Get() {
				el.Style(active)
			}
			el.Children(func() {
				ui.Column().Style(grow, s.Gap(0)).Children(func() {
					ui.Text("网络与代理").Style(wide, s.MaxLines(1))
					ui.Text("远程图片连接设置").Style(v.muted(), wide, s.MaxLines(1))
				})
			})
		})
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
		row("启动时", func() {
			ui.Select(v.state.Startup, []string{ResumeReading, OpenInbox, ResumeFolder}).Label("启动时").Style(grow)
		})
		row("列表密度", func() {
			ui.SelectNamed(v.state.Density, []string{DensityComfortable, DensityStandard, DensityCompact}, func(val string) string {
				if val == DensityStandard {
					return "标准（三行，含正文摘要）"
				}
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
