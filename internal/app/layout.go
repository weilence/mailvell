package app

import (
	"encoding/json"
	"path/filepath"

	view "github.com/weilence/mailvell/internal/ui"
)

type layoutState struct {
	Sidebar, List       float32
	Density, Appearance string
	TextSize, Startup   string
}

func (a *app) layoutPath() string {
	return filepath.Join(filepath.Dir(a.store.Path), "layout.json")
}

// Read before starting the event loop and save after it exits. Changing a
// preference never writes the account configuration.
func (a *app) loadLayout() {
	data, _ := a.store.Keys.ReadFile(a.layoutPath())
	a.applyLayout(data)
}
func (a *app) applyLayout(data []byte) {
	var state layoutState
	if json.Unmarshal(data, &state) != nil {
		return
	}
	if state.Sidebar >= view.MinSide && state.Sidebar <= view.MaxSide {
		a.SideWidth.Set(state.Sidebar)
	}
	if state.List >= view.MinList && state.List <= view.MaxList {
		a.ListWidth.Set(state.List)
	}
	if view.ValidDensity(state.Density) {
		a.Density.Set(state.Density)
	}
	if view.ValidAppearance(state.Appearance) {
		a.Appearance.Set(state.Appearance)
	}
	if view.ValidStartup(state.Startup) {
		a.Startup.Set(state.Startup)
	}
	if view.ValidTextSize(state.TextSize) {
		a.TextSize.Set(state.TextSize)
	}
}

func (a *app) saveLayout() error {
	path := a.layoutPath()
	data, err := json.Marshal(layoutState{a.SideWidth.Peek(), a.ListWidth.Peek(), a.Density.Peek(), a.Appearance.Peek(), a.TextSize.Peek(), a.Startup.Peek()})
	if err != nil {
		return err
	}
	return a.store.Keys.WriteFile(path, data)
}
