package ui

import (
	"fmt"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	acct "github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
)

var (
	settingsIcon = glyph("M10 2 H14 L14.6 4.6 L16.7 5.8 L19.3 5 L21.3 8.5 L19.3 10.4 V13.6 L21.3 15.5 L19.3 19 L16.7 18.2 L14.6 19.4 L14 22 H10 L9.4 19.4 L7.3 18.2 L4.7 19 L2.7 15.5 L4.7 13.6 V10.4 L2.7 8.5 L4.7 5 L7.3 5.8 L9.4 4.6 Z M15.5 12 A3.5 3.5 0 1 1 8.5 12 A3.5 3.5 0 1 1 15.5 12 Z")
	accountIcon  = glyph("M13 7 A4 4 0 1 1 5 7 A4 4 0 1 1 13 7 Z M2 21 V19 Q2 14 10 14 M21 17 A4 4 0 1 1 13 17 A4 4 0 1 1 21 17 Z M17 11 V13 M17 21 V23 M11 17 H13 M21 17 H23 M12.8 12.8 L14.2 14.2 M19.8 19.8 L21.2 21.2 M12.8 21.2 L14.2 19.8 M19.8 14.2 L21.2 12.8 M17 17 h.01")
	addIcon      = glyph("M5 12 H19 M12 5 V19")
	replyIcon    = glyph("M10 5 L3 11 10 17 V13 Q18 13 21 19 Q21 9 10 9 Z")
	flat         = s.Of(s.BorderWidth(0), s.Background(s.Transparent), s.PaddingX(8), s.Radius(6))
	nav          = s.Of(flat, wide, s.Justify(s.Start), s.Height(36), s.Gap(10))
	sidebarNav   = s.Of(flat, wide, s.Justify(s.Start), s.MinHeight(30), s.PaddingY(5), s.Gap(8),
		s.Pressed(s.Background(s.Palette.SurfacePressed)))
	selectedNav = s.Of(s.Background(s.Palette.Accent.Alpha(.14)), s.FontWeight(s.Bold))
	active      = s.Of(selectedNav, s.Hover(s.Background(s.Palette.Accent.Alpha(.2))))

	threadIcon = glyph("M4 3 H15 Q17 3 17 5 V12 Q17 14 15 14 H8 L3 18 V5 Q3 3 4 3 Z M10 17 H16 L21 21 V10")
)

func glyph(path string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" width="24" height="24"><path fill="none" stroke="black" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" d="` + path + `"/></svg>`))
}

var (
	syncWarningIcon = glyph("M12 3 L22 21 H2 Z M12 9 V14 M12 17 V17.2")
	expandedIcon    = glyph("M6 9 L12 15 18 9")
	collapsedIcon   = glyph("M9 6 L15 12 9 18")
	folderIcon      = glyph("M3 6 Q3 4 5 4 H10 L12 7 H19 Q21 7 21 9 V18 Q21 20 19 20 H5 Q3 20 3 18 Z")
	offlineIcon     = glyph("M5 17 V20 H19 V17 M12 3 V15 M7 10 L12 15 17 10")
	clipIcon        = glyph("M21 11.5 L12 20.5 A5.5 5.5 0 0 1 4.4 12.7 L12.8 4.3 A3.7 3.7 0 0 1 18 9.5 L9.7 17.8 A1.9 1.9 0 0 1 7 15.1 L14.6 7.5")
	folderIcons     = map[string]*ui.SVG{
		"已加星标": glyph("M12 2 L15 9 22 9 17 14 18 21 12 17 6 21 7 14 2 9 9 9 Z"),
		"重要邮件": glyph("M3 5 H15 L21 12 15 19 H3 L9 12 Z"),
		"所有邮件": glyph("M3 5 H21 V19 H3 Z M3 5 L12 13 21 5"),
		"垃圾邮件": glyph("M8 2 H16 L22 8 V16 L16 22 H8 L2 16 V8 Z M12 7 V13 M12 17 V17.1"),
		"收件箱":  glyph("M3 13 L6 5 H18 L21 13 V19 H3 Z M3 13 H8 L10 16 H14 L16 13 H21"),
		"已发送":  glyph("M3 10 L21 3 14 21 11 13 Z M11 13 L21 3"),
		"草稿箱":  glyph("M4 20 L5 15 16 4 20 8 9 19 Z M13 7 L17 11"),
		"归档":   glyph("M3 4 H21 V9 H3 Z M5 9 V20 H19 V9 M10 13 H14"),
		"已删除":  glyph("M3 6 H21 M9 6 V3 H15 V6 M6 6 L7 21 H17 L18 6 M10 10 V17 M14 10 V17"),
	}
)

var iconButton = s.Of(flat, s.Width(34), s.Height(32))

func iconAction(icon *ui.SVG, label string) ui.Element {
	button := ui.Button("").Label(label).Tooltip(label).Style(iconButton)
	button.Children(func() { ui.Icon(icon).Style(s.FontSize(18)) })
	return button
}

func (v *View) sidebar() {
	slim := v.state.SideCollapsed.Get
	ui.Column().Style(full, s.Background(mailSide), s.TextColor(mailInk), s.Padding(6, 12, 0, 12), s.Gap(8), s.Overflow(s.Clip)).Children(func() {
		v.writeButton()
		v.pinnedFolders()
		ui.Row().Style(wide, s.Align(s.Center), s.Gap(4)).Children(func() {
			ui.Text("邮箱").Hidden(slim).Style(grow, v.muted(), v.font(13), s.FontWeight(s.Bold), s.PaddingLeft(8))
			ui.Button("").Label("账号管理").Tooltip("账号管理").Disabled(v.state.Locked).Style(flat, s.PaddingX(4), s.Width(30), s.Height(30)).OnClick(func() {
				if v.actions.OpenAccounts != nil {
					v.actions.OpenAccounts("")
				}
			}).Children(func() { ui.Icon(accountIcon).Style(s.FontSize(20)) })
		})
		ui.ScrollView().Label("邮箱目录").Style(wide, grow).Children(func() {
			ui.Column().Style(wide, s.Gap(2), s.PaddingRight(mailScrollbarGutter), s.When(slim, s.PaddingRight(0))).Children(func() {
				ui.DynamicOnFunc(func() []acct.Account { return v.state.Config.Get().Accounts }, func(accounts []acct.Account) {
					for i, ac := range accounts {
						current := ui.NewMemo(func() bool { return ac.ID == v.state.Box.Get().Account.ID })
						open := v.state.Expanded[ac.ID]
						if open == nil {
							open = ui.NewSignal(current.Peek())
							v.state.Expanded[ac.ID] = open
						}
						accountLabel := accountName(ac)
						status := v.state.AccountStatus(ac)
						expired := func() bool { return ac.Grant.ID != "" && v.state.ExpiredGrants.Has(ac.Grant.ID) }
						detail := func() string {
							text := ac.Email + "\n" + status.Get().summary()
							if expired() {
								text += "\n授权失效，请重新授权"
							}
							return text
						}
						ui.Show(slim, func() {
							ui.ButtonBase().Label(accountLabel+" 的目录").Tooltip(detail).Disabled(v.state.Locked).
								Style(flat, wide, s.Height(38), s.Padding(0), s.When(current.Get, s.Background(mailChosen))).
								Menu(func(m *ui.Menu) { v.folderMenu(m, ac) }).Children(func() { avatar(accountLabel, ac.ID, 24, true) })
						})
						ui.Show(func() bool { return !slim() }, func() {
							account := ui.ButtonBase().Label(accountLabel).Tooltip(detail).
								Description(func() string {
									if open.Get() {
										return detail() + "\n收起文件夹"
									}
									return detail() + "\n展开文件夹"
								}).
								Style(sidebarNav, s.PaddingLeft(4)).
								OnClick(func() { open.Set(!open.Peek()) })
							if i > 0 {
								account.Style(s.MarginTop(6))
							}
							account.Children(func() {
								avatar(accountLabel, ac.ID, 24, true)
								ui.Show(func() bool { return status.Get().Failed || expired() }, func() {
									ui.Icon(syncWarningIcon).Label("同步异常").Style(s.TextColor(s.Palette.Danger), s.FontSize(15), s.NoShrink(true))
								})
								ui.Text(accountLabel).Style(grow, s.MaxLines(1), s.FontWeight(s.Bold), s.When(current.Get, s.TextColor(s.Palette.Accent)))
								ui.Icon(func() *ui.SVG {
									if open.Get() {
										return expandedIcon
									}
									return collapsedIcon
								}).Style(v.muted(), s.NoShrink(true))
							})
							if ac.Grant.ID != "" {
								ui.Show(expired, func() {
									ui.Button("授权失效，重新授权").Style(flat, wide, v.font(13), s.TextColor(s.Palette.Danger)).Disabled(v.state.Locked).OnClick(func() {
										if v.actions.OpenAccounts != nil {
											v.actions.OpenAccounts(ac.ID)
										}
									})
								})
							}
							ui.Show(open.Get, func() {
								v.sidebarFolders(ac, current.Get)
							})
						})
					}
				}, slices.Equal[[]acct.Account])
			})
		})
		ui.Show(func() bool { return !slim() }, v.syncNotices, func() {
			ui.Show(func() bool {
				return v.state.SyncFailed.Get() || v.state.QueueFailed.Get() > 0 || v.state.Pending.Get() || v.state.QueueWait.Get() != "" || v.actions.CacheAvailable != nil && !v.actions.CacheAvailable()
			}, func() {
				iconAction(syncWarningIcon, "查看同步提示").Style(s.TextColor(s.Palette.Danger)).OnClick(func() { v.state.SideCollapsed.Set(false) })
			})
		})
		ui.Divider().Style(wide, s.Background(mailLine))
		ui.Button("").Label("设置").Tooltip("设置 ("+ui.ShortcutText(ui.Cmd, ui.KeyComma)+")").Disabled(v.state.Locked).Style(flat, wide, s.Height(36), s.PaddingLeft(10), s.Gap(10), s.Justify(s.Start), s.When(slim, s.Padding(0), s.Justify(s.Center))).OnClick(v.openSettings).Children(func() {
			ui.Icon(settingsIcon).Style(s.FontSize(17))
			ui.Text("设置").Hidden(slim)
		})
	})
}

func (st SyncStatus) summary() string {
	lines := "等待同步"
	if st.Mode != "" {
		lines = "同步方式：" + st.Mode
	}
	if !st.LastCheck.IsZero() {
		lines += "\n上次同步成功：" + st.LastCheck.Local().Format("2006-01-02 15:04:05")
	}
	if st.Failed {
		lines += "\n收件箱检查失败，将自动重试"
	}
	return lines
}

func (v *View) openSettings() {
	if !v.state.Locked.Peek() && v.actions.OpenSettings != nil {
		v.actions.OpenSettings()
	}
}

func ListDate(date, now time.Time) string {
	if date.IsZero() {
		return ""
	}
	date = date.In(now.Location())
	sameDay := func(d time.Time) bool { return date.Year() == d.Year() && date.YearDay() == d.YearDay() }
	switch {
	case sameDay(now):
		return date.Format("15:04")
	case sameDay(now.AddDate(0, 0, -1)):
		return "昨天"
	case date.Year() == now.Year():
		return date.Format("1月2日")
	default:
		return date.Format("2006/01/02")
	}
}

type messageListKey struct {
	Key
	Child bool
}

func (v *View) messageList(groups *ui.Memo[[][]Row], jump *ui.Signal[*Key]) {
	// The latest mail can appear both as the thread head and as an
	// expanded child, so the virtual list distinguishes their row keys.
	listChoice := ui.NewSignal(messageListKey{})
	expanded := v.state.ExpandedThreads
	var headerFocus Key
	visibleChoice := func() messageListKey {
		key := v.state.Chosen.Get()
		if v.state.Search.Get() == nil {
			if group := threadFor(groups.Get(), key); len(group) > 0 {
				head := group[0]
				if !slices.ContainsFunc(head.Members, expanded.Has) || key == headerFocus {
					return messageListKey{Key: head.Key}
				}
				if key != head.Key || listChoice.Peek() == (messageListKey{Key: key, Child: true}) {
					return messageListKey{Key: key, Child: true}
				}
			}
		}
		return messageListKey{Key: key}
	}
	// Synchronizing the virtual list after a refresh or disclosure is not
	// a new request to open a thread or mark another message as read.
	var synced messageListKey
	ui.Watch(visibleChoice, func(choice, _ messageListKey) {
		synced = choice
		listChoice.Set(choice)
	})
	ui.Watch(listChoice.Get, func(choice, _ messageListKey) {
		if choice == synced {
			return
		}
		synced = choice
		key := choice.Key
		headerFocus = Key{}
		if !choice.Child && v.state.Search.Peek() == nil {
			if group := threadFor(groups.Peek(), key); len(group) > 0 {
				key = v.threadTarget(group)
				headerFocus = key
			}
		}
		same := key == v.state.Chosen.Peek()
		v.state.Chosen.Set(key)
		if jump != nil {
			if same && (choice.Child || headerFocus.UID != 0) {
				jump.Set(&key)
			} else {
				jump.Set(nil)
			}
		}
	})
	ui.Column().Disabled(v.state.Locked).Style(mailPane, s.PaddingX(8)).Children(func() {
		sel := v.selection()
		ui.Show(sel.active.Get, func() { v.selectionBar(sel) }, func() { v.listHeader(sel) })
		local := v.draftSection()
		rows := ui.NewMemoFunc(func() []Row {
			if sv := v.state.Search.Get(); sv != nil {
				return SearchRows(v.state.Box.Get(), sv)
			}
			return threadRows(groups.Get(), expanded.Has)
		}, func(_, _ []Row) bool { return false })
		v.trackList(rows)
		searching := ui.NewMemo(func() bool { return v.state.Search.Get() != nil })
		ui.Show(searching.Get, func() {
			if v.actions.SearchRemote != nil {
				ui.Show(func() bool {
					return v.state.Box.Get().Account.Protocol() == acct.Gmail && v.state.Filters.Get() == (SearchFilters{})
				}, func() {
					ui.Button("在 Gmail 中搜索当前标签").Tooltip("将搜索词发送给 Google，支持 Gmail 搜索语法").
						Disabled(func() bool {
							sv := v.state.Search.Get()
							return sv == nil || sv.Remote && sv.Loading
						}).OnClick(func() { v.actions.SearchRemote(v.state.Query.Peek()) })
				})
			}
			ui.Text(func() string { return v.listStats() }).Style(v.muted(), wide, s.MaxLines(2)).Tooltip(func() string {
				if sv := v.state.Search.Get(); sv != nil && sv.Remote {
					return "Gmail 在线搜索，最多显示 100 封"
				}
				if sv := v.state.Search.Get(); sv != nil && sv.Problem != "" {
					return "本地搜索失败：" + sv.Problem
				}
				return "搜索只读取本地缓存，不下载远程正文，也不会改变已读状态"
			})
		})
		pull := v.newPullRefresh()
		ui.Column().Style(wide, grow).OnScroll(pull.scroll).Children(func() {
			pull.header()
			ui.Show(func() bool { return len(rows.Get()) == 0 && !local() && !pull.loading.Get() }, func() {
				ui.Text(func() string { return v.listEmptyText() }).Style(v.muted(), s.Padding(10))
				ui.Show(func() bool { return v.listEmptyHint() != "" }, func() {
					ui.Text(func() string { return v.listEmptyHint() }).Style(v.muted(), s.PaddingLeft(10), s.PaddingRight(10), s.PaddingBottom(10))
				})
			})
			ui.Dynamic(func() {
				density := v.state.Density.Get()
				scale := TextSizeScale(v.state.TextSize.Get())
				rowHeight := messageRowHeight(v.state.Density.Get(), v.state.TextSize.Get())
				scroll := v.state.ListScroll
				if searching.Get() {
					scroll = v.state.SearchScroll
				}
				var matches searchMatches
				if searching.Get() {
					sv := v.state.Search.Get()
					if sv != nil && !sv.Remote {
						matches = compileSearchMatches(sv.Query, v.state.Filters.Get())
					}
				}
				var multi *mailSelection
				if sel.active.Get() {
					multi = sel
				}
				list := ui.List(rows.Get, func(r Row) messageListKey { return messageListKey{Key: r.Key, Child: r.Child} }, func(r Row, item ui.ListRow) {
					height := rowHeight
					if r.Expanded {
						height = threadHeadingHeight * scale
					}
					item.Element().Style(s.Height(height))
					v.messageRow(r, item, density, expanded, multi, matches)
				}).
					KeepAccent().SelectionColor(mailChosen).SelectionTextColor(mailInk).MenuKeepsSelection().EstimatedRowHeight(rowHeight).
					NearEnd(8).
					EndReached(func(int) {
						if searching.Get() || v.state.Locked.Peek() {
							return
						}
						b := v.state.Box.Peek()
						if !b.More || v.state.MoreLoading.Peek() || v.state.MoreError.Peek() != "" {
							return
						}
						if v.actions.Sync != nil {
							v.actions.Sync(true)
						}
					}).
					RowLabel(func(r Row) string {
						name := r.From + " " + r.Subject
						if len(r.Members) > 0 {
							name += fmt.Sprintf("，线程 %d 封，%d 封未读", len(r.Members), r.Unread)
						}
						if r.HasAttachments {
							name += " 含附件"
						}
						if r.Cached {
							name += " 可离线阅读"
						}
						return name
					})
				if multi == nil {
					list.Select(listChoice)
				}
				list.Label("邮件列表").Style(wide, grow, s.PaddingRight(mailScrollbarGutter)).TrackScroll(scroll)
			})

		})
		ui.Show(func() bool { return !searching.Get() && v.state.MoreLoading.Get() }, func() {
			ui.Text("正在加载更早邮件…").Style(v.muted(), s.MaxLines(1))
		})
		// A collapsed thread can leave the list too short to scroll.
		ui.Show(func() bool {
			return !searching.Get() && v.state.Box.Get().More && v.state.ListScroll.MaxY() <= 0 &&
				!v.state.MoreLoading.Get() && v.state.MoreError.Get() == ""
		}, func() {
			ui.Button("加载更早邮件").OnClick(func() {
				if v.actions.Sync != nil {
					v.actions.Sync(true)
				}
			})
		})
		ui.Show(func() bool {
			return v.state.Search.Get() == nil && v.state.Box.Get().More && v.state.MoreError.Get() != ""
		}, func() {
			ui.Row().Style(wide, s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(func() string { return "加载更早邮件失败 · " + v.state.MoreError.Get() }).
					Style(s.TextColor(s.Palette.Danger), v.font(13), grow, s.MaxLines(2)).
					Tooltip(func() string { return v.state.MoreError.Get() }).Selectable()
				ui.Button("重试加载").Tooltip("重新加载更早邮件").OnClick(func() {
					if v.actions.Sync != nil {
						v.actions.Sync(true)
					}
				})
			})
		})
		ui.Show(func() bool { return !searching.Get() && len(v.state.Box.Get().Items) > 0 }, func() {
			ui.Row().Style(wide, s.Height(36), s.PaddingX(12), s.Align(s.Center), v.font(12), s.TextColor(mailMuted), s.BorderWidth(1, 0, 0, 0), s.BorderColor(mailLine)).Children(func() {
				ui.Text(func() string { return fmt.Sprintf("%d 封邮件", len(v.state.Box.Get().Items)) }).Style(grow).Tooltip("当前文件夹已加载的邮件")
				ui.Text(func() string {
					cached, unread := 0, 0
					for _, r := range v.state.Box.Get().Items {
						if r.Cached {
							cached++
						}
						if !r.Seen {
							unread++
						}
					}
					return fmt.Sprintf("%d 封离线可读 · %d 封未读", cached, unread)
				}).Tooltip("仅统计已加载的邮件")
			})
		})
	})
}

func (v *View) messageRow(r Row, item ui.ListRow, density string, expanded *ui.Set[Key], multi *mailSelection, matches searchMatches) {
	row := item.Element()
	row.Style(s.Radius(10), s.TextColor(mailInk), s.When(func() bool { return !item.Selected() }, s.Hover(s.Background(mailHover)), s.Pressed(s.Background(mailChosen))))
	if r.Expanded || r.Child {
		row.Style(s.When(func() bool { return !item.Selected() }, s.Background(mailGroup)))
		switch {
		case r.Expanded:
			row.Style(s.Radius(10, 10, 0, 0))
		case r.LastChild:
			row.Style(s.Radius(0, 0, 10, 10))
		default:
			row.Style(s.Radius(0))
		}
	}
	var checkbox func()
	if multi != nil {
		checkbox = multi.row(r, row)
	} else {
		row.ContextMenu(func(menu *ui.Menu) {
			b := v.state.Box.Peek()
			summary, ok := v.locate(r.Key)
			if !ok || v.state.Locked.Peek() {
				return
			}
			seen := summary.Seen
			menu.Item(markLabel(seen)).OnClick(func() {
				if cur, ok := v.locate(r.Key); ok && cur.Seen == seen && v.actions.SetSeen != nil {
					v.actions.SetSeen(r.Key, !seen)
				}
			})
			menu.Separator()
			v.labelMenu(menu, b, summary)
			menu.Submenu("移动到", func(sub *ui.Menu) { v.moveMenu(sub, b, r.Key) }).Disabled(!canMove(b))
			menu.Item("归档").OnClick(func() {
				if v.actions.Move != nil {
					v.actions.Move(r.Key, "", "archive")
				}
			})
			menu.Item("移至废纸篓").OnClick(func() {
				if v.actions.Move != nil {
					v.actions.Move(r.Key, "", "trash")
				}
			})
		})
	}
	unread := !r.Seen || r.Unread > 0
	compact := density == DensityCompact
	diameter := float32(36)
	switch density {
	case DensityStandard:
		diameter = 32
	case DensityCompact:
		diameter = 26
	}
	inset := float32(13)
	if !compact {
		inset += diameter + 11
	}
	ui.Divider().AccessHidden(true).Style(
		s.Position(s.Absolute), s.Top(0), s.Left(inset), s.Right(10), s.Height(1), s.Background(mailLine),
		s.When(func() bool { return item.Index() == 0 || r.Expanded }, s.Opacity(0)),
	)
	secondary := s.TextColor(mailMuted)
	ui.Row().Style(full, s.PaddingX(0), s.PaddingRight(9), s.Align(s.Center)).Children(func() {
		ui.Box().AccessHidden(true).Style(s.Width(3), s.Height(diameter), s.Radius(2), s.MarginRight(10), s.When(unread, s.Background(mailAccent)))
		if checkbox != nil {
			checkbox()
		}
		name := sender(r.From)
		if len(r.Members) > 0 {
			size := diameter
			if compact {
				size = 18
			}
			ui.Box().Style(s.Width(size), s.Align(s.Center), s.Justify(s.Center), s.MarginRight(11)).Children(func() {
				ui.Icon(threadIcon).Style(s.FontSize(min(size, 21)), s.TextColor(mailAccent))
			})
			name = r.Participants
		} else if !compact {
			avatar(name, r.From, diameter, false)
			ui.Box().Style(s.Width(11))
		}
		gap := float32(2)
		if density == DensityComfortable {
			gap = 4
		}
		ui.Column().Style(grow, s.Gap(gap)).Children(func() {
			if !r.Expanded {
				ui.Row().Style(wide, s.Gap(5), s.Align(s.Center)).Children(func() {
					matchedText(name, matches.sender).Style(grow, s.MaxLines(1), v.font(14), s.FontWeight(s.Semibold)).TooltipTruncated()
					if r.HasAttachments {
						ui.Icon(clipIcon).Style(secondary, v.font(13)).Label("含附件").Tooltip("含附件")
					}
					if r.Cached {
						ui.Icon(offlineIcon).Style(secondary, v.font(13)).Label("可离线阅读").Tooltip("可离线阅读")
					}
					ui.Text(ListDate(r.Date, time.Now())).Style(secondary, v.font(12), s.NoShrink(true))
				})
			}
			ui.Row().Style(wide, s.Gap(4), s.Align(s.Center)).Children(func() {
				subject := matchedText(title(r.Subject), matches.subject).Style(grow, v.font(14), s.MaxLines(1)).TooltipTruncated()
				if unread || r.Expanded {
					subject.Style(s.FontWeight(s.Bold))
				}
				if len(r.Members) > 0 {
					label, icon := "展开线程", collapsedIcon
					if r.Expanded {
						label, icon = "收起线程", expandedIcon
					}
					ui.ButtonBase().Label(label).Description(fmt.Sprintf("%s，%d 封邮件", title(r.Subject), len(r.Members))).Tooltip(label).
						Style(flat, s.PaddingX(4), s.Height(22), s.Gap(3), s.TextColor(mailAccent), s.Background(mailAccent.Alpha(.08)),
							s.Hover(s.Background(mailAccent.Alpha(.16))), s.Pressed(s.Background(mailAccent.Alpha(.25)))).
						OnClick(func() {
							for _, key := range r.Members {
								expanded.Set(key, !r.Expanded)
							}
						}).Children(func() {
						ui.Text(fmt.Sprint(len(r.Members))).Style(v.font(12), s.FontWeight(s.Medium))
						ui.Icon(icon).Style(v.font(12))
					})
				}
			})
			if !compact && !r.Expanded && r.Preview != "" {
				matchedText(r.Preview, matches.text).Style(secondary, v.font(13), line).TooltipTruncated()
			}
		})
	})
}

var avatarColors = []s.Color{s.Hex("#d7e6ff"), s.Hex("#f8e0c6"), s.Hex("#d5e7e2"), s.Hex("#f7e1de"), s.Hex("#e6defb")}

func avatar(name, id string, diameter float32, square bool) {
	var seed uint32
	for _, r := range id {
		seed = seed*31 + uint32(r)
	}
	radius := diameter / 2
	if square {
		radius = 7
	}
	ui.Box().AccessHidden(true).Style(s.Width(diameter), s.Height(diameter), s.NoShrink(true), s.Radius(radius),
		s.Background(avatarColors[seed%uint32(len(avatarColors))]), s.TextColor(s.Hex("#303945")), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Text(avatarInitial(name)).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.MaxLines(1))
	})
}

func (v *View) locate(k Key) (mail.Summary, bool) {
	return ResolveSelection(v.state.Box.Peek(), v.state.Search.Peek(), v.state.Picked.Peek(), v.state.Message.Peek(), k)
}
