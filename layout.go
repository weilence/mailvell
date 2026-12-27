package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

const (
	defaultSide = 216
	defaultList = 348
)

type paneWidths struct{ Sidebar, List float32 }

func (a *app) layoutPath() string {
	return filepath.Join(filepath.Dir(a.store.Path), "layout.json")
}

// Read before starting the event loop and save after it exits. Dragging
// changes only the two signals and never writes the account configuration.
func (a *app) loadLayout() {
	data, err := os.ReadFile(a.layoutPath())
	var widths paneWidths
	if err != nil || json.Unmarshal(data, &widths) != nil {
		return
	}
	if widths.Sidebar >= 174 && widths.Sidebar <= 360 {
		a.sideWidth.Set(widths.Sidebar)
	}
	if widths.List >= 280 && widths.List <= 580 {
		a.listWidth.Set(widths.List)
	}
}

func (a *app) saveLayout() error {
	path := a.layoutPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(paneWidths{a.sideWidth.Peek(), a.listWidth.Peek()})
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}
