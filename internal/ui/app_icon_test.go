package ui

import "testing"

func TestEmbeddedAppIcon(t *testing.T) {
	if appIconBitmap == nil {
		t.Fatal("application icon was not decoded")
	}
	if w, h := appIconBitmap.Size(); w <= 0 || h <= 0 {
		t.Fatalf("application icon has no dimensions: %vx%v", w, h)
	}
}
