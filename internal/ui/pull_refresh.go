package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	pullThreshold = 60 // gesture distance in DIPs
	refreshHeight = 40
)

type pullRefresh struct {
	view      *View
	clock     *ui.Context
	height    *ui.Animated
	distance  float32
	lastWheel time.Time
	loading   *ui.Memo[bool]
	hint      *ui.Signal[string]
}

func (v *View) newPullRefresh() *pullRefresh {
	spring := ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond}}
	p := &pullRefresh{
		view: v, clock: ui.Current(),
		hint:   ui.NewSignal(""),
		height: ui.NewAnimated(0, spring),
		loading: ui.NewMemo(func() bool {
			if v.state.Search.Get() != nil {
				return false
			}
			// Only manual refresh stays visible once cached rows arrive.
			return v.state.RefreshRequest.Get() != 0 ||
				v.state.StatusKind.Get() == StatusSyncing && !v.state.MoreLoading.Get() &&
					!v.state.LocalFolderLoading.Get() && len(v.state.Box.Get().Items) == 0
		}),
	}
	// Cancel a partial gesture when its original folder goes away.
	type target struct {
		account, folder                 string
		search, loading, locked, manual bool
	}
	var opened time.Time
	ui.Watch(func() target {
		b := v.state.Box.Get()
		return target{
			account: b.Account.ID, folder: b.Folder, search: v.state.Search.Get() != nil,
			loading: p.loading.Get(), locked: v.state.Locked.Get(), manual: v.state.RefreshRequest.Get() != 0,
		}
	}, func(now, prev target) {
		p.distance = 0
		if now.loading {
			if !prev.loading {
				opened = p.clock.Now()
			}
			p.hint.Set("")
			p.height.Set(refreshHeight)
		} else if now.account != prev.account || now.folder != prev.folder || now.search || prev.loading && !prev.manual {
			p.height.Jump(0)
			p.lastWheel = time.Time{}
		} else if prev.loading {
			// Give fast checks time to reveal the header without delaying new mail.
			closeMotion := spring
			closeMotion.Delay = max(0, 220*time.Millisecond-p.clock.Now().Sub(opened))
			p.height.Animate(0, closeMotion)
		} else {
			p.height.Set(0)
		}
	})
	return p
}

func (p *pullRefresh) header() {
	v := p.view
	ui.Column().Style(wide, s.Height(func() float32 { return max(0, p.height.Get()) }), s.NoShrink(true), s.Overflow(s.Clip)).Children(func() {
		ui.Show(func() bool { return p.loading.Get() || p.height.Get() > 0 }, func() {
			ui.Row().Label("刷新提示").Style(s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.Height(refreshHeight), s.Align(s.Center), s.Justify(s.Center), s.Gap(7)).Children(func() {
				ui.Show(func() bool { return p.hint.Get() == "" }, func() {
					ui.Spinner().Label("正在刷新邮件…").Style(v.font(13), s.TextColor(s.Palette.Accent))
				})
				ui.Text(func() string {
					if hint := p.hint.Get(); hint != "" {
						return hint
					}
					return "正在刷新邮件…"
				}).Style(v.muted())
			})
		})
	})
}

func (p *pullRefresh) scroll(ev ui.ScrollEvent) bool {
	v := p.view
	if ev.Momentum || v.actions.Sync == nil || v.state.Search.Peek() != nil || v.state.Locked.Peek() {
		return false
	}
	if ev.Phase == ui.ScrollBegan || ev.Phase == ui.ScrollCanceled || ev.Phase == ui.ScrollEnded {
		distance := p.distance
		p.distance = 0
		if distance > 0 {
			if ev.Phase == ui.ScrollEnded && ev.Mods == 0 && distance >= pullThreshold && !p.loading.Peek() {
				v.actions.Sync(false)
			}
			if !p.loading.Peek() {
				p.height.Set(0)
			}
		}
		if ev.Phase != ui.ScrollBegan {
			return distance > 0
		}
	}
	if ev.Mods != 0 || v.state.ListScroll.Y() > 0 || ev.DY == 0 {
		return false
	}
	if p.distance == 0 && ev.DY >= min(ev.DX, -ev.DX) {
		return false
	}
	if ev.Phase == ui.ScrollNoPhase {
		now := p.clock.Now()
		continuing := now.Sub(p.lastWheel) < 300*time.Millisecond
		p.lastWheel = now
		if !continuing && !p.loading.Peek() {
			v.actions.Sync(false)
		}
		return true
	}
	if p.loading.Peek() {
		return false
	}
	p.distance = max(0, p.distance-ev.DY)
	if p.distance >= pullThreshold {
		p.hint.Set("松开刷新")
	} else {
		p.hint.Set("下拉刷新")
	}
	// Follow the fingers directly, with diminishing travel beyond the threshold.
	p.height.Jump(2 * refreshHeight * p.distance / (pullThreshold + p.distance))
	return true
}
