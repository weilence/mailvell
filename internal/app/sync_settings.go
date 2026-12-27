package app

import (
	"context"

	mc "github.com/weilence/mailvell/internal/mailcore"
	view "github.com/weilence/mailvell/internal/ui"
)

func (a *app) saveSyncSettingsFromPanel(settings mc.SyncSettings) {
	p := a.State.SyncPanelFor()
	a.persistSyncSettings(p, settings, false)
}

func (a *app) restoreDefaultSyncSettings() {
	p := a.State.SyncPanelFor()
	p.Note.Set("正在恢复默认…")
	a.persistSyncSettings(p, mc.SyncSettings{}, true)
}

func (a *app) persistSyncSettings(p *view.SyncPanel, settings mc.SyncSettings, restoring bool) {
	if a.Locked.Peek() {
		return
	}
	a.runProgress(statusPlain, "保存同步设置", true, func(ctx context.Context, post func(func())) (func(), error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cfg := *a.Config.Peek()
		next, err := a.store.PutSyncSettings(cfg, settings)
		if err != nil {
			post(func() { p.Note.Set("保存失败 · " + err.Error()) })
			return nil, err
		}
		return func() {
			saved := mc.SyncSettings{}
			if next.Sync != nil {
				saved = next.Sync.Overrides()
			}
			p.SetValues(saved)
			if restoring {
				p.Note.Set("已恢复默认并立即生效")
			} else {
				p.Note.Set("已保存并立即生效")
			}
			a.updateConfig(next)
		}, nil
	})
}
