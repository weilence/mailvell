package ui

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
)

const (
	DefaultSide = 216
	DefaultList = 360

	DensityComfortable = "舒适"
	DensityStandard    = "标准"
	DensityCompact     = "紧凑"
	AppearanceSystem   = "跟随系统"
	AppearanceLight    = "浅色"
	AppearanceDark     = "深色"
	TextSizeStandard   = "标准"
	TextSizeLarge      = "较大"
	TextSizeLargest    = "大"

	DefaultDensity    = DensityStandard
	DefaultAppearance = AppearanceSystem
	DefaultTextSize   = TextSizeStandard
)

func ValidDensity(v string) bool {
	return v == DensityComfortable || v == DensityStandard || v == DensityCompact
}

func ValidAppearance(v string) bool {
	return v == AppearanceSystem || v == AppearanceLight || v == AppearanceDark
}

func ValidTextSize(v string) bool {
	return v == TextSizeStandard || v == TextSizeLarge || v == TextSizeLargest
}

func TextSizeScale(v string) float32 {
	switch v {
	case TextSizeLarge:
		return 1.15
	case TextSizeLargest:
		return 1.3
	}
	return 1
}

func ThemeSource(v string) mygo.ThemeSource {
	switch v {
	case AppearanceLight:
		return mygo.ThemeLight
	case AppearanceDark:
		return mygo.ThemeDark
	}
	return mygo.ThemeSystem
}

// StatusKind classifies the visible status message. UI state derives behavior
// from this kind while Status remains the single user-facing description.
type StatusKind int

const (
	StatusPlain StatusKind = iota
	StatusReading
	StatusSyncing
	StatusSyncDone
	StatusSyncFailed
)

// CachePanel is the retained UI state of one account's cache controls.
type CachePanel struct {
	Offline *ui.Signal[string]
	Limit   *ui.Signal[string]
	Usage   *ui.Signal[CacheUsage]
	Note    *ui.Signal[string]
}

type CacheUsage struct {
	Images  int64
	Used    int64
	Checked bool
	Err     string
}

func OfflineKey(days int) string {
	if days <= 0 {
		return "off"
	}
	return strconv.Itoa(days)
}

func ParseOfflineKey(v string) (int, bool) {
	if v == "off" {
		return 0, true
	}
	days, err := strconv.Atoi(v)
	if err != nil || days <= 0 || !account.ValidOfflineDays(days) {
		return 0, false
	}
	return days, true
}

func OfflineLabel(v string) string {
	if v == "off" {
		return "关闭"
	}
	return v + " 天"
}

func OfflineKeys() []string {
	options := account.OfflineOptions()
	out := make([]string, len(options))
	for i, days := range options {
		out[i] = OfflineKey(days)
	}
	return out
}

func LimitKey(limit int64) string { return strconv.FormatInt(limit, 10) }

func ParseLimitKey(v string) (int64, bool) {
	limit, err := strconv.ParseInt(v, 10, 64)
	if err != nil || !account.ValidCacheLimit(limit) {
		return 0, false
	}
	return limit, true
}

func LimitKeys() []string {
	options := account.CacheLimitOptions()
	out := make([]string, len(options))
	for i, limit := range options {
		out[i] = LimitKey(limit)
	}
	return out
}

func LimitLabel(v string) string {
	limit, err := strconv.ParseInt(v, 10, 64)
	if err != nil || limit <= 0 {
		limit = account.DefaultCacheLimit
	}
	switch {
	case limit%(1<<30) == 0:
		return fmt.Sprintf("%d GiB", limit>>30)
	case limit%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", limit>>20)
	}
	return FormatCacheSize(limit)
}

func FormatCacheSize(n int64) string {
	if n < 0 {
		n = 0
	}
	switch {
	case n >= 1<<30:
		return trimDecimal(fmt.Sprintf("%.2f", float64(n)/(1<<30))) + " GiB"
	case n >= 1<<20:
		return trimDecimal(fmt.Sprintf("%.1f", float64(n)/(1<<20))) + " MiB"
	case n >= 1<<10:
		return trimDecimal(fmt.Sprintf("%.1f", float64(n)/(1<<10))) + " KiB"
	}
	return fmt.Sprintf("%d B", n)
}

func trimDecimal(v string) string {
	v = strings.TrimRight(v, "0")
	return strings.TrimRight(v, ".")
}

// SyncPanel retains the editable global timing fields while the settings page
// rebuilds. Parse and SetValues keep display encoding next to the controls.
type SyncPanel struct {
	InboxSafety    *ui.Signal[string]
	InboxPoll      *ui.Signal[string]
	SelectedFolder *ui.Signal[string]
	OtherFolder    *ui.Signal[string]
	FolderList     *ui.Signal[string]
	IdleWait       *ui.Signal[string]
	BackoffBase    *ui.Signal[string]
	BackoffMax     *ui.Signal[string]
	JobTimeout     *ui.Signal[string]
	DraftDebounce  *ui.Signal[string]
	Note           *ui.Signal[string]
}

type SyncField struct {
	Label  string
	Unit   string
	Hint   string
	Def    int
	Signal *ui.Signal[string]
	Get    func(mc.SyncSettings) int
	Set    func(*mc.SyncSettings, int)
}

func syncFieldText(v int) string {
	if v == 0 {
		return ""
	}
	return strconv.Itoa(v)
}

func NewSyncPanel(settings mc.SyncSettings) *SyncPanel {
	return &SyncPanel{
		InboxSafety:    ui.NewSignal(syncFieldText(settings.InboxIdleSafetySeconds)),
		InboxPoll:      ui.NewSignal(syncFieldText(settings.InboxPollSeconds)),
		SelectedFolder: ui.NewSignal(syncFieldText(settings.SelectedFolderSeconds)),
		OtherFolder:    ui.NewSignal(syncFieldText(settings.OtherFolderSeconds)),
		FolderList:     ui.NewSignal(syncFieldText(settings.FolderListSeconds)),
		IdleWait:       ui.NewSignal(syncFieldText(settings.IdleWaitSeconds)),
		BackoffBase:    ui.NewSignal(syncFieldText(settings.BackoffBaseSeconds)),
		BackoffMax:     ui.NewSignal(syncFieldText(settings.BackoffMaxSeconds)),
		JobTimeout:     ui.NewSignal(syncFieldText(settings.JobTimeoutSeconds)),
		DraftDebounce:  ui.NewSignal(syncFieldText(settings.DraftDebounceMilliseconds)),
		Note:           ui.NewSignal(""),
	}
}

func (p *SyncPanel) Fields() []SyncField {
	return []SyncField{
		{
			Label: "收件箱 IDLE 安全核对", Unit: "秒", Signal: p.InboxSafety,
			Def:  mc.DefaultInboxIdleSafetySeconds,
			Hint: "默认 900 秒（15 分钟）；INBOX 未被选中且 IDLE 正常时仍定期核对，事件到达会立即同步。",
			Get:  func(s mc.SyncSettings) int { return s.InboxIdleSafetySeconds },
			Set:  func(s *mc.SyncSettings, v int) { s.InboxIdleSafetySeconds = v },
		},
		{
			Label: "无 IDLE 收件箱轮询", Unit: "秒", Signal: p.InboxPoll,
			Def:  mc.DefaultInboxPollSeconds,
			Hint: "默认 180 秒（3 分钟）；INBOX 未被选中且服务器不支持或拒绝 IDLE 时使用。",
			Get:  func(s mc.SyncSettings) int { return s.InboxPollSeconds },
			Set:  func(s *mc.SyncSettings, v int) { s.InboxPollSeconds = v },
		},
		{
			Label: "当前文件夹检查", Unit: "秒", Signal: p.SelectedFolder,
			Def:  mc.DefaultSelectedFolderSeconds,
			Hint: "默认 180 秒（3 分钟）；只对当前选中文件夹使用高频检查。",
			Get:  func(s mc.SyncSettings) int { return s.SelectedFolderSeconds },
			Set:  func(s *mc.SyncSettings, v int) { s.SelectedFolderSeconds = v },
		},
		{
			Label: "其他文件夹低频检查", Unit: "秒", Signal: p.OtherFolder,
			Def:  mc.DefaultOtherFolderSeconds,
			Hint: "默认 900 秒（15 分钟）；离开当前文件夹后立即降级，使用 STATUS 或完整核对。",
			Get:  func(s mc.SyncSettings) int { return s.OtherFolderSeconds },
			Set:  func(s *mc.SyncSettings, v int) { s.OtherFolderSeconds = v },
		},
		{
			Label: "文件夹列表刷新", Unit: "秒", Signal: p.FolderList,
			Def:  mc.DefaultFolderListSeconds,
			Hint: "默认 900 秒（15 分钟）；与邮件状态检查独立，支持时合并 LIST-STATUS。",
			Get:  func(s mc.SyncSettings) int { return s.FolderListSeconds },
			Set:  func(s *mc.SyncSettings, v int) { s.FolderListSeconds = v },
		},
		{
			Label: "IDLE 单次最长等待", Unit: "秒", Signal: p.IdleWait,
			Def:  mc.DefaultIdleWaitSeconds,
			Hint: "默认 1200 秒（20 分钟），最大 1680 秒（28 分钟，低于 RFC 建议的 29 分钟）。",
			Get:  func(s mc.SyncSettings) int { return s.IdleWaitSeconds },
			Set:  func(s *mc.SyncSettings, v int) { s.IdleWaitSeconds = v },
		},
		{
			Label: "失败退避起点", Unit: "秒", Signal: p.BackoffBase,
			Def:  mc.DefaultBackoffBaseSeconds,
			Hint: "默认 5 秒；失败后的首次重试等待时间。",
			Get:  func(s mc.SyncSettings) int { return s.BackoffBaseSeconds },
			Set:  func(s *mc.SyncSettings, v int) { s.BackoffBaseSeconds = v },
		},
		{
			Label: "失败退避上限", Unit: "秒", Signal: p.BackoffMax,
			Def:  mc.DefaultBackoffMaxSeconds,
			Hint: "默认 300 秒（5 分钟）；必须不小于退避起点。",
			Get:  func(s mc.SyncSettings) int { return s.BackoffMaxSeconds },
			Set:  func(s *mc.SyncSettings, v int) { s.BackoffMaxSeconds = v },
		},
		{
			Label: "同步任务超时", Unit: "秒", Signal: p.JobTimeout,
			Def:  mc.DefaultJobTimeoutSeconds,
			Hint: "默认 180 秒（3 分钟）；仅同步任务整体超时，不暴露内部 TCP/SMTP 超时。",
			Get:  func(s mc.SyncSettings) int { return s.JobTimeoutSeconds },
			Set:  func(s *mc.SyncSettings, v int) { s.JobTimeoutSeconds = v },
		},
		{
			Label: "草稿自动保存防抖", Unit: "毫秒", Signal: p.DraftDebounce,
			Def:  mc.DefaultDraftDebounceMilliseconds,
			Hint: "默认 800 毫秒；停止输入后延迟保存，关闭、发送和放弃仍立即落盘。",
			Get:  func(s mc.SyncSettings) int { return s.DraftDebounceMilliseconds },
			Set:  func(s *mc.SyncSettings, v int) { s.DraftDebounceMilliseconds = v },
		},
	}
}

func (p *SyncPanel) SetValues(settings mc.SyncSettings) {
	for _, field := range p.Fields() {
		field.Signal.Set(syncFieldText(field.Get(settings)))
	}
}

func (p *SyncPanel) Parse() (mc.SyncSettings, error) {
	var settings mc.SyncSettings
	for _, field := range p.Fields() {
		raw := strings.TrimSpace(field.Signal.Peek())
		if raw == "" {
			// Unset: the effective value comes from DefaultSyncSettings.
			continue
		}
		value, err := strconv.ParseInt(raw, 10, 32)
		if err != nil {
			var numErr *strconv.NumError
			if errors.As(err, &numErr) && numErr.Err == strconv.ErrRange {
				return settings, fmt.Errorf("%s超出可保存范围（%s）", field.Label, field.Unit)
			}
			return settings, fmt.Errorf("%s必须是整数（%s）", field.Label, field.Unit)
		}
		if value == 0 {
			return settings, fmt.Errorf("%s不能为 0；留空可使用默认值", field.Label)
		}
		field.Set(&settings, int(value))
	}
	if err := settings.Validate(); err != nil {
		return settings, err
	}
	return settings, nil
}

type SyncStatus struct {
	Mode      string
	LastCheck time.Time
	Failed    bool
}

func (s *State) AccountStatus(ac account.Account) *ui.Signal[SyncStatus] {
	key := storage.Scope(ac)
	if s.accountStatus == nil {
		s.accountStatus = make(map[string]*ui.Signal[SyncStatus])
	}
	if s.accountStatus[key] == nil {
		s.accountStatus[key] = ui.NewSignal(SyncStatus{})
	}
	return s.accountStatus[key]
}

// State owns all reactive UI state shared by the main window and compose
// windows. It contains no background workers; callbacks publish into it only
// through the UI thread.
type State struct {
	accountStatus              map[string]*ui.Signal[SyncStatus]
	Startup                    *ui.Signal[string]
	Restoring                  *ui.Signal[bool]
	Resume                     *ReadingSession
	ListPosition, BodyPosition *ui.Signal[Position]
	OpenCards                  *ui.Signal[[]CardState]
	ExpandedThreads            *ui.Set[Key]
	DirectoryRevision          *ui.Signal[uint64]
	ExpandedFolders            *ui.Set[FolderBranch]
	Pinned                     *ui.Signal[[]FolderBranch]
	FolderOrders               *ui.Signal[[]FolderOrder]

	SideWidth, ListWidth *ui.Signal[float32]
	InlineDraft          *ui.Signal[*InlineDraft]
	LocalDrafts          *ui.Signal[[]LocalDraft]
	SideCollapsed        *ui.Signal[bool]
	SettingsID           *ui.Signal[string]
	Recovery             *ui.Signal[*Recovery]
	SuggestRecovery      *ui.Signal[bool]
	Expanded             map[string]*ui.Signal[bool]
	SyncFailed           *ui.Signal[bool]
	Config               *ui.Signal[*mc.Config]
	Box                  *ui.Signal[*Mailbox]
	AccountEditors       map[string]*AccountEditor
	NewAccountEditor     *AccountEditor
	IdentityEditors      map[string]*IdentityEditor
	ActiveIdentityEditor *ui.Signal[*IdentityEditor]
	Chosen               *ui.Signal[Key]
	Message              *ui.Signal[*mail.Message]
	Status               *ui.Signal[string]
	StatusKind           *ui.Signal[StatusKind]
	Filters              *ui.Signal[SearchFilters]
	Query                *ui.Signal[string]
	Search               *ui.Signal[*SearchView]
	SearchScroll         *ui.ScrollState
	Picked               *ui.Signal[*mail.Summary]
	ConfirmAccounts      *ui.Signal[bool]
	ExpiredGrants        *ui.Set[string]
	Authorizing          *ui.Signal[bool]
	Locked               *ui.Signal[bool]
	RefreshRequest       *ui.Signal[uint64]
	LocalFolderLoading   *ui.Signal[bool]
	MoreLoading          *ui.Signal[bool]
	MoreError            *ui.Signal[string]
	Pending              *ui.Signal[bool]
	readerReady          *ui.Signal[bool]
	ListScroll           *ui.ScrollState
	Density              *ui.Signal[string]
	Appearance           *ui.Signal[string]
	TextSize             *ui.Signal[string]
	PrefsOpen            *ui.Signal[bool]
	StorageOpen          *ui.Signal[bool]
	SyncOpen             *ui.Signal[bool]
	PrivacyOpen          *ui.Signal[bool]
	NetworkOpen          *ui.Signal[bool]
	SyncPanel            *SyncPanel
	CachePanels          map[string]*CachePanel
	QueuePending         *ui.Signal[int]
	QueueFailed          *ui.Signal[int]
	QueueReason          *ui.Signal[string]
	QueueWait            *ui.Signal[string]
	Win                  *ui.Context
}

func NewState(c *mc.Config, box *Mailbox) *State {
	return &State{
		readerReady:       ui.NewSignal(false),
		Startup:           ui.NewSignal(ResumeReading),
		Restoring:         ui.NewSignal(false),
		ListPosition:      ui.NewSignal(Position{}),
		BodyPosition:      ui.NewSignal(Position{}),
		OpenCards:         ui.NewSignalFunc([]CardState(nil), slices.Equal[[]CardState]),
		ExpandedThreads:   ui.NewSet[Key](),
		DirectoryRevision: ui.NewSignal(uint64(0)),
		ExpandedFolders:   ui.NewSet[FolderBranch](),
		Pinned:            ui.NewSignalFunc([]FolderBranch(nil), slices.Equal[[]FolderBranch]),
		FolderOrders:      ui.NewSignalFunc([]FolderOrder(nil), func(a, b []FolderOrder) bool { return false }),

		InlineDraft:          ui.NewSignal[*InlineDraft](nil),
		LocalDrafts:          ui.NewSignalFunc([]LocalDraft(nil), slices.Equal[[]LocalDraft]),
		SideCollapsed:        ui.NewSignal(false),
		SideWidth:            ui.NewSignal(float32(DefaultSide)),
		ListWidth:            ui.NewSignal(float32(DefaultList)),
		SettingsID:           ui.NewSignal(""),
		Recovery:             ui.NewSignal[*Recovery](nil),
		SuggestRecovery:      ui.NewSignal(false),
		Expanded:             make(map[string]*ui.Signal[bool]),
		SyncFailed:           ui.NewSignal(false),
		Config:               ui.NewSignal(c),
		Box:                  ui.NewSignal(box),
		ActiveIdentityEditor: ui.NewSignal[*IdentityEditor](nil),
		Chosen:               ui.NewSignal(Key{}),
		Message:              ui.NewSignal[*mail.Message](nil),
		Status:               ui.NewSignal("就绪"),
		StatusKind:           ui.NewSignal(StatusPlain),
		Filters:              ui.NewSignal(SearchFilters{}),
		Query:                ui.NewSignal(""),
		Search:               ui.NewSignal[*SearchView](nil),
		Picked:               ui.NewSignal[*mail.Summary](nil),
		ConfirmAccounts:      ui.NewSignal(false),
		ExpiredGrants:        ui.NewSet[string](),
		Authorizing:          ui.NewSignal(false),
		Locked:               ui.NewSignal(false),
		RefreshRequest:       ui.NewSignal(uint64(0)),
		LocalFolderLoading:   ui.NewSignal(false),
		MoreLoading:          ui.NewSignal(false),
		MoreError:            ui.NewSignal(""),
		Pending:              ui.NewSignal(false),
		ListScroll:           ui.NewScrollState(),
		SearchScroll:         ui.NewScrollState(),
		Density:              ui.NewSignal(DefaultDensity),
		Appearance:           ui.NewSignal(DefaultAppearance),
		TextSize:             ui.NewSignal(DefaultTextSize),
		PrefsOpen:            ui.NewSignal(true),
		StorageOpen:          ui.NewSignal(false),
		SyncOpen:             ui.NewSignal(false),
		PrivacyOpen:          ui.NewSignal(false),
		NetworkOpen:          ui.NewSignal(false),
		CachePanels:          make(map[string]*CachePanel),
		QueuePending:         ui.NewSignal(0),
		QueueFailed:          ui.NewSignal(0),
		QueueReason:          ui.NewSignal(""),
		QueueWait:            ui.NewSignal(""),
	}
}

func (s *State) CachePanelFor(ac account.Account) *CachePanel {
	if p := s.CachePanels[ac.ID]; p != nil {
		return p
	}
	p := &CachePanel{
		Offline: ui.NewSignal(OfflineKey(ac.OfflineWindow())),
		Limit:   ui.NewSignal(LimitKey(ac.CacheLimitBytes())),
		Usage:   ui.NewSignal(CacheUsage{}),
		Note:    ui.NewSignal(""),
	}
	if s.CachePanels == nil {
		s.CachePanels = map[string]*CachePanel{}
	}
	s.CachePanels[ac.ID] = p
	return p
}

func (s *State) SyncPanelFor() *SyncPanel {
	if s.SyncPanel != nil {
		return s.SyncPanel
	}
	settings := mc.SyncSettings{}
	if cfg := s.Config.Peek(); cfg != nil && cfg.Sync != nil {
		settings = cfg.Sync.Overrides()
	}
	s.SyncPanel = NewSyncPanel(settings)
	return s.SyncPanel
}
