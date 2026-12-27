// Package resources exposes files shipped with the application. Its Go files
// are build-time helpers and are not copied into the app's resource directory.
package resources

import _ "embed"

// Icon is the single application icon used by the title bars. mygo build also
// reads the same resources/icon.png for the executable and window icons.
//
//go:embed icon.png
var Icon []byte
