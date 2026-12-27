# 应用架构与测试

## MVP 阶段的数据约定

允许直接重建配置、缓存和数据库。开发时只维护当前数据结构，不编写旧版兼容分支、升级程序或迁移测试。测试覆盖空目录初始化、当前版本重启、写入失败和恢复。出现不匹配的数据格式时，可以换用新的本地数据目录或重新配置；本地开发中也应直接在应用关闭后备份并修改本机数据库，使其结构立即与当前代码一致，无需修改服务器上的邮件，也不要求用户手工修库。

## 功能与交互参考

功能设计与实现可以参考 Thunderbird、Foxmail、Gmail、Outlook、Mailspring、Apple Mail 等优秀和流行的邮件客户端，借鉴其信息架构、交互流程和工程实践。结合 Mailvell 的多邮箱、独立发件身份、离线阅读、MyGo 原生控件和中文界面进行取舍，不照搬视觉。

## 账户与发件身份

每个 `Account` 同时保存 `Incoming` 和 `Outgoing`。快速设置使用同一授权码分别验证和保存 IMAP、SMTP 凭证。手动设置可以分别指定两组主机、端口、登录名、TLS 模式和密码。账户保存把两个新凭证和配置作为一次操作处理，失败时回滚已写入的新凭证。

`Account.DefaultSender()` 在发信时提供账户自身的 SMTP 信息。配置中的 `Identities` 只保存额外身份。写新邮件和转发默认使用当前账户，回复优先匹配原信收件人、抄送人中的地址。同地址优先账户默认设置。只在当前账户的发件人之间切换，额外身份没有独立收件箱。

## 代码入口

| 模块 | 职责 |
| --- | --- |
| `main.go` | 应用启动、MyGo 状态、异步交互调度、本地文件夹视图、选中和退出前草稿冲刷 |
| `sync.go` | 每账户后台同步协调器：请求合并、缓存优先发布、独立新鲜度、IDLE/轮询、退避重连和文件夹列表周期 |
| `search.go` | 本地全文搜索的异步查询、过期结果丢弃、搜索结果与选中/阅读状态衔接 |
| `queue.go` | 离线操作的乐观更新、后台重放、账户冲突和失败状态 |
| `view.go` | 窗口布局、快捷键、选信和归档重试 |
| `windowbar.go`、`border_windows.go` | 无边框窗口的拖动区、窗口控制按钮和 Windows 细边线处理 |
| `inbox.go`、`reader.go` | 账户导航、目录显示名、虚拟列表、阅读区与操作菜单 |
| `settings.go` | 设置页的账户分类、账户详情、「阅读与外观」「存储与缓存」入口与发件身份管理 |
| `cache_settings.go` | 每账户缓存设置的异步保存与用量读取、限额应用、清理触发与「存储与缓存」页面 |
| `compose.go` | 独立写信窗口、阅读区内嵌回复、自动保存触发、放弃确认与发送 |
| `drafts.go` | 草稿身份指纹、后台串行读写队列、启动恢复和缺失身份提示 |
| `layout.go` | 启动时读取栏宽、列表密度、字号和主题偏好，主事件循环退出后保存 |
| `setup.go`、`forms.go` | 快速添加、手动配置和发件身份表单 |
| `prefetch.go` | 后台只读预取、取消登记和预览元数据回填（使用同步协调器的只读会话） |
| `internal/mailcore` | 配置、系统凭证、服务商预设、IMAP（显式已读与移动）、SMTP 和 MIME |
| `internal/mailcache` | SQLite 初始化、摘要、Zstd 文件、去重、淘汰、已发送待办、离线操作队列和本地草稿 |
| `internal/imapmock` | 仅测试使用的可观察合成 IMAP 服务器（不进入应用运行路径） |

### 启动和同步

`main` 加载配置，通过 `mailcache.OpenCurrent` 打开本地库，在创建窗口前读取各账户已缓存的目录并恢复待归档任务。`app.start` 构建原生 UI，通过窗口上下文的 `Post` 在构建完成后启动 `syncCoordinator`（为每个已配置账户建立独立后台工作协程并排入 INBOX 刷新），同时打开当前文件夹并唤醒队列重放；启动时先读取队列数量显示待同步状态。切换文件夹时 `openNow` 立即复制内存中的文件夹快照；首次在当前窗口打开时仅异步读取 SQLite，不等待网络。fresh 文件夹切换不会唤醒 IMAP 请求；陈旧文件夹由后台协调器合并刷新。已有网络缓存时错误不清空列表。

### IMAP 增量同步与后台调度

`mailcore.Session` 持有一个账户的只读持久连接；`Folders`、`ListPage`、`Sync` 和 `Prefetch` 都复用它，分别使用 LIST、`EXAMINE` 和 `BODY.PEEK`，避免按文件夹、UID 标记或预取重复 TLS/LOGIN。`syncCoordinator` 为每个账户启动一个工作协程，按请求序号合并同一文件夹的刷新；运行期间到达的非强制刷新被当前 pass 覆盖，手动刷新会保留一次后续强制 pass。文件夹消息新鲜度（默认 3 分钟）与文件夹列表元数据周期（默认 15 分钟）分开；手动刷新（按钮或 Ctrl+R）绕过消息新鲜度并强制刷新文件夹列表。当前 UI 选择与轮询/IDLE 目标无关，切换文件夹不会取消工作协程中的同步。

`folder_sync` 按账户 scope 与文件夹保存 UIDVALIDITY、UIDNEXT、HIGHESTMODSEQ。`Cache.State` 返回这些基线及全部已缓存 UID；空文件夹若已记录 UIDVALIDITY 也是可增量同步的状态。服务器声明 CONDSTORE 且 `EXAMINE` 返回非零 HIGHESTMODSEQ 时：

- UIDNEXT 与 HIGHESTMODSEQ 都和缓存一致时，直接复用缓存，不发 `UID FETCH` 或 `UID SEARCH`；
- 标记变化用 `UID FETCH ... (CHANGEDSINCE <modseq>)` 稀疏获取，并用独立的 `UID SEARCH` 对已缓存 UID 做存在性核对；稀疏结果不得当作删除；
- 高于已缓存最高 UID 的新邮件只在 UIDNEXT 表明可能存在时搜索并获取信封；
- UIDVALIDITY 变化或新邮件超过一页时，`Sync` 在已选中的只读会话内返回完整最新页，工作协程用 `StorePage` 原子替换；不再重复 `EXAMINE`；
- `ApplySync` 只有在所有命令成功后才把消息变更和新的 UIDNEXT/HIGHESTMODSEQ 在同一 SQLite 事务提交。任何失败都保留旧基线，下一次从旧基线重试。采用 `EXAMINE` 时观察到的 HIGHESTMODSEQ 快照，而不是同步结束时的更高值，因此并发新增会在下一轮再次核对。

`go-imap/v2@v2.0.0-beta.10` 的 `SelectOptions` 只有 `ReadOnly` 与 `CondStore`，没有 QRESYNC 选择参数或 VANISHED 响应 API；能力常量 `QRESYNC` 仅用于测试服务器声明，客户端不启用 QRESYNC、不解析也不伪造 VANISHED，删除始终由 UID 核对。未声明 CONDSTORE、返回 `NOMODSEQ`、HIGHESTMODSEQ 为零或缺失，或服务器不再声明 CONDSTORE 时，`Sync` 回退为拉取所有已缓存 UID 的 FLAGS 并搜索新 UID，同时把基线 HIGHESTMODSEQ 清零；下一次仍走完整标记核对。

服务器声明 IDLE 且实际命令成功时，每个账户的工作协程在已成功同步 INBOX 后进入 IDLE 等待 EXISTS、EXPUNGE 或 FETCH 事件，必要时重新 `EXAMINE` INBOX；事件触发一次强制 INBOX 增量同步。IDLE 仅监听每个账户的 INBOX，其他文件夹由已打开文件夹的新鲜度定时器或进入时的 stale 请求触发。没有 IDLE、服务器拒绝 IDLE 或 IDLE 断线时，工作协程改用定时轮询。会话创建、命令或 IDLE 失败会丢弃连接并记录该文件夹失败次数，按从 5 秒起、最高 5 分钟封顶的指数退避重连；手动刷新绕过退避。后台结果只会更新当前仍匹配的账户 scope 与文件夹，过期结果通过 UI 侧 scope 校验丢弃；非当前文件夹的结果只更新内存快照缓存，不改变选中文件夹或状态栏。

`sync.go` 的 `loadLocalFolder` 读取 SQLite 时持有独立的 `folderRevision` 令牌，不把本地读取排在后台网络同步的 `queueMu` 后面；工作协程发布或文件夹切换一旦推进 revision，迟到的本地读取结果就会被丢弃。`syncFolder` 在 `queueMu` 内先重放离线队列，再执行远端增量并 `ReapplyQueue`，因此同步期间入队的已读/移动意图不会被服务器旧标记覆盖；队列 worker 随后按顺序写回服务器。

主窗口创建后，`restoreDrafts` 在后台读取 `drafts` 表，通过窗口上下文 `Post` 回 UI，再经 `openComposer` 逐份恢复为独立写信窗口；恢复不会触发 SMTP。写信窗口和阅读区内嵌回复用 `ui.Watch` 收集字段与附件变化，通过窗口 `Context.After` 做 800 毫秒防抖，`ui.Tester.Advance` 可直接推进该时钟。触发后在 UI 线程生成快照（附件字节只复制切片，不再原地修改）并交应用级单工作协程串行执行保存或删除，完成后通过窗口 `Post` 回 UI；已完成或关闭的窗口丢弃过期结果。保存期间继续编辑会记录新版本，旧快照完成后不会覆盖新内容；发送成功或确认放弃时取消待触发计时器，并把删除排在同一队列中已入队的保存之后，避免迟到保存复活草稿。`stopDrafts` 在退出时冲刷仍打开的草稿并等待队列排空后再关闭数据库。

草稿的账户和发件身份指纹由 `drafts.go` 计算并保存在 `drafts` 表。恢复时若账户、发件身份被删除或被修改，窗口保留正文与附件，不自动选中任何发件人，显示明确中文提示；原账户删除但仍有其他账户时列出其余账户的发件身份供重新选择。草稿只保存到本地 SQLite，不执行 IMAP Drafts 的 APPEND、删除或读取。

离线操作的入队事务同时写入 `operations` 并乐观更新本地摘要（已读目标）或删除源文件夹中的邮件（移动）；界面随后应用同一结果，再异步交给后台队列。`queue.go` 按 `seq` 顺序重放，读取或写入缓存和服务器同步共用同一把互斥锁。同步在刷新远程列表前先重放队列；远程写入缓存后再调用 `ReapplyQueue` 恢复尚未完成或失败的乐观状态，并从缓存重读页面，避免旧服务器标记或已移动邮件覆盖本地结果。同一邮件的前序操作永久失败时，后续操作也会标记为未完成并暂停。账户被删除、服务器/端口/登录名改变（scope 不一致）、UIDVALIDITY 变化、源或目标文件夹不存在，以及服务器明确拒绝的永久错误，都会写入中文原因并将该项标记为失败，自动重放会跳过它；网络、超时等临时错误保留原顺序等待下次启动、打开账户、同步、刷新或「重试」。源 UID 已不在文件夹（例如服务器在超时前已完成移动）按已完成处理，已读操作写入明确的已读目标而不是取反。

列表搜索由 `searchChanged` 在 UI 线程生成递增序号并取账户、文件夹和已加载页快照，随后在后台通过 `Cache.Search` 只读 SQLite；查询会随下一次输入、切换文件夹或关闭窗口取消，结果经窗口上下文 `Post` 返回，只有序号和账户 scope、文件夹都匹配才会写入 `search` 信号。搜索结果保存在独立的 `search` 视图，不修改 `box.Items`，因此清空查询无需重新加载即可恢复已加载页、列表滚动（搜索使用独立滚动状态）、选中邮件和阅读正文。跨页命中通过 `locate` 解析：标记、移动、归档、删除和回复都从已加载页或当前结果中取目标，仍走原有离线队列、草稿确认和乐观更新；结果上的移动或删除会同步从结果列表移除并调整计数。打开未读命中时，正文已缓存则本地读取并只把标已读写入离线队列，否则沿用按需下载及失败提示。`publish` 会把仍在新加载页中的结果更新为最新摘要，并以「已加载页或当前结果」判断选中邮件和内嵌回复是否仍存在，原邮件不在当前结果时的回复仍按原逻辑转为独立写信窗口。缓存不可用或查询失败时退化为过滤已加载摘要，并在界面注明范围与错误原因。

`runProgress` 为交互请求分配序号，用于读取正文、写操作、表单和队列重试等交互任务；切换目标会取消旧交互请求，过期回调无法覆盖新视图。文件夹同步与预取不在交互任务中运行，因此导航不会取消它们。发送等需要等待服务器的写操作进行时锁定入口；标记已读、移动、归档和删除只做短暂的本地入队，随后释放入口并立即显示乐观结果。后台预取由同步工作协程在成功刷新后使用同一只读会话执行，只发送 EXAMINE 和 BODY.PEEK；取消登记在设置变更或窗口关闭时触发，切换文件夹不会取消。完成后按消息键更新本地可用标记，并从数据库回填正文摘要与附件标记。

### 每账户缓存设置

`main` 打开本地库后，`applyCacheLimits` 把账户配置中的正文缓存上限按缓存范围（账户 ID、收件主机、端口和登录名生成的 scope）写入 `Cache`，并在创建窗口前调用 `Trim` 清理超限与孤立对象。`prefetch.go` 每次后台批次都从当前配置按账户读取自动离线范围，0 表示关闭且不启动预取；范围或账户设置改变会取消所有账户正在运行的批次，并用代数令牌阻止取消后启动迟到的批次。切换文件夹不取消批次。关闭自动离线只停止后台预取，手动打开邮件仍走 `Client.Read` 后 `PutBody` 按需缓存。账户配置缺失新字段时，`Account.OfflineWindow()` 和 `Account.CacheLimitBytes()` 返回 90 天和 5 GiB；显式关闭保存为指针指向 0，与缺失字段不同。

「设置」→「存储与缓存」的每次修改由 `cache_settings.go` 排队，后台逐账户调用 `Store.PutAccount(cfg, item, "", "")`，只改 `OfflineDays` 和 `CacheLimit`，空密码在服务器、地址和登录名未变时沿用凭证，不写入凭证存储。保存成功后经窗口 `Post` 更新配置与磁盘限额，调用 `Trim`，重新读取该账户用量，并把淘汰后的正文可用标记合并回当前列表与窗口状态；保存失败会回退选项并显示原因。保存期间的再次修改会在当前保存完成后继续执行，较早结果不会覆盖较新选择。编辑账户、身份和添加邮箱的既有流程继续使用同一配置信号，编辑邮箱表单从当前账户复制目标，因此保留缓存字段。

用量读取在后台用 `Cache.Usage` 按账户引用的不同 `objects.hash` 求和，每次刷新递增序号并取消上一次读取；`Post` 回 UI 时同时校验序号和账户仍存在，丢弃已删除账户或过期请求的结果。保存、用量读取和清理都不在 UI 线程执行，缓存不可用时仍可显示、保存设置，并显示「用量不可读」或「已保存，但清理缓存失败」等含原因的中文状态。`Untracked` 和 `StaticEffects` 在 headless 测试中为空：页面不使用读取不到信号的静态 `Effect`，刷新由进入页面的操作触发。

`mailcache` 为每账户独立计量：`Usage` 统计该账户引用的不同正文对象压缩大小，共享对象在每个引用账户中各计一次；`trim` 在单个事务中先删除无引用的孤立对象，再逐账户按上限和 `objects.touched`（打开或写入正文时更新）淘汰最久未打开的对象，并通过 `UPDATE messages SET hash=NULL WHERE scope=? AND hash=?` 只解除该账户的引用。只有没有任何消息再引用该对象时才删除 `objects` 行，事务提交后再删除对应文件。`SetCacheLimits`/`SetCacheLimit` 只更新内存中的 scope→上限映射，非正上限回退为 5 GiB，`Trim` 持有现有正文互斥锁，`PutBody` 写入后调用同一清理逻辑。`mailcore` 的 `OfflineOptions`/`CacheLimitOptions` 和 `ValidOfflineDays`/`ValidCacheLimit` 约束设置档位，`PutAccount` 拒绝自动离线范围或缓存上限的非法值；数据库结构版本为 `user_version=6`（新增 `folder_sync`），不兼容旧库保留原文件并另建 `cache-v6`。

### 读取和发送

命中正文缓存时先校验、解压，通过 `mailcore.DecodeMessage` 解析正文和附件。未命中时从 IMAP 下载并缓存原始字节。`Client.Read` 只以 EXAMINE 和 BODY.PEEK 读取正文，不修改已读状态；正文成功展示后由离线队列入队标为已读，缓存正文离线打开走同一路径。HTML 通过 tokenizer 转为文字，不加载远程内容。网易预设在已验证的 TLS 连接上先完成 ID 交换，再由 IMAP 库登录。

发件身份的 `AccountID` 指定归档邮箱，SMTP 凭证独立。界面先调用 `Deliver`，再写入待办、执行 `ArchiveSent`。手动重试调用 `SaveSent`，只处理归档。发送前会把当前草稿最新内容排入本地保存队列；发送成功或确认放弃后排队删除对应本地草稿，发送失败则保留。存储结构、草稿字段与故障边界见 [本地存储](storage.md)。

## 验证命令

直接在主仓库的 `master` 分支开发，无需额外的 worktree。在 Windows PowerShell 中从仓库根目录运行以下命令，使用 Go 1.27.3 和项目固定的 MyGo 工具。

```powershell
$env:CGO_ENABLED = '0'
go test -count=1 ./...
go vet ./...
go tool mygo vet .
go tool mygo build -skip-installer .
git diff --check
```

- `go test -run TestInboxThroughView -count=1 .` 使用本地 TLS IMAP 和 MyGo Tester，检查预取未改已读、打开正文、移动、关闭服务器、重启及离线读取。
- `go test -run 'TestOfflineQueue|TestQueue' -count=1 .` 使用可切换的本地回环代理和 MyGo Tester，检查离线标记、移动、归档、删除的即时界面与缓存更新，重启和恢复网络后的顺序重放，以及永久冲突的中文原因与放弃处理。
- `go test -run TestDraft -count=1 .` 使用 MyGo Tester 和同一临时缓存重建应用，检查写信窗口与内嵌回复自动保存、重启后内容与附件恢复、恢复草稿的放弃确认与删除、发送成功删除、失败保留并可恢复、缺失或修改账户/发件身份的中文提示与重新选择，并检查 `Untracked` 和 `StaticEffects` 为空。
- `go test -run TestSearch -count=1 .` 使用 MyGo Tester 和临时缓存，检查输入后异步出现跨页旧命中、中文与正文搜索、缓存不可用/查询失败降级、截断总匹配数、离线打开并标已读入队、清空查询恢复列表与选中和滚动、连续输入丢弃旧结果、切换文件夹取消旧结果，以及在结果上标记已读/未读、移动、归档、删除和草稿确认都走离线队列并更新显示；同时检查搜索不发起网络请求、不改变已读状态、不下载未缓存正文（打开时按需读取并提示失败），并验证 `Untracked` 和 `StaticEffects` 为空。
- `go test -run TestCacheSettings -count=1 .` 使用 MyGo Tester、临时配置与临时缓存，检查「存储与缓存」显示每账户的自动离线范围、上限和用量；修改后立即写入临时 `mailboxes.json`，重建应用后仍保留；缺失字段显示 90 天和 5 GiB；关闭自动离线后同步不再后台预取，但手动打开仍缓存正文；把上限调低后该账户超限正文立即回收、用量文本更新、另一账户正文不受影响；保存失败、用量读取失败和缓存不可用时的中文提示与回退；编辑邮箱表单保留缓存字段；并检查 `Untracked` 和 `StaticEffects` 为空。
- `go test -run 'TestRapidFolderSwitch|TestSyncNavigation|TestSyncServerFailure|TestCondStoreUIDValidity|TestNOModSeqFallback|TestPollingFallback|TestFolderRefreshCoalesces|TestLoadMorePages' -count=1 .` 使用合成 `imapmock` 服务器和 MyGo Tester，检查重复切换已缓存且 fresh 的文件夹立即显示且不重复 LOGIN/LIST/EXAMINE、同步和预取共用一个只读会话、IDLE 事件驱动后台同步不切换当前视图、导航不取消进行中的同步且队列乐观状态能在远程旧标记覆盖后恢复、服务器断开后的退避与重连、CONDSTORE 增量与 UIDVALIDITY 单次 `EXAMINE` 全量替换、NOMODSEQ 和无 IDLE 的轮询降级、进行中刷新请求的合并，以及「加载更早邮件」分页。
- `go test -count=1 ./internal/mailcache` 检查数据库重开、账户隔离、UID 回收、原信校验、附件、分页、待归档副本、离线操作队列、本地草稿的保存、顺序、更新、删除、附件字节往返与损坏报告，全文搜索的主题/发件人/收件人/抄送/正文匹配、中文与大小写、`%` `_` `\` 字面匹配、跨页旧命中、结果顺序与上限、正文淘汰后仍可搜索和摘要/标记更新不清除搜索文本，每账户独立配额、按访问时间淘汰、共享对象每账户计量一次、只解除超限账户引用、最后一个引用消失后删除对象与文件、清理孤立对象、非法/零/负上限回退默认值，以及 `folder_sync` 基线持久化、失败合并不更新基线、空文件夹增量状态和旧版库原样保留。
- `go test -count=1 ./internal/mailcore` 检查本地 TLS/STARTTLS、认证、MIME、凭证回滚、投递结果，显式已读目标、移动幂等和永久冲突，每账户缓存字段的 JSON 往返、旧配置缺省值、显式关闭、非法值校验和保存缓存设置不写入凭证或改动收发服务器；合成 IMAP 用例还覆盖 CONDSTORE 的 UIDNEXT/HIGHESTMODSEQ 无变更快路径、稀疏 CHANGEDSINCE 标记不当作删除、UID 搜索核对删除、新 UID、UIDVALIDITY/超页全量回退、失败不推进基线、无 CONDSTORE/NOMODSEQ/零 HIGHESTMODSEQ 降级、QRESYNC 能力不伪造命令、IDLE 事件与 `BODY.PEEK` 只读预取。
- 需查看合成截图时，先创建 `build` 目录，在当前会话设置 `$env:MAILVELL_RENDER='1'`，然后运行 `go test -count=1 -run 'TestView|TestMailbox|TestQuickSetupDuplicate' .`。
- 竞态检测需配置可用的 C 编译器，并在独立会话启用 CGO 后执行 `go test -race ./...`。

### 隔离启动

以下命令仅改变子进程的环境。在已有真实配置的电脑上验证发布入口时，避免普通启动自动登录已有账户。关闭测试窗口后可用同一目录重新启动检查持久化。该方法不隔离 Windows 凭据管理器，真实凭证测试需另外授权。

```powershell
$dir = New-Item -ItemType Directory -Path ("build/session-" + [guid]::NewGuid().ToString("N"))
Start-Process -FilePath (Resolve-Path build/windows-amd64/Mailvell.exe) -Environment @{
    APPDATA = $dir.FullName
    LOCALAPPDATA = $dir.FullName
}
```

## 后续工作

界面调整按[交互与布局设计草案](interaction.md)分阶段推进，五个阶段均已完成。离线操作队列覆盖当前账户当前文件夹内已缓存/已加载邮件的标记、移动、归档和删除；本地草稿恢复覆盖自动保存、启动恢复、内嵌回复独立恢复和缺失身份提示，只写本地 SQLite，不写服务器草稿箱；正文全文搜索覆盖当前文件夹的全部已缓存摘要与已缓存正文纯文本（最多显示 200 封，降级时仅搜索已加载摘要）；每账户缓存设置支持每账户独立的自动离线范围（关闭、7、30、90、180、365 天，默认 90 天）和正文缓存上限（64 MiB、512 MiB、1 GiB、2 GiB、5 GiB、10 GiB），按账户计量与淘汰，共享去重对象在仍有其他账户引用时保留，页面显示用量并在后台保存。后台同步已实现每账户只读会话复用、CONDSTORE 增量与安全回退、INBOX IDLE 事件驱动、已打开文件夹的新鲜度轮询、指数退避和文件夹列表独立周期；**尚未实现** QRESYNC/VANISHED、所有文件夹的实时推送、全历史后台同步、跨文件夹搜索、独立全文索引、更多缓存档位或全局总量上限、配置与缓存导出备份。后续可选方向包括在库提供真实 QRESYNC API 后接入 VANISHED、扩展多文件夹事件订阅、跨文件夹搜索与独立全文索引、全历史后台同步、更多缓存档位或全局总量上限、配置与缓存导出备份等。

下一阶段的新增功能已单独整理为[后续功能路线图](roadmap.md)，包含实施优先级、依赖、边界与验收；尚未实施，不影响上述完成状态。
