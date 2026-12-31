package ui

import (
	"sort"

	"github.com/egoist/mygo/ui"
)

// Positions are relative to a stable mail identity, not to a changing
// number of messages above it. Child distinguishes a thread head from
// the same mail appearing again in an expanded list.
type Position struct {
	Key    Key
	Offset float32
	Child  bool
}

type ReadingSession struct {
	Selected   Key
	List, Body Position
	Expanded   []Key
	Cards      []CardState
}

type CardState struct {
	Key  Key
	Open bool
}

const (
	ResumeReading = "继续上次阅读"
	OpenInbox     = "打开收件箱"
	ResumeFolder  = "恢复上次文件夹，不打开邮件"
)

func ValidStartup(s string) bool { return s == ResumeReading || s == OpenInbox || s == ResumeFolder }

const threadHeadingHeight = 40

func messageRowHeight(density, size string) float32 {
	h := float32(60)
	if density == DensityComfortable {
		h = 88
	} else if density == DensityStandard {
		h = 74
	}
	return h * TextSizeScale(size)
}

func listIndex(rows []Row, p Position) int {
	for i, r := range rows {
		if r.Key == p.Key && r.Child == p.Child {
			return i
		}
	}
	for i, r := range rows {
		for _, k := range r.Members {
			if k == p.Key {
				return i
			}
		}
	}
	return -1
}

func (v *View) trackList(rows *ui.Memo[[]Row]) {
	s := v.state
	var restore Position
	if s.Resume != nil {
		restore = s.Resume.List
	}
	// Expanded group titles are shorter than message rows. Compute the
	// offsets once per list change, then look up the visible row on scroll.
	offsets := ui.NewMemoFunc(func() []float32 {
		items := rows.Get()
		h := messageRowHeight(s.Density.Get(), s.TextSize.Get())
		heading := threadHeadingHeight * TextSizeScale(s.TextSize.Get())
		starts := make([]float32, len(items)+1)
		for i, r := range items {
			height := h
			if r.Expanded {
				height = heading
			}
			starts[i+1] = starts[i] + height
		}
		return starts
	}, nil)
	ui.Watch(func() Position {
		if s.Search.Get() != nil {
			return Position{}
		}
		items := rows.Get()
		y := s.ListScroll.Y()
		starts := offsets.Get()
		if len(items) == 0 {
			return Position{}
		}
		i := min(sort.Search(len(items), func(i int) bool { return starts[i+1] > y }), len(items)-1)
		return Position{Key: items[i].Key, Child: items[i].Child, Offset: max(0, y-starts[i])}
	}, func(pos, prev Position) {
		if pos.Key.UID == 0 {
			return
		}
		if restore.Key.UID != 0 {
			p := restore
			restore = Position{}
			if i := listIndex(rows.Peek(), p); i >= 0 {
				starts := offsets.Peek()
				h := starts[i+1] - starts[i]
				s.ListScroll.ScrollTo(0, starts[i]+min(h-1, max(0, p.Offset)))
				s.ListPosition.Set(p)
				return
			}
		}
		s.ListPosition.Set(pos)
	})
}
