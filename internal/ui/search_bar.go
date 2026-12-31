package ui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SearchFilters is the applied snapshot. Edits in the panel stay local until
// the user applies them. Dates are resolved at query time, in local time.
type SearchFilters struct {
	From, To, Subject          string
	Unread, Attachments, Today bool
}

type searchChip struct {
	label  string
	remove func(*SearchFilters)
}

func (f SearchFilters) chips() []searchChip {
	var chips []searchChip
	if f.Unread {
		chips = append(chips, searchChip{"未读", func(p *SearchFilters) { p.Unread = false }})
	}
	if f.Attachments {
		chips = append(chips, searchChip{"有附件", func(p *SearchFilters) { p.Attachments = false }})
	}
	if f.Today {
		chips = append(chips, searchChip{"今天", func(p *SearchFilters) { p.Today = false }})
	}
	if f.From != "" {
		chips = append(chips, searchChip{"发件人 " + f.From, func(p *SearchFilters) { p.From = "" }})
	}
	if f.To != "" {
		chips = append(chips, searchChip{"收件人 " + f.To, func(p *SearchFilters) { p.To = "" }})
	}
	if f.Subject != "" {
		chips = append(chips, searchChip{"主题 " + f.Subject, func(p *SearchFilters) { p.Subject = "" }})
	}
	return chips
}

var filterIcon = glyph("M3 7 H6 M11 7 H21 M6 7 A2.5 2.5 0 1 1 11 7 A2.5 2.5 0 1 1 6 7 M3 17 H13 M18 17 H21 M13 17 A2.5 2.5 0 1 1 18 17 A2.5 2.5 0 1 1 13 17")

func (v *View) searchBar() {
	st := v.state
	size := ui.Current().Size()
	open, focused := ui.NewSignal(false), ui.NewSignal(false)
	history := ui.NewSignalFunc([]string(nil), slices.Equal[[]string])
	ui.Watch(func() Key { b := st.Box.Get(); return Key{Box: b.Account.ID, Folder: b.Folder} }, func(_, _ Key) { history.Set(nil); open.Set(false) })
	remember := func() {
		q := strings.TrimSpace(st.Query.Peek())
		if q == "" {
			return
		}
		prev := slices.DeleteFunc(slices.Clone(history.Peek()), func(text string) bool { return text == q })
		history.Set(append([]string{q}, prev[:min(4, len(prev))]...))
	}
	run := func() {
		if v.actions.SearchChanged != nil {
			v.actions.SearchChanged(st.Query.Peek())
		}
	}
	apply := func(f SearchFilters) {
		open.Set(false)
		st.Filters.Set(f)
		run()
	}
	width := ui.AnimateTo(func() float32 {
		if focused.Get() || open.Get() || st.Filters.Get() != (SearchFilters{}) {
			return 540
		}
		return 296
	}, ui.Animation{Duration: 180 * time.Millisecond})
	bar := ui.Row().Disabled(st.Locked).Style(s.Width(func() float32 { return min(max(160, size.Get().Width-360), width.Get()) }), s.Height(36), s.Radius(9), s.Align(s.Center), s.PaddingX(3),
		s.Background(s.LightDark(s.Hex("#ffffff"), s.Hex("#272b32"))), s.BorderWidth(1), s.BorderColor(mailLine), s.When(focused.Get, s.BorderColor(mailAccent)))
	var field *ui.TextInputElement
	bar.Children(func() {
		ui.DynamicOn(st.Filters.Get, func(f SearchFilters) {
			chips := f.chips()
			for _, chip := range chips[:min(2, len(chips))] {
				ui.Button("").Label("移除"+chip.label).Tooltip("移除"+chip.label).
					Style(flat, s.PaddingX(6), s.Height(26), s.Background(mailGroup), s.TextColor(mailAccent), s.MarginRight(3)).
					OnClick(func() { next := f; chip.remove(&next); apply(next) }).Children(func() {
					ui.Text(chip.label).Style(v.font(12), s.MaxWidth(78), s.MaxLines(1))
					ui.Icon(closeIcon).Style(s.FontSize(12))
				})
			}
			if len(chips) > 2 {
				ui.Button(fmt.Sprintf("+%d", len(chips)-2)).Style(flat, v.font(12)).Tooltip("查看所有条件").OnClick(func() { open.Set(true) })
			}
		})
		field = ui.SearchField(st.Query).OnSubmit(remember)
		field.Placeholder("搜索当前文件夹缓存").Label("搜索已缓存邮件").
			Tooltip("匹配当前文件夹已缓存的主题、发件人、收件人、抄送和正文。最多显示最新 200 封。").
			OnChange(run)
		field.Style(grow, v.font(13), s.Height(32), s.Background(s.Transparent), s.BorderWidth(0))
		field.OnFocus(func(on bool) { focused.Set(on) })
		field.OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyEscape && k.Text() == "" && st.Filters.Peek() != (SearchFilters{}) {
				apply(SearchFilters{})
				return true
			}
			return false
		})
		ui.Show(func() bool { return !focused.Get() && st.Query.Get() == "" && st.Filters.Get() == (SearchFilters{}) }, func() {
			ui.Text(ui.ShortcutText(ui.Cmd, ui.KeyK)).Style(s.FontSize(11), s.TextColor(mailMuted), s.Padding(2, 5), s.BorderWidth(1), s.BorderColor(mailLine), s.Radius(4))
		})
		iconAction(filterIcon, "筛选邮件").Style(s.Height(28), s.TextColor(mailMuted)).OnClick(func() { open.Set(!open.Peek()) })
	})
	ui.Shortcut(ui.Cmd, ui.KeyK, func() { field.Focus() })
	ui.Popover(bar, open, func(panel ui.Element) {
		panel.Style(s.Width(380), s.Padding(16), s.Gap(12), s.Background(mailPaper), s.TextColor(mailInk), s.Radius(12))
		f := st.Filters.Peek()
		from, to, subject := ui.NewSignal(f.From), ui.NewSignal(f.To), ui.NewSignal(f.Subject)
		unread, attachments, today := ui.NewSignal(f.Unread), ui.NewSignal(f.Attachments), ui.NewSignal(f.Today)
		submit := func() {
			remember()
			apply(SearchFilters{From: strings.TrimSpace(from.Peek()), To: strings.TrimSpace(to.Peek()), Subject: strings.TrimSpace(subject.Peek()), Unread: unread.Peek(), Attachments: attachments.Peek(), Today: today.Peek()})
		}
		ui.Text("搜索当前文件夹已缓存的邮件").Style(v.muted())
		ui.Row().Style(wide, s.Gap(14)).Children(func() {
			ui.Checkbox(unread, "未读")
			ui.Checkbox(attachments, "有附件")
			ui.Checkbox(today, "今天")
		})
		for _, item := range []struct {
			name  string
			value *ui.Signal[string]
		}{{"发件人", from}, {"收件人", to}, {"主题", subject}} {
			ui.Row().Style(wide, s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(item.name).Style(v.muted(), s.Width(56))
				ui.TextInput(item.value).OnSubmit(submit).Label("筛选"+item.name).Style(grow, v.font(13))
			})
		}
		ui.Row().Style(wide, s.Gap(6)).Children(func() {
			ui.Button("清空条件").Style(flat).OnClick(func() { apply(SearchFilters{}) })
			ui.Box().Style(grow)
			ui.Button("取消").Style(flat).OnClick(func() { open.Set(false) })
			ui.PrimaryButton("应用筛选").OnClick(submit)
		})
		ui.Show(func() bool { return len(history.Get()) > 0 }, func() {
			ui.Text("最近搜索 · 仅本次浏览").Style(v.muted())
			ui.DynamicOnFunc(history.Get, func(entries []string) {
				for _, q := range entries {
					ui.Button(q).Style(flat, wide, s.Justify(s.Start), s.MaxLines(1)).OnClick(func() { st.Query.Set(q); remember(); apply(f) })
				}
			}, slices.Equal[[]string])
		})
	})
}

// Compile once per results page. Escape literal input and keep the highlight
// work bounded even if a pasted query contains many thousands of characters.
type searchMatches struct{ text, subject, sender *regexp.Regexp }

func compileSearchMatches(q string, f SearchFilters) searchMatches {
	compile := func(values ...string) *regexp.Regexp {
		var patterns []string
		for _, v := range values {
			if v != "" && len(v) <= 512 {
				patterns = append(patterns, regexp.QuoteMeta(v))
			}
		}
		if len(patterns) == 0 {
			return nil
		}
		expr, _ := regexp.Compile("(?i)" + strings.Join(patterns, "|"))
		return expr
	}
	text := compile(q)
	m := searchMatches{text, text, text}
	if f.Subject != "" {
		m.subject = compile(q, f.Subject)
	}
	if f.From != "" {
		m.sender = compile(q, f.From)
	}
	return m
}

func matchedText(value string, match *regexp.Regexp) ui.Element {
	if match == nil {
		return ui.Text(value)
	}
	offset := 0
	var spans []ui.Span
	for _, p := range match.FindAllStringIndex(value, 16) {
		if p[0] > offset {
			spans = append(spans, ui.Span{Text: value[offset:p[0]]})
		}
		spans = append(spans, ui.Span{Text: value[p[0]:p[1]], Style: s.Of(s.Background(s.LightDark(s.Hex("#ffe5a9"), s.Hex("#655122"))), s.TextColor(s.LightDark(s.Hex("#352405"), s.Hex("#fff0bd"))), s.Radius(3))})
		offset = p[1]
	}
	if len(spans) == 0 {
		return ui.Text(value)
	}
	if offset < len(value) {
		spans = append(spans, ui.Span{Text: value[offset:]})
	}
	return ui.Spans(spans)
}
