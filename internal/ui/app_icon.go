package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/resources"
)

// appIconBitmap decodes the embedded application icon once for all window
// title bars. A malformed icon is a build asset error, so startup fails with
// its cause instead of silently falling back to a different symbol.
var appIconBitmap = decodeAppIcon()

func decodeAppIcon() *ui.Bitmap {
	bitmap, err := ui.DecodeBitmapScaled(resources.Icon, 96)
	if err != nil {
		panic("Mailvell 应用图标无效：" + err.Error())
	}
	return bitmap
}
