package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestImageCacheSettings(t *testing.T) {
	ac := account.Account{ID: "one", Email: "one@example.org"}
	state := NewState(&mc.Config{Accounts: []account.Account{ac}}, &Mailbox{Account: ac})
	p := state.CachePanelFor(ac)
	p.Usage.Set(CacheUsage{Checked: true, Images: 1 << 20})
	var cleared string
	v := NewView(state, Actions{ClearRemoteImages: func(id string) { cleared = id }})
	tt := ui.NewTester(v.settings, 920, 720)
	defer tt.Close()
	if err := tt.Click("存储与缓存"); err != nil || !tt.HasText("远程图片 "+FormatCacheSize(1<<20)) {
		t.Fatal(err, tt.Texts())
	}
	if err := tt.Click("清除图片缓存 " + ac.Email); err != nil || cleared != ac.ID {
		t.Fatal(err, cleared)
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
