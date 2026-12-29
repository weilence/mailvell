package app

import (
	"github.com/weilence/mailvell/internal/ui"
	composerui "github.com/weilence/mailvell/internal/ui/composer"
)

// The application orchestration uses the same view models as the native UI.
// These aliases keep the model names local and readable in this package.
type key = ui.Key
type row = ui.Row
type mailbox = ui.Mailbox
type searchView = ui.SearchView

type statusKind = ui.StatusKind

const (
	statusPlain      = ui.StatusPlain
	statusReading    = ui.StatusReading
	statusSyncing    = ui.StatusSyncing
	statusSyncDone   = ui.StatusSyncDone
	statusSyncFailed = ui.StatusSyncFailed
)

const (
	densityComfortable = ui.DensityComfortable
	densityCompact     = ui.DensityCompact
	appearanceSystem   = ui.AppearanceSystem
	appearanceLight    = ui.AppearanceLight
	appearanceDark     = ui.AppearanceDark
	textSizeStandard   = ui.TextSizeStandard
	textSizeLarge      = ui.TextSizeLarge
	textSizeLargest    = ui.TextSizeLargest
	defaultDensity     = ui.DefaultDensity
	defaultAppearance  = ui.DefaultAppearance
	defaultTextSize    = ui.DefaultTextSize
	defaultSide        = ui.DefaultSide
	defaultList        = ui.DefaultList
	chooseSenderLabel  = composerui.ChooseSenderLabel
)
