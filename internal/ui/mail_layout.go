package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// These colors belong to the mailbox, not the system dialogs or setup pages.
var (
	mailPaper  = s.LightDark(s.Hex("#ffffff"), s.Hex("#222428"))
	mailSide   = s.LightDark(s.Hex("#f8f8f7"), s.Hex("#1a1b1e"))
	mailInk    = s.LightDark(s.Hex("#202329"), s.Hex("#eeeef0"))
	mailMuted  = s.LightDark(s.Hex("#606671"), s.Hex("#afb5c0"))
	mailLine   = s.LightDark(s.Hex("#ebebe9"), s.Hex("#333539"))
	mailAccent = s.LightDark(s.Hex("#2962db"), s.Hex("#90b6ff"))
	mailHover  = s.LightDark(s.Hex("#e5e9ef"), s.Hex("#363c46"))
	mailChosen = s.LightDark(s.Hex("#cbdfff"), s.Hex("#294d82"))
	mailGroup  = s.LightDark(s.Hex("#eef3fb"), s.Hex("#2c333e"))
	mailPane   = s.Of(full, s.Background(mailPaper), s.TextColor(mailInk), s.Radius(12), s.Overflow(s.Clip))
)

const (
	MinSide   = 190
	MaxSide   = 370
	MinList   = 300
	MaxList   = 690
	slimSide  = 62
	minReader = 450
	paneGap   = 8
)

// Keep the split widgets mounted across width, density and navigation changes.
// Only user edits to a divider change the preference saved with the layout.
func (v *View) mailPanes(list, reader func()) {
	st := v.state
	size := ui.Current().Size()
	narrow := ui.NewMemo(func() bool { return size.Get().Width <= 1170 })
	sideWidth := ui.NewMemo(func() float32 {
		w := st.SideWidth.Get()
		if w == DefaultSide && narrow.Get() {
			return 196
		}
		return w
	})
	slim := ui.AnimateTo(func() float32 {
		if st.SideCollapsed.Get() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 240 * time.Millisecond})
	side := ui.NewSignal(sideWidth.Peek())
	listWidth := ui.NewSignal(st.ListWidth.Peek())
	ui.Watch(func() float32 {
		w := st.ListWidth.Get()
		if w == DefaultList && narrow.Get() {
			return 324
		}
		return w
	}, func(w, _ float32) { listWidth.Set(w) })
	ui.Column().Style(wide, grow, s.PaddingRight(12), s.PaddingBottom(12), s.Background(mailSide)).Children(func() {
		outer := ui.Split(side, v.sidebar, func() {
			inner := ui.Split(listWidth, list, reader).Gap(paneGap).Limits(ui.SplitLimits{
				FirstMin: MinList, FirstMax: MaxList, SecondMin: minReader,
			}).Reset(DefaultList).Label("邮件列表宽度")
			inner.Style(full).OnChange(func() { st.ListWidth.Set(listWidth.Peek()) })
		}).Gap(0).Reset(DefaultSide).Label("邮箱导航宽度")
		outer.Style(full).OnChange(func() {
			if !st.SideCollapsed.Peek() && slim.Peek() == 0 {
				st.SideWidth.Set(side.Peek())
			}
		})
		type position struct{ width, fraction float32 }
		ui.Watch(func() position {
			return position{sideWidth.Get(), slim.Get()}
		}, func(pos, _ position) {
			width, fraction := pos.width, pos.fraction
			limits := ui.SplitLimits{FirstMin: MinSide, FirstMax: MaxSide, SecondMin: MinList + paneGap + minReader}
			if fraction > 0 {
				width += (slimSide - width) * fraction
				limits.FirstMin, limits.FirstMax = width, width
			}
			outer.Limits(limits)
			side.Set(width)
		})
	})
}
