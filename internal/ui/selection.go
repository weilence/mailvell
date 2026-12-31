package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A thread is a projection of its members, never a second selectable message.
type mailSelection struct {
	active *ui.Signal[bool]
	keys   *ui.Set[Key]
}

func (v *View) selection() *mailSelection {
	sel := &mailSelection{ui.NewSignal(false), ui.NewSet[Key]()}
	st := v.state
	ui.Watch(func() Key {
		if st.Search.Get() != nil {
			return Key{}
		}
		b := st.Box.Get()
		return Key{Box: b.Account.ID, Folder: b.Folder}
	}, func(_, _ Key) { sel.close() })
	ui.Watch(func() *Mailbox {
		if !sel.active.Get() {
			return nil
		}
		return st.Box.Get()
	}, func(b, _ *Mailbox) {
		if b == nil || sel.keys.PeekLen() == 0 {
			return
		}
		visible := make(map[Key]bool, len(b.Items))
		for _, item := range b.Items {
			visible[b.Key(item)] = true
		}
		for _, k := range sel.keys.PeekKeys() {
			if !visible[k] {
				sel.keys.Delete(k)
			}
		}
	})
	return sel
}

func (s *mailSelection) close() { s.active.Set(false); s.keys.Clear() }

func (v *View) selectionBar(sel *mailSelection) {
	ui.Row().Style(wide, s.Height(60), s.Align(s.Center), s.Gap(6), s.PaddingX(6)).Children(func() {
		ui.Button("取消").Style(flat, v.font(13)).OnClick(sel.close)
		ui.Text(func() string { return fmt.Sprintf("已选 %d 封", sel.keys.Len()) }).Style(grow, s.MaxLines(1), v.font(13))
		empty := func() bool { return sel.keys.Len() == 0 }
		for _, seen := range []bool{true, false} {
			icon := markUnreadIcon
			if seen {
				icon = markReadIcon
			}
			iconAction(icon, "批量"+markLabel(!seen)).Disabled(empty).OnClick(func() {
				v.actions.MarkMany(sel.keys.PeekKeys(), seen, sel.close)
			})
		}
	})
}

func (sel *mailSelection) row(r Row, el ui.Element) func() {
	members := r.Members
	name := "选择会话 " + title(r.Subject)
	if len(members) == 0 {
		members = []Key{r.Key}
		name = "选择邮件 " + title(r.Subject)
	}
	checked := ui.NewSignal(ui.CheckOff)
	set := func(on bool) {
		for _, key := range members {
			sel.keys.Set(key, on)
		}
	}
	ui.Watch(func() ui.CheckState {
		n := 0
		for _, k := range members {
			if sel.keys.Has(k) {
				n++
			}
		}
		if n == 0 {
			return ui.CheckOff
		}
		if n == len(members) {
			return ui.CheckOn
		}
		return ui.CheckMixed
	}, func(state, _ ui.CheckState) { checked.Set(state) })
	el.OnClick(func() { set(checked.Peek() != ui.CheckOn) }).
		Style(s.When(func() bool { return checked.Get() != ui.CheckOff }, s.Background(mailChosen), s.Hover(s.Background(mailChosen))))
	return func() {
		ui.CheckboxState(checked, "").Label(name).Style(s.MarginRight(8)).
			OnChange(func() { set(checked.Peek() == ui.CheckOn) })
	}
}
