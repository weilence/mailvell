package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil/uitest"
)

func TestEncryptionConfirmation(t *testing.T) {
	for _, plain := range []bool{false, true} {
		label := "关闭加密"
		if plain {
			label = "开启加密"
		}
		t.Run(label, func(t *testing.T) {
			changes := 0
			state := NewState(&mc.Config{}, &Mailbox{})
			state.StorageOpen.Set(true)
			state.PrefsOpen.Set(false)
			v := NewView(state, Actions{PlainStorage: plain, SwitchEncryption: func() { changes++ }})
			tt := ui.NewTester(v.SettingsContent(), 880, 620)
			defer tt.Close()
			click := func(text string) {
				t.Helper()
				if err := tt.Click(text); err != nil {
					t.Fatal(err, tt.Texts())
				}
			}
			click(label)
			click("取消")
			if changes != 0 {
				t.Fatal("cancel requested restart")
			}
			click(label)
			click("确认并重启")
			if changes != 1 {
				t.Fatal("restart not requested exactly once")
			}
			uitest.CheckClean(t, tt)
		})
	}
}
