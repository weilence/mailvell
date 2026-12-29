package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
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

	threadTint       = s.Background(s.Palette.Accent.Alpha(.11))
	threadDisclosure = s.TextColor(s.LightDark(s.Hex("#176ccd"), s.Hex("#79b8ff")))
)

func glyph(path string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" width="24" height="24"><path fill="none" stroke="black" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" d="` + path + `"/></svg>`))
}

var (
	expandedIcon  = glyph("M6 9 L12 15 18 9")
	collapsedIcon = glyph("M9 6 L15 12 9 18")
	folderIcon    = glyph("M3 6 Q3 4 5 4 H10 L12 7 H19 Q21 7 21 9 V18 Q21 20 19 20 H5 Q3 20 3 18 Z")
	offlineIcon   = glyph("M5 17 V20 H19 V17 M12 3 V15 M7 10 L12 15 17 10")
	clipIcon      = glyph("M21 11.5 L12 20.5 A5.5 5.5 0 0 1 4.4 12.7 L12.8 4.3 A3.7 3.7 0 0 1 18 9.5 L9.7 17.8 A1.9 1.9 0 0 1 7 15.1 L14.6 7.5")
	folderIcons   = map[string]*ui.SVG{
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

// Keep server paths intact for IMAP commands, cached keys and pending moves.
// Apply the same presentation to fresh LIST responses and offline snapshots.
func gmailIMAP(ac mc.Account) bool {
	return ac.Protocol() == mc.IMAP && (strings.EqualFold(ac.Incoming.Host, "imap.gmail.com") || strings.EqualFold(ac.Incoming.Host, "imap.googlemail.com"))
}

func gmailContainer(name string) bool {
	return strings.EqualFold(name, "[Gmail]") || strings.EqualFold(name, "[Google Mail]")
}

func displayFolder(ac mc.Account, f mc.Folder) mc.Folder {
	if !gmailIMAP(ac) || f.Display != "" {
		return f
	}
	root, leaf, ok := strings.Cut(f.Name, "/")
	if !ok || !gmailContainer(root) || leaf == "" {
		return f
	}
	switch strings.ToLower(leaf) {
	case "starred", "已加星标":
		f.Display = "已加星标"
	case "important", "重要", "重要邮件":
		f.Display = "重要邮件"
	case "all mail", "所有邮件":
		f.Display = "所有邮件"
	case "spam", "垃圾邮件":
		f.Display = "垃圾邮件"
	case "trash", "bin", "已删除邮件":
		f.Display = "已删除"
	case "drafts", "草稿":
		f.Display = "草稿箱"
	case "sent mail", "已发邮件", "已发送邮件":
		f.Display = "已发送"
	default:
		child := f
		child.Name = leaf
		f.Display = FolderName(child)
	}
	return f
}

func visibleFolders(ac mc.Account, folders []mc.Folder) []mc.Folder {
	if !gmailIMAP(ac) {
		return folders
	}
	out := make([]mc.Folder, 0, len(folders))
	for _, f := range folders {
		if !gmailContainer(f.Name) {
			out = append(out, displayFolder(ac, f))
		}
	}
	return out
}

func FolderName(f mc.Folder) string {
	if f.Display != "" {
		return f.Display
	}
	switch {
	case strings.EqualFold(f.Name, "INBOX"):
		return "收件箱"
	case f.Sent:
		return "已发送"
	case f.Drafts:
		return "草稿箱"
	case f.Archive:
		return "归档"
	case f.Trash:
		return "已删除"
	}
	switch strings.ToLower(f.Name) {
	case "sent", "sent messages", "sent items", "已发送邮件":
		return "已发送"
	case "drafts":
		return "草稿箱"
	case "archive", "archives":
		return "归档"
	case "trash", "deleted items", "废纸篓":
		return "已删除"
	}
	return f.Name
}

// Keep distinct server paths distinguishable when translated names collide.
func FolderLabels(fs []mc.Folder) map[string]string {
	labels, counts := map[string]string{}, map[string]int{}
	for _, f := range fs {
		name := FolderName(f)
		labels[f.Name] = name
		counts[name]++
	}
	for path, name := range labels {
		if counts[name] > 1 {
			labels[path] = path
		}
	}
	return labels
}

var iconButton = s.Of(flat, s.Width(34), s.Height(32))

func iconAction(icon *ui.SVG, label string) ui.Element {
	button := ui.Button("").Label(label).Tooltip(label).Style(iconButton)
	button.Children(func() { ui.Icon(icon).Style(s.FontSize(18)) })
	return button
}

func (v *View) sidebar() {
	ui.Column().Style(full, s.Background(s.Palette.Surface), s.Padding(12), s.Gap(10)).Children(func() {
		ui.PrimaryButton("写邮件").Style(wide, s.Height(36)).Tooltip(ui.ShortcutText(ui.Cmd, ui.KeyN)).Disabled(v.state.Locked).OnClick(func() {
			if v.actions.NewMessage != nil {
				v.actions.NewMessage()
			}
		})
		ui.Row().Style(wide, s.Align(s.Center), s.Gap(4)).Children(func() {
			ui.Text("邮箱").Style(grow, v.muted(), v.font(13), s.FontWeight(s.Bold), s.PaddingLeft(8))
			ui.Button("").Label("账号管理").Tooltip("账号管理").Disabled(v.state.Locked).Style(flat, s.PaddingX(4), s.Width(30), s.Height(30)).OnClick(func() {
				if v.actions.OpenAccounts != nil {
					v.actions.OpenAccounts("")
				}
			}).Children(func() { ui.Icon(accountIcon).Style(s.FontSize(20)) })
		})
		ui.ScrollView().Style(wide, grow).Children(func() {
			ui.Column().Style(wide, s.Gap(2)).Children(func() {
				ui.Dynamic(func() {
					b := v.state.Box.Get()
					for i, ac := range v.state.Config.Get().Accounts {
						current := ac.ID == b.Account.ID
						open := v.state.Expanded[ac.ID]
						if open == nil {
							open = ui.NewSignal(current)
							v.state.Expanded[ac.ID] = open
						}
						accountLabel := accountName(ac)
						account := ui.ButtonBase().Label(accountLabel).Tooltip(ac.Email).
							Description(func() string {
								if open.Get() {
									return "收起文件夹"
								}
								return "展开文件夹"
							}).
							Style(sidebarNav, s.PaddingLeft(4)).
							OnClick(func() { open.Set(!open.Peek()) })
						if i > 0 {
							account.Style(s.MarginTop(6))
						}
						account.Children(func() {
							name := ui.Text(accountLabel).Style(grow, s.MaxLines(1), s.FontWeight(s.Bold))
							if current {
								name.Style(s.TextColor(s.Palette.Accent))
							}
							ui.Icon(func() *ui.SVG {
								if open.Get() {
									return expandedIcon
								}
								return collapsedIcon
							}).Style(v.muted(), s.NoShrink(true))
						})
						ui.Show(open.Get, func() {
							var fs []mc.Folder
							if v.actions.Folders != nil {
								fs = v.actions.Folders(ac.ID)
							}
							if current {
								fs = b.Folders
							}
							if len(fs) == 0 {
								fs = []mc.Folder{{Name: "INBOX", Selectable: true}}
							}
							fs = visibleFolders(ac, fs)
							labels := FolderLabels(fs)
							for _, f := range fs {
								name := labels[f.Name]
								icon := folderIcons[name]
								if icon == nil {
									icon = folderIcon
								}
								tip := f.Name
								if f.Display != "" {
									tip = f.Display
								}
								el := ui.ButtonBase().Label(name).Tooltip(tip).Style(sidebarNav, s.PaddingLeft(18)).Disabled(v.state.Locked).OnClick(func() {
									if v.actions.OpenFolder != nil {
										v.actions.OpenFolder(ac, f.Name)
									}
								})
								if current && f.Name == b.Folder {
									el.Style(selectedNav)
								}
								el.Children(func() {
									ui.Icon(icon).Style(s.FontSize(16))
									ui.Text(name).Style(grow, s.MaxLines(1))
									if f.CountKnown && f.Unseen > 0 {
										ui.Text(fmt.Sprint(f.Unseen)).Style(s.FontSize(12), s.FontWeight(s.Bold)).Tooltip("上次同步时的未读数量")
									}
								})
							}
						})
					}
				})
			})
		})
		v.syncNotices()
		ui.Button("").Label("设置").Tooltip("设置 ("+ui.ShortcutText(ui.Cmd, ui.KeyComma)+")").Disabled(v.state.Locked).Style(flat, wide, s.Height(36), s.PaddingLeft(18), s.Gap(10), s.Justify(s.Start)).OnClick(v.openSettings).Children(func() {
			ui.Icon(settingsIcon).Style(s.FontSize(17))
			ui.Text("设置")
		})
	})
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
	ui.Column().Disabled(v.state.Locked).Style(full, s.Padding(12), s.Gap(10)).Children(func() {
		ui.Text(func() string {
			b := v.state.Box.Get()
			if name := FolderLabels(visibleFolders(b.Account, b.Folders))[b.Folder]; name != "" {
				return name
			}
			return FolderName(displayFolder(b.Account, mc.Folder{Name: b.Folder}))
		}).Style(v.heading(), line).TooltipTruncated()
		ui.SearchField(v.state.Query).Placeholder("搜索已缓存邮件的主题、地址和正文").Label("搜索已缓存邮件").
			Tooltip("匹配当前文件夹全部已缓存邮件的主题、发件人、收件人、抄送和已缓存正文。不访问网络，最多显示最新 200 封。").
			Style(wide).OnChange(func() {
			if v.actions.SearchChanged != nil {
				v.actions.SearchChanged(v.state.Query.Peek())
			}
		})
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
				ui.Show(func() bool { return v.state.Box.Get().Account.Protocol() == mc.Gmail }, func() {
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
		// An ancestor can observe overscroll without replacing the virtual list's
		// own scroll handler, including when there are no rows to scroll.
		ui.Column().Style(wide, grow).OnScroll(v.refreshOnScroll()).Children(func() {
			ui.Show(func() bool { return len(rows.Get()) == 0 }, func() {
				ui.Text(func() string { return v.listEmptyText() }).Style(v.muted(), s.Padding(10))
				ui.Show(func() bool { return v.listEmptyHint() != "" }, func() {
					ui.Text(func() string { return v.listEmptyHint() }).Style(v.muted(), s.PaddingLeft(10), s.PaddingRight(10), s.PaddingBottom(10))
				})
			})
			ui.Dynamic(func() {
				comfortable := v.state.Density.Get() == DensityComfortable
				rowHeight := messageRowHeight(v.state.Density.Get(), v.state.TextSize.Get())
				scroll := v.state.ListScroll
				if searching.Get() {
					scroll = v.state.SearchScroll
				}
				ui.List(rows.Get, func(r Row) messageListKey { return messageListKey{Key: r.Key, Child: r.Child} }, func(r Row, item ui.ListRow) {
					item.Element().Style(s.Height(rowHeight))
					v.messageRow(r, item, comfortable, expanded)
				}).
					Select(listChoice).KeepAccent().MenuKeepsSelection().EstimatedRowHeight(rowHeight).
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
					}).Label("邮件列表").Style(wide, grow, s.PaddingRight(mailScrollbarGutter)).TrackScroll(scroll)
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
	})
}

func (v *View) refreshOnScroll() func(ui.ScrollEvent) bool {
	clock := ui.Current()
	var refreshed bool
	var lastWheel time.Time
	return func(ev ui.ScrollEvent) bool {
		if ev.Phase == ui.ScrollBegan {
			refreshed = false
		}
		if ev.DY >= min(ev.DX, -ev.DX) || ev.Momentum || ev.Mods != 0 ||
			v.state.Search.Peek() != nil || v.state.Locked.Peek() || v.state.ListScroll.Y() > 0 ||
			v.actions.Sync == nil {
			return false
		}
		if ev.Phase == ui.ScrollNoPhase {
			// A wheel or a touchpad without phases may emit a burst of events.
			now := clock.Now()
			continuing := now.Sub(lastWheel) < 300*time.Millisecond
			lastWheel = now
			if continuing {
				return false
			}
		} else {
			if refreshed {
				return false
			}
			refreshed = true
		}
		v.actions.Sync(false)
		return false
	}
}

func (v *View) messageRow(r Row, item ui.ListRow, comfortable bool, expanded *ui.Set[Key]) {
	unselected := func() bool { return !item.Selected() }
	secondary := s.When(unselected, s.TextColor(s.Palette.TextMuted))
	row := item.Element()
	if r.Expanded || r.Child {
		row.Style(s.When(unselected, threadTint))
		switch {
		case r.Expanded:
			row.Style(s.Radius(6, 6, 0, 0))
		case r.LastChild:
			row.Style(s.Radius(0, 0, 6, 6))
		default:
			row.Style(s.Radius(0))
		}
	}
	inset := float32(20)
	if r.Child {
		inset = 28
	}
	ui.Divider().AccessHidden(true).Style(
		s.Position(s.Absolute), s.Top(0), s.Left(inset), s.Right(10), s.Height(1),
		s.Background(s.Palette.Border), s.When(item.Selected, s.Background(s.Palette.AccentText.Alpha(.24))),
		s.When(func() bool { return item.Index() == 0 }, s.Opacity(0)),
	)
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
	unread := !r.Seen || r.Unread > 0
	ui.Row().Style(wide, s.Padding(10), s.PaddingLeft(inset-14), s.Gap(5)).Children(func() {
		ui.Column().Style(s.Width(9), s.PaddingTop(3)).Children(func() {
			if unread {
				ui.Text("●").Style(s.When(unselected, s.TextColor(s.Palette.Accent)), s.FontSize(10))
			}
		})
		ui.Column().Style(grow, s.Gap(5)).Children(func() {
			ui.Row().Style(wide, s.Gap(6), s.Align(s.Center)).Children(func() {
				name := sender(r.From)
				if r.Participants != "" {
					name = r.Participants
				}
				ui.Text(name).Style(grow, s.MaxLines(1))
				if r.HasAttachments {
					ui.Icon(clipIcon).Style(secondary, v.font(13)).Label("含附件").Tooltip("含附件")
				}
				if r.Cached {
					ui.Icon(offlineIcon).Style(secondary, v.font(13)).Label("可离线阅读").Tooltip("可离线阅读")
				}
				ui.Text(ListDate(r.Date, time.Now())).Style(secondary, v.font(12))
			})
			ui.Row().Style(wide, s.Gap(6), s.Align(s.Center)).Children(func() {
				subject := ui.Text(title(r.Subject)).Style(grow, s.MaxLines(1)).TooltipTruncated()
				if unread {
					subject.Style(s.FontWeight(s.Bold))
				}
				if len(r.Members) > 0 {
					label, icon := "展开线程", collapsedIcon
					if r.Expanded {
						label, icon = "收起线程", expandedIcon
					}
					ui.ButtonBase().Label(label).
						Description(fmt.Sprintf("%s，%d 封邮件", title(r.Subject), len(r.Members))).Tooltip(label).
						Style(flat, s.PaddingX(4), s.Height(22), s.Gap(3),
							s.When(unselected, threadDisclosure),
							s.Hover(s.Background(s.Palette.Text.Alpha(.07))),
							s.When(item.Selected, s.Hover(s.Background(s.Palette.AccentText.Alpha(.14))))).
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
			if comfortable && r.Preview != "" {
				ui.Text(r.Preview).Style(secondary, v.font(13), line).Tooltip(r.Preview)
			}
		})
	})
}

func (v *View) locate(k Key) (mc.Summary, bool) {
	return ResolveSelection(v.state.Box.Peek(), v.state.Search.Peek(), v.state.Picked.Peek(), v.state.Message.Peek(), k)
}
