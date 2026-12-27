package ui

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// HideWindowBorder removes the optional Windows 11 frame outline from a
// frameless window when the OS supports the DWM attribute.
func HideWindowBorder(handle uintptr) {
	// Windows 11 can draw a one-pixel DWM outline even on frameless
	// windows. Older systems don't support this optional attribute.
	none := uint32(0xfffffffe) // DWMWA_COLOR_NONE
	_ = windows.DwmSetWindowAttribute(windows.HWND(handle), windows.DWMWA_BORDER_COLOR, unsafe.Pointer(&none), uint32(unsafe.Sizeof(none)))
}
