# 测试与验证

[文档导航](../README.zh-CN.md)

## 验证命令

直接在主仓库的 `master` 分支开发，无需额外的 worktree。在 Windows PowerShell 中从仓库根目录运行以下命令，使用 Go 1.27.3 和项目固定的 MyGo 工具。

```powershell
$env:CGO_ENABLED = '0'
go test -count=1 ./...
go vet ./...
go tool mygo vet .
git diff --check
```

### 主窗口改版回归

- 用 `TestPinnedFolderAndCollapsedMenu`、`TestListDensityAndPreview` 和 `TestThreadMultiSelection` 检查固定目录、折叠菜单、三种密度、多选计数与阅读目标。
- 用 `TestSearchAppliedFilters` 和 `TestSearchFolderConditionsPrecedeLimit` 确认组合条件先于结果上限生效。`TestSearchBodySnippetIsLocalToResult` 保证命中片段单独返回，不覆盖缓存摘要。用 `TestEnqueueSeenAtomic` 和 `TestBatchMarkReadOffline` 检查本地批量回滚、未读数与离线队列。
- 用 `TestConversationScopedCommands` 和 `TestInlineReplyTargetAndHandoff` 检查地址复制、附件索引、普通回复操作和草稿交接。`TestInlineDraftPerMessageRestart` 验证同一发件人同一会话的多份草稿在重启后独立恢复。`TestAttachmentZIP` 检查 ZIP 文件内容、重名、路径清理和取消时保留已有文件。无头测试不创建系统 WebView。平台复核时还需检查真实正文滚动、输入焦点、分隔线拖动和文件保存对话框。 `TestAccountDraftsWithServerFolder`、`TestDraftsWithoutServerFolder` 和 `TestStandaloneDraftInAccountFolder` 检查账户隔离、服务器草稿共存、折叠目录、独立窗口复用和回退到空白后的清理。

### 测试分层

- `go test -count=1 ./internal/...` 运行单元测试和包内白盒测试。纯逻辑就近测试。需要注入私有协议回调、直接修改数据库行、控制窗口生命周期或指定异步事件顺序的测试也留在原包，其中包含组件和集成测试。
- `go test -count=1 ./tests/integration/...` 通过公开接口验证模块协作。子目录按授权（auth）、协议（imap）、SQLite 存储（cache）和账户配置与凭证（config）划分。根目录覆盖 TLS 和 STARTTLS 投递、增量同步写入 SQLite、离线操作重放及 SMTP 接受后归档失败的重启恢复。
- `go test -count=1 ./tests/ui/...` 通过 MyGo Tester 驱动无头主窗口，检查收件箱、目录切换、离线阅读、离线队列重放与冲突、分页恢复和后台同步。使用 `app.NewHeadless` 注入临时缓存、内存凭证、回环服务证书及同步策略，通过界面和只读快照验证结果。无需桌面会话。
- 默认 `go test ./...` 执行上述三组。新增用例优先选择能复现问题的最小范围。只有验证原生窗口、桌面启动或跨进程交互时才需要桌面 E2E。
- `internal/testutil` 提供临时密钥存储和本地 TLS 证书。`imapmock` 提供可记录命令的模拟服务器和内存邮箱，`smtpmock` 提供单连接收信端，`oauthmock` 只向回环地址模拟浏览器回调。测试不访问真实邮箱。
- `tests/e2e` 在独立桌面进程运行 `app.Run()`，通过 MyGo 自动化检查首次启动、打开账号管理和添加邮箱入口。只在该测试程序中加载自动化插件。默认跳过，运行时会显示原生窗口，使用空白临时配置和缓存，不录入凭证。需要可用的桌面会话。

在 macOS 或 Linux 上运行桌面测试：

```sh
MAILVELL_E2E=1 go test -count=1 ./tests/e2e/...
```

在 Windows PowerShell 上运行桌面测试：

```powershell
$env:MAILVELL_E2E = '1'
try { go test -count=1 ./tests/e2e/... } finally { Remove-Item Env:MAILVELL_E2E }
```

### 按功能运行测试

- `go test -count=1 -run 'TestArchiveRetry|TestFailedOperation|TestOfflineReplay|TestGoogleProtocolSwitchWithPendingWork|TestSwitchRequiresEmptyMailboxQueue' ./tests/integration ./tests/integration/auth ./internal/app` 检查投递与归档分离、重启重放顺序及切换协议时的待办检查。
- `go test -run 'TestInboxThroughView|TestIncrementalRefresh|TestRestartRestoresCachedPagesAcrossFolders' -count=1 ./tests/ui` 使用本地 TLS IMAP 和 MyGo Tester，检查预取未改已读、打开正文、移动、关闭服务器、重启及离线读取。
- `go test -run 'TestOfflineQueue|TestQueue' -count=1 ./tests/ui` 使用可切换的本地回环代理和 MyGo Tester，检查离线标记、移动、归档、删除的即时界面与缓存更新，重启和恢复网络后的顺序重放，以及永久冲突的中文原因与放弃处理。
- `go test -count=1 -run TestCompose ./internal/app` 检查双窗口输入焦点和关闭隔离、发送期间关闭保护、切换邮箱和迟到的发送结果。
- `go test -run TestDraft -count=1 ./internal/app` 使用 MyGo Tester 和同一临时缓存重建应用，检查独立写信窗口自动保存、重启后内容与附件恢复、恢复草稿的放弃确认与删除、发送成功删除、失败保留并可恢复、缺失或修改账户/发件身份的中文提示与重新选择，并检查 `Untracked` 和 `StaticEffects` 为空。
- `go test -run 'TestSettingsWindowPreservesMainContextAndReopens|TestSettingsMenuOpensSeparateWindows|TestSettingsAccountContext|TestManualAccountThenExtraIdentity|TestInlineAccountDraftValidationAndFirstRun|TestInlineAccountEditKeepsMainContextAndDoesNotDuplicate|TestReplyWindow|TestComposeForcedCloseProcessesLateResultOnce|TestInlineAccountSaveCompletesAfterOwnerAndMainCloseWithComposeOpen' -count=1 ./internal/app` 使用 MyGo Tester 和无头窗口适配器，检查「设置与账号」菜单的「设置」「账号」两项分别打开独立窗口、设置窗口仅含三个分类且不含账号管理、账号管理窗口与设置窗口并存和互不关闭、两个窗口各自的聚焦复用/原生关闭/重开、当前分类与选中账户保持、账号内联编辑与「新邮箱」草稿、快速/手动新增、失败保留输入与重试、重置与服务器折叠、保存后草稿转正式账号、主窗口选择和搜索/滚动保持、发件身份在账号管理右侧内联新增与编辑且不创建新窗口、保存失败保留输入、取消丢弃草稿并返回账号详情、独立回复与写信窗口、多窗口、发送中拦截关闭、强制销毁后的迟到结果只处理一次、所有者链关闭后仍由存活写信窗口完成迟到账号保存及主视图不被替换。
- `go test -run TestSearch -count=1 ./internal/app` 使用 MyGo Tester 和临时缓存，检查输入后异步出现跨页旧命中、中文与正文搜索、缓存不可用/查询失败降级、截断总匹配数、离线打开并标已读入队、清空查询恢复列表与选中和滚动、连续输入丢弃旧结果、切换文件夹取消旧结果，以及在结果上标记已读/未读、移动、归档、删除和草稿确认都走离线队列并更新显示；同时检查搜索不发起网络请求、不改变已读状态、不下载未缓存正文（打开时按需读取并提示失败），并验证 `Untracked` 和 `StaticEffects` 为空。
- `go test -run TestCacheSettings -count=1 ./internal/app` 使用 MyGo Tester、临时配置与临时缓存，检查「存储与缓存」显示每账户的自动离线范围、上限和用量；修改后立即写入临时 `mailboxes.json`，重建应用后仍保留；缺失字段显示 90 天和 5 GiB；关闭自动离线后同步不再后台预取，但手动打开仍缓存正文；把上限调低后该账户超限正文立即回收、用量文本更新、另一账户正文不受影响；保存失败、用量读取失败和缓存不可用时的中文提示与回退；账号管理窗口内联编辑邮箱并保存后保留缓存字段；并检查 `Untracked` 和 `StaticEffects` 为空。
- `go test -run 'TestRapidFolderSwitch|TestSyncNavigation|TestSyncServerFailure|TestCondStoreUIDValidity|TestNOModSeqFallback|TestPollingFallback|TestFolderRefreshCoalesces|TestLoadMore' -count=1 ./tests/ui ./internal/app` 使用合成 `imapmock` 服务器和 MyGo Tester，检查重复切换已缓存且 fresh 的文件夹立即显示且不重复 LOGIN/LIST/EXAMINE、同步和预取共用一个只读会话、IDLE 事件驱动后台同步不切换当前视图、导航不取消进行中的同步且队列乐观状态能在远程旧标记覆盖后恢复、服务器断开后的退避与重连、CONDSTORE 增量与 UIDVALIDITY 单次 `EXAMINE` 全量替换、NOMODSEQ 和无 IDLE 的轮询降级、进行中刷新请求的合并，以及滚动到列表末尾自动加载更早邮件的分页与失败重试。
- `go test -run 'TestOtherFolderStatusProbe|TestStatusFallbackWithoutReliableModSeq|TestSelectedFolderHighFrequency|TestIdleInboxSafety|TestNoIdleInbox|TestFolderListStatusCombinesProbes|TestManyOpenedFoldersBoundedLowFrequencyProbes|TestPrefetchYieldsToManualRefresh|TestSyncSettingsUIValidationPersistenceAndRestore|TestSyncSettingsRuntimeApplyWithoutReconnect|TestDraftDebounceSettingAndRuntimeReschedule' -count=1 ./tests/ui ./internal/app` 检查非选中目录 STATUS 无变化跳过、同数量已读/未读交换仍触发增量、UIDVALIDITY 替换、STATUS 失败一次后安全回退并恢复探活、无 CONDSTORE/NOMODSEQ 的低频完整 UID/FLAGS 对账、当前文件夹高频与离开立即降级、IDLE 安全核对和事件即时刷新、无 IDLE 的快速轮询、LIST-STATUS 合并与目录列表独立周期、打开大量目录后的跟踪上限与请求量、预取让出给手动刷新且不重连、设置页校验/持久化/恢复默认/运行期生效，以及草稿防抖配置与强制落盘。
- `go test -v -count=3 ./tests/integration -run ^TestTwoAccountSync$` 分别记录两个回环邮箱的同步耗时，检查两份结果的账户归属。
- `go test -count=1 ./internal/mail/... ./internal/ui/...` 检查同步策略/退避/目录角色、预取离线窗口与单批上限、离线操作顺序、队列永久失败原因、草稿防抖状态机/保存删除顺序/身份指纹，以及目录显示名和时间格式等纯视图模型。
- `go test -count=1 ./internal/storage ./tests/integration/cache` 检查数据库重开、账户隔离、UID 回收、原信校验、附件、分页、待归档副本、离线操作队列、本地草稿的保存、顺序、更新、删除、附件字节往返与损坏报告，全文搜索的主题/发件人/收件人/抄送/正文匹配、中文与大小写、`%` `_` `\` 字面匹配、跨页旧命中、结果顺序与上限、正文淘汰后仍可搜索和摘要/标记更新不清除搜索文本，每账户独立配额、按访问时间淘汰、共享对象每账户计量一次、只解除超限账户引用、最后一个引用消失后删除对象与文件、清理孤立对象、非法/零/负上限回退默认值，以及 `folder_sync` 基线持久化、失败合并不更新基线、空文件夹增量状态和旧版库原样保留。
- `go test -count=1 ./internal/account ./internal/mail ./internal/mail/codec ./internal/mailcore ./internal/protocol/... ./internal/account/oauth ./tests/integration/...` 检查本地 TLS/STARTTLS、认证、MIME、凭证回滚，显式已读目标、移动幂等和永久冲突，每账户缓存字段的 JSON 往返、旧配置缺省值、显式关闭、非法值校验和保存缓存设置不写入凭证或改动收发服务器；合成 IMAP 用例还覆盖 CONDSTORE 的 UIDNEXT/HIGHESTMODSEQ 无变更快路径、稀疏 CHANGEDSINCE 标记不当作删除、UID 搜索核对删除、新 UID、UIDVALIDITY/超页全量回退、失败不推进基线、无 CONDSTORE/NOMODSEQ/零 HIGHESTMODSEQ 降级、QRESYNC 能力不伪造命令、IDLE 事件与 `BODY.PEEK` 只读预取、STATUS 与 LIST-STATUS 响应；设置测试覆盖全部默认值/合法范围、零负数越界与退避反转、旧配置缺省和损坏字段清理、`PutSyncSettings` 不触碰账户/凭证，以及并发保存时保留最新全局设置。
- 需查看合成截图时，先创建 `build` 目录，在当前会话设置 `$env:MAILVELL_RENDER='1'`，然后运行 `go test -count=1 -run 'TestView|TestMailbox|TestQuickSetupDuplicate' ./internal/app`。
- 竞态检测需配置可用的 C 编译器，并在独立会话启用 CGO 后执行 `go test -race ./...`。

## 阅读器验证

重启、未读标志、新邮件插入和 UIDVALIDITY 失效由 `internal/app/session_test.go` 验证。WebView 冒烟测试另行检查延迟布局下的定位和手动滚动。

`go test ./internal/ui ./internal/storage -run '^$' -bench BenchmarkReader -benchmem` 可对比增量更新与正文解码成本。常规测试检查 1、27、500 封会话的单条摘要更新不超过 1 KiB，重复快照不发送。原生冒烟程序还会检查切换时的节点和 WebView 复用，分别输出 HTML 与纯文本从提交到 DOM 就绪的中位数和 P95。隐藏窗口计时不代表屏幕显示时间，在同一机器上对比，避免给 CI 设置固定毫秒阈值。

macOS 和 Windows 可运行 `CGO_ENABLED=0 go run -tags reader_smoke ./tests/e2e/reader_webview`（PowerShell 先设置环境变量）。使用合成邮件和回环服务器验证样式与图片权限隔离、授权与撤销、延迟图片、段落位置、快速切换、折叠、滚动已读和渲染失败后的页面重建。无头测试直接观察同一会话控制器的卡片快照和命令，无法验证真实 DOM 的布局或滚动行为。测试使用回环 HTTP 代理模拟 CONNECT，目标固定为本地夹具服务。MyGo beta.16 在本机即使加载空白 WebView，UI 线程结束进程时也能复现 0xc0000409。桌面入口和冒烟程序都在事件循环及应用清理完成后才从另一线程退出。

### 自定义协议验证

在仓库根目录运行 `CGO_ENABLED=0 go run -tags reader_smoke ./tests/e2e/reader_protocol`（PowerShell 先设置环境变量）。该实验使用独立的临时 Untrusted WebView、阅读器宿主页和清洗后的合成正文，在沙箱 `iframe.srcdoc` 中验证本地协议。仅测试处理器能访问固定的回环图片服务，不涉及真实账户。

检查延迟响应期间正文已完成布局、普通图片可解码、候选图片与 CSS 背景图走本地协议、未登记编号被拒绝、正文直连路径零请求。预热后用 20 个不同地址加载同一张 37×23 PNG，报告从设置地址到观测到解码尺寸的 P50 和 P95，包含原生 Eval 往返。该结果不代表真实邮件首屏耗时。用 `go test ./internal/mail/html -run "^$" -bench BenchmarkRenderRemoteImages -benchmem` 对比未授权和已授权时的清洗开销，真实首屏与大图内存仍需在原生进程中测量。

### 远程图片下载验收

在 Windows 的 PowerShell 下运行阅读器原生验证。确认输出包含 `external CSS, relative import, image and font permissions passed`。仅授权样式时应出现加载图片入口，字体和背景图请求数均为零。

```powershell
$env:CGO_ENABLED = "0"
go run -tags reader_smoke ./tests/e2e/reader_protocol
go run -tags reader_smoke ./tests/e2e/reader_webview
```

临时数据库用例验证明文和加密模式下的跨重启复用、清除与迟到写入。回环测试覆盖 304、静态图片期限和关闭共享下载中的一张卡片。

运行 `go test ./internal/mail/html -run SVG` 检查矢量内容与内嵌位图保留、外部图层移除、响应头、文档导航拒绝、脚本及外部引用、伪造类型、大小和复杂度限制。阅读器冒烟测试核对远程与 CID SVG 的原生解码尺寸，以及授权前、智能加载和撤权后的显示差异。

运行 `go test ./internal/mailcore ./internal/ui ./internal/mail/html -run "ImageMode|TestConversationReader"` 检查模式持久化、多邮箱独立保存、当前正文切换、旧编号失效和全部加载时的网络限制。

用 `go test -race ./internal/mail/html ./internal/ui` 检查[图片下载策略](../architecture/security.md#远程图片下载)、请求去重、会话显示前等待、撤权取消和过期编号失效。测试通过专用传输层或回环代理访问合成图片，保留生产环境的地址限制。完整阅读器冒烟测试还检查授权前零请求、智能加载时图片与 CSS 背景加载、503 响应后只重试失败图片且不放行跟踪器、重定向不携带 Cookie 或 Referer、撤销后请求数不增加、慢图片不阻塞正文，以及切回邮件时跳转后的 PNG 和直返 SVG 能从内存显示且不增加请求。调度改动前后的对照结果见[合成邮件测量](../architecture/remote-resources.md#合成邮件测量)。

用 `go test ./tools/updaterules` 检查来源摘要和筛选边界。用 `go test ./internal/mail/html -run "Tracker|HiddenPixel|Pack"` 验证回执路径、域名边界、占位图与响应式图片、重定向逐跳拦截和重新打开后的权限恢复。阅读器冒烟测试让隐藏像素与 CSS 背景图共用同一地址，验证仅计一次、详情不显示参数、取消时零请求、确认后只加载一次。

## 原生窗口验证

固定版本 MyGo 的 Windows 后端用所有者窗口创建子窗口，`Modal: true` 时通过 `EnableWindow` 禁用所有者；关闭模态窗口会重新启用所有者并把激活还给所有者，所有者销毁时其子窗口也关闭。2026-12-27 用 `go tool mygo build -skip-installer .` 的发布入口在隔离的临时 `APPDATA` / `LOCALAPPDATA` 目录中验证：仅含合成账户配置、不保存真实凭证。

- 点击主窗口侧栏底部的「设置」打开独立 `Mailvell 设置` 窗口，点击「邮箱」标题右侧的账号管理图标打开独立 `Mailvell 账号管理` 窗口，两者的 `owner` 均为主窗口且主窗口保持 `enabled=true`；再次选择同一项仍只有一个对应窗口并回到前台。
- macOS 所有窗口使用系统原生标题栏。Windows 设置窗口和账号管理窗口均为无边框窗口，顶部 36 DIP 标题栏包含统一应用图标、窗口标题及最小化、关闭按钮，不显示「完成」按钮或内容区重复标题；真实鼠标点击两个窗口的关闭按钮可分别关闭对应窗口且不影响主窗口。
- 在账号管理窗口点击「添加邮箱」只在左侧增加草稿并在右侧显示编辑表单，不创建新窗口；展开或填写服务器、切换快速与手动模式同样不创建窗口。添加或编辑发件身份只在右侧切换为身份编辑页，不创建新窗口或模态对话框；保存或取消后回到账号详情，账号管理窗口与主窗口保持可用。
- 主窗口「写邮件」创建无所有者、非模态的独立顶层写信窗口，主窗口保持可用；主窗口、设置窗口、账号管理窗口和写信窗口同时存在时都可用，关闭任一辅助窗口不会关闭其他窗口。
- 当前界面不使用模态表单；MyGo 的子窗口所有权和 `Modal` 能力仍保留在窗口适配中，设置、账号管理和写信窗口都在主窗口保持可用的前提下打开。Windows 以外的平台按 MyGo 的 `Parent`/`Modal` 语义表现，本次未在 macOS/Linux 实机验证。未连接真实邮件服务器，也未在真实账户上执行快速验证、发送或真实凭证写入；这些路径由合成/回环测试覆盖。

## 交互回归

使用合成邮件和 MyGo 无头测试，覆盖空账户、多账户、长主题、键盘导航和浅色、深色界面。检查 Untracked 和 StaticEffects。原生阅读器冒烟测试还检查深色文字、白底表格、按钮保色、单封配色还原和超长表格回退，并记录表格就绪耗时。

| 场景 | 范围 | 主要验收场景 |
| --- | --- | --- |
| 主界面 | 三栏比例、导航层级、中文目录名、两行邮件列表、单行阅读工具栏 | 在 1080×700 和 1280×820 下完成选信、回复、移动和归档。窄窗口无控件遮挡，缓存目录首帧可见 |
| 操作与反馈 | 图标、右键菜单、分栏拖动、账户展开、未读数和状态提示；离线操作队列 | 右击未选中邮件时目标正确，重启恢复栏宽，断网时标记和移动立即生效、恢复后按序补做，归档或移动失败仍有明确提示 |
| 设置与账号管理 | 独立设置窗口、独立账号管理窗口、账号与发件身份内联编辑、草稿和身份管理 | 有两个邮箱时，设置与账号管理各自打开和聚焦复用；从指定邮箱进入账号管理并内联编辑保存，添加邮箱直接生成左侧草稿并在右侧完成；新增或编辑身份仅归属该邮箱，均在右侧完成，保存或取消后回到账号详情，失败保留输入并在编辑页说明原因 |
| 写信 | 独立写信/回复/转发窗口、关闭保护、发送快捷键、草稿自动保存与恢复 | 跨账户查信不改变草稿身份，主窗口切换邮件/文件夹/搜索不影响写作；未发送内容关闭前有确认，发送中不能关闭且重复按键只提交一次；重启后恢复内容与附件，回复草稿保留原线程，缺失账户或身份时提示重选，放弃或成功发送后删除、失败保留 |
| 阅读偏好 | 缓存摘要、附件标记、列表密度、字体和主题偏好 | 切换密度保留选中邮件和滚动位置，生成预览不触发额外下载或已读变更 |
| 每账户缓存设置 | 「存储与缓存」、每账户自动离线范围与正文缓存上限、用量显示与后台保存清理 | 页面显示各账户当前范围、上限和用量；修改后立即保存，重启保留；关闭自动离线后同步不预取但打开仍缓存正文；调低上限后该账户超限正文立即回收且用量更新，另一账户正文不受影响；保存或用量读取失败有中文提示；缓存不可用时仍可保存设置 |

[构建与隔离启动](building.md)
