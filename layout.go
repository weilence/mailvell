package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
)

const (
	defaultSide = 216
	defaultList = 348

	densityComfortable = "舒适"
	densityCompact     = "紧凑"
	appearanceSystem   = "跟随系统"
	appearanceLight    = "浅色"
	appearanceDark     = "深色"
	textSizeStandard   = "标准"
	textSizeLarge      = "较大"
	textSizeLargest    = "大"

	defaultDensity    = densityComfortable
	defaultAppearance = appearanceSystem
	defaultTextSize   = textSizeStandard
)

type layoutState struct {
	Sidebar, List       float32
	Density, Appearance string
	TextSize            string
}

func validDensity(v string) bool {
	return v == densityComfortable || v == densityCompact
}

func validAppearance(v string) bool {
	return v == appearanceSystem || v == appearanceLight || v == appearanceDark
}

func validTextSize(v string) bool {
	return v == textSizeStandard || v == textSizeLarge || v == textSizeLargest
}

func textSizeScale(v string) float32 {
	switch v {
	case textSizeLarge:
		return 1.15
	case textSizeLargest:
		return 1.3
	}
	return 1
}

func themeSource(v string) mygo.ThemeSource {
	switch v {
	case appearanceLight:
		return mygo.ThemeLight
	case appearanceDark:
		return mygo.ThemeDark
	}
	return mygo.ThemeSystem
}

func (a *app) layoutPath() string {
	return filepath.Join(filepath.Dir(a.store.Path), "layout.json")
}

// Read before starting the event loop and save after it exits. Changing a
// preference never writes the account configuration.
func (a *app) loadLayout() {
	data, err := os.ReadFile(a.layoutPath())
	var state layoutState
	if err != nil || json.Unmarshal(data, &state) != nil {
		return
	}
	if state.Sidebar >= 174 && state.Sidebar <= 360 {
		a.sideWidth.Set(state.Sidebar)
	}
	if state.List >= 280 && state.List <= 580 {
		a.listWidth.Set(state.List)
	}
	if validDensity(state.Density) {
		a.density.Set(state.Density)
	}
	if validAppearance(state.Appearance) {
		a.appearance.Set(state.Appearance)
	}
	if validTextSize(state.TextSize) {
		a.textSize.Set(state.TextSize)
	}
}

func (a *app) saveLayout() error {
	path := a.layoutPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(layoutState{a.sideWidth.Peek(), a.listWidth.Peek(), a.density.Peek(), a.appearance.Peek(), a.textSize.Peek()})
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}
