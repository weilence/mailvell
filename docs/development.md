# 应用架构与测试

## 技术选型与长期维护

这套原则适用于所有功能和基础设施，包括交互、渲染、协议、存储和测试。

1. 先描述用户要完成的任务、可观察的验收标准，以及隐私、离线使用和平台支持等约束。即使从头设计，也应能解释为什么选择这个方案。
2. 查阅相关官方文档、成熟开源实现和社区实践。区分可观察的产品行为、源码能证实的实现和待验证的推断。对影响选型的未知项，用小型原型或针对性测试验证。
3. 用相同标准比较方案，权衡使用体验、安全性、可靠性、性能、可访问性、可测试性和长期维护成本。在满足需求的方案中，优先选择职责清晰、依赖少、容易验证的实现。
4. 分开考虑目标架构和实施顺序。保留合适的现有能力，必要时替换设计。分步交付时说明临时措施的局限和移除条件。重大决策在相关文档中记录选择理由、主要代价和验证结果。

## MVP 阶段的数据约定

允许直接重建配置、缓存和数据库。开发时只维护当前数据结构，不编写旧版兼容分支、升级程序或迁移测试。测试覆盖空目录初始化、当前版本重启、写入失败和恢复。出现不匹配的数据格式时，可以换用新的本地数据目录或重新配置；本地开发中也应直接在应用关闭后备份并修改本机数据库，使其结构立即与当前代码一致，无需修改服务器上的邮件，也不要求用户手工修库。

## 功能与交互参考

功能设计与实现可以参考 Thunderbird、Foxmail、Gmail、Outlook、Mailspring、Apple Mail 等优秀和流行的邮件客户端，借鉴其信息架构、交互流程和工程实践。结合 Mailvell 的多邮箱、独立发件身份、离线阅读、MyGo 原生控件和中文界面进行取舍，不照搬视觉。

## 邮箱后端

`internal/mailcore/backend.go` 中的 `Account.Protocol()` 选择协议，`Client.Backend(account)` 返回绑定账户的实现。OAuth 的 `Grant.Provider` 标识服务商，`Grant.Protocol` 绑定本次授权的协议。Google 默认使用 Gmail API，也支持 IMAP 与 SMTP。应用密码和 Microsoft OAuth 使用 IMAP 与 SMTP。新增协议时同步实现服务商支持检查、授权范围、目标服务器校验和后端。不要通过邮箱域名判断令牌用途，Workspace 可以使用自定义域名。

- `Backend` 处理原信、标记、移动、默认提交和归档。独立发件身份单独提交 SMTP，随后由所属邮箱归档。所有发送路径均禁止因归档失败重发。
- `internal/mailcore/hierarchy.go` 把协议目录转换为统一的 `Folder` 列表。`Name` 是稳定的目录键（IMAP 原始路径或 Gmail 标签 ID），`ParentID` 指向父目录键，`Display` 表示当前层名称，`Role` 表示特殊用途。IMAP 按每条 LIST 的分隔符解析，NIL 表示完整字面名称。Gmail API 按标签全名关联父标签 ID。缺失父目录时补充不可选择的分组。未来有直接父 ID 的后端可直接填充 `ParentID`。
- 侧栏依照父子关系展示目录，移动菜单和标签菜单显示完整层级路径。不可选择的容器只负责展开，不能作为移动目标。默认系统目录优先，其余同级目录按名称排序。侧栏拖拽仅修改本地同级顺序，不改变远端目录或父子关系。目录切换、离线队列和同步均使用原始目录键。
- `MailboxSession` 处理目录、分页、同步、批量读取和预取。调度器通过 `IdleSession` 和 `StatusSession` 使用 IMAP 的可选能力。Gmail API 每个账户只定时检查一条[邮件历史](https://developers.google.com/workspace/gmail/api/guides/sync)，以当前选中标签或收件箱触发。首次打开标签和翻页时按标签 ID 查询列表，复用已同步的摘要，按邮件 ID 更新所有关联视图，用 `threadId` 对当前列表中的邮件分组。回复草稿保留原生会话 ID。
- [Gmail IMAP 扩展](https://developers.google.com/workspace/gmail/imap/imap-extensions)按能力和 SPECIAL-USE 识别。go-imap/v2 当前没有自定义 FETCH 字段接口，扩展读取使用单独的 go-imap v1 连接，普通目录、头部、正文、IDLE 和写操作仍用 v2。普通标签共用「所有邮件」的轮询，垃圾邮件和废纸篓按来源单独检查。没有 Gmail API 的历史游标，每轮检查已缓存 UID 的轻量标志和标签，只为新邮件拉取头部，稀疏标签通过 UID SEARCH X-GM-LABELS 补齐。
- 侧栏按目录显示未读邮件数，零封或未知时不显示。目录树右侧与邮件列表、阅读区共用滚动条预留宽度，长目录名优先截断，保留未读数字。IMAP 优先读取 LIST-STATUS 返回的 UNSEEN，缺失时后台分批查询 STATUS。Gmail API 使用 labels.get 的 messagesUnread，「所有邮件」按 UNREAD 过滤并分页统计 ID，排除垃圾邮件与废纸篓。计数按邮件计算，不累加子目录。已读、移动和标签操作同步调整涉及的各个目录。仅在目录邮件已全部加载时才用列表重新计算总数。
- `LabelEditor` 和 `RemoteSearcher` 分别提供标签修改和主动在线搜索。Gmail API 账户的右键菜单支持添加或移除标签。归档移除 INBOX，移至废纸篓调用 trash。默认发信使用 messages.send，密送写入提交给 Gmail 的 MIME。独立身份通过 messages.insert 保存副本，留空时在「所有邮件」中查找，或指定自定义标签。[Google 系统标签规则](https://developers.google.com/workspace/gmail/api/guides/labels)由服务商决定是否自动加上 SENT。
- 新增 Microsoft Graph 时实现相同后端和会话接口，并为 Graph 注册独立的令牌范围与缓存作用域。分页和增量游标是不透明字符串。Graph 尚未实现，不能把现有 Exchange 凭证发给 Graph。
- `go test -count=1 ./tests/integration/gmail` 在内存中截获 HTTP 请求，以合成响应和临时 SQLite 验证同步、重启、发信和离线重放。无需真实账号。

## 账户与发件身份

快速设置在本机按邮箱域名匹配网易 163、126、yeah.net、QQ 邮箱、Gmail、Outlook.com、Hotmail、Live、MSN、iCloud 和 Yahoo Mail。其他邮箱可手动配置。密码模式使用 IMAP LOGIN 和加密连接上的 SMTP AUTH PLAIN / LOGIN。Google、Outlook.com 和 Microsoft 365 支持[浏览器授权](oauth.md)。Gmail API 验证邮箱主地址，IMAP 验证只读打开收件箱，均不发送测试邮件。

Gmail 密码预设和新 OAuth 账号默认由服务商保存已发送副本，其他预设默认通过关联邮箱的 IMAP 追加副本。编码后的整封邮件上限为 25 MiB，附件合计上限为 18 MiB。SMTP 接受邮件不保证最终送达。若发送结果未知，请先核实再决定是否重发。若仅保存副本失败，请使用「仅重试归档」，详见[归档与备份](storage.md#归档与备份)。

IMAP 账户同时保存 `Incoming` 和 `Outgoing`。Gmail API 账户使用固定 API 地址，两组服务器字段为空。OAuth 账号的默认收发共用一个 Grant，重新授权时重建同步工作协程。同协议保留缓存范围，跨协议切换先检查待办，再验证新授权并更换凭证，切换成功后从收件箱重新同步。密码快速设置使用同一授权码分别验证和保存 IMAP、SMTP 凭证。手动设置可以分别指定两组主机、端口、登录名、TLS 模式和密码。账户保存把两个新凭证和配置作为一次操作处理，失败时回滚已写入的新凭证。

`Account.DefaultSender()` 在发信时提供账户默认的发送身份。配置中的 `Identities` 只保存额外身份。写新邮件和转发默认使用当前账户，回复优先匹配原信收件人、抄送人中的地址。同地址优先账户默认设置。只在当前账户的发件人之间切换，额外身份没有独立收件箱。

## 原生窗口、设置与对话框

主窗口只承担文件夹导航、邮件列表、阅读和搜索。MyGo 的 `WindowOptions.Parent`、`Modal`、`OnClose`、`OnClosed` 和 `Window.Focus/Close` 由 `internal/app/windows.go` 封装成 `nativeWindow`；生产实现直接包装 `*mygo.Window`，测试用同生命周期接口记录所有者、模态选项、焦点和关闭事件。`internal/app` 只保存窗口句柄与展示状态，不把应用对象交给 `internal/ui`。

- **设置与账号管理**：主窗口侧栏底部固定显示「设置」，「邮箱」标题右侧固定显示账号管理图标。「设置」首次创建独立非模态通用设置窗口，`Parent` 为主窗口，只包含「阅读与外观」「存储与缓存」「同步与自动保存」三个分类，不包含邮箱账户列表；再次打开只调用 `Focus` 保留当前分类。账号管理图标首次创建独立的非模态账号管理窗口，`Parent` 同样为主窗口。再次打开只聚焦并保留当前账户。两个窗口均使用 `Frameless` 无边框模式，`createNativeWindow` 在创建后调用 `HideWindowBorder`；`auxiliaryWindowBar` 提供带统一应用图标、窗口标题「设置」或「账号管理」的拖动区域，以及最小化和关闭（`关闭窗口`）按钮，页面内容不再显示「完成」按钮或重复标题。`resources/icon.go` 用 `go:embed` 暴露 `resources/icon.png`，`internal/ui/app_icon.go` 将其解码一次供主窗口、设置/账号管理窗口和写信窗口标题栏共同使用；MyGo 构建发布版时也从同一文件生成 exe 图标。两个窗口各自管理打开状态和关闭，共享 `SettingsID`、分类信号、`CachePanels`、`SyncPanel` 和配置信号；主窗口的账户、文件夹、选中邮件、搜索查询/结果和列表/搜索滚动状态不受影响。缓存、同步与自动保存的立即应用行为保持不变。
- **添加邮箱**：账号管理窗口中的「添加邮箱」直接在左侧生成并选中一个未保存的「新邮箱」草稿（`State.NewAccountEditor` 与 `State.StartNewAccount`），不再打开独立对话框；首次无账户从主窗口「添加邮箱」时先打开账号管理窗口并选中同一草稿。右侧可通过浏览器授权调用 `Client.AuthorizeMailbox`，密码快速模式按邮箱地址匹配服务商、只读验证并调用 `mc.Store.AddPreset`；点击「手动设置」后预填预设服务器（如匹配）并编辑完整 IMAP/SMTP 表单，使用「保存并添加」调用 `PutAccount`。保存失败时草稿、全部输入和错误提示保留在右侧编辑器；成功后草稿从左侧移除并转为正式账号；已有邮箱的主窗口保持原账户、文件夹和选中邮件，只有首次空账户添加才在主窗口打开新账户。
- **账号内联编辑与独立发件身份**：账号管理窗口右侧使用 `AccountEditor` 信号保存每个账号的内联草稿与一个「新邮箱」草稿；切换左侧账号不丢失未保存编辑。保存账号时 `app.saveAccount` 从当前配置复制缓存字段与凭证引用，经 `PutAccount` 写入并更新配置；`applyAccountEdit` 在 scope 未变时只更新主窗口账户快照，scope 改变时清理该账户快照并重开当前文件夹。右侧服务器与发信选项默认折叠以保持简洁，保存失败时错误显示在编辑器顶部并保留全部输入。发件身份也在同一右侧区域编辑：`IdentityEditor` 按账户与身份 ID 保留草稿，每个账户另有一个新身份草稿，`State.ActiveIdentityEditor` 选择当前编辑页；账号详情、新邮箱草稿、身份列表与身份编辑页都在账号管理窗口内切换，不创建窗口。保存身份时 `app.saveIdentity` 以原身份 ID 和所属账户调用 `PutIdentity`，成功后更新配置并回到账号详情；失败时保留全部字段并在编辑页顶部显示原因。「取消」丢弃当前身份草稿，切换账号只暂时离开编辑页并保留草稿到本次运行结束。账号与身份保存都通过 `runForm` 和仍存活窗口上下文的 `postAcrossWindows` 提交一次结果，账户和身份的归属规则不变。
- **写信、回复、全部回复、转发和恢复草稿**：全部使用独立、非模态、无父窗口的 MyGo 写信窗口；回复和全部回复不再替换阅读区，阅读区保持只读，主窗口可同时切换账户、文件夹和邮件。多个写信窗口可同时存在，草稿各自持有原账户、发件身份、模式、In-Reply-To 和附件。关闭有改动的窗口走 `OnClose` 放弃确认；发送中拦截关闭和放弃，重复触发只提交一次；发送完成后才允许关闭并删除草稿。窗口的 `OnClosed` 与视图清理幂等移除 `composers` 记录；强制销毁仍先冲刷未发送改动再标记关闭，随后到达的发送结果通过主窗口上下文兜底处理且只执行一次，不触碰已销毁窗口的交互状态。添加附件的异步结果在窗口关闭后丢弃。

### Windows 原生窗口实测与边界

固定版本 MyGo 的 Windows 后端用所有者窗口创建子窗口，`Modal: true` 时通过 `EnableWindow` 禁用所有者；关闭模态窗口会重新启用所有者并把激活还给所有者，所有者销毁时其子窗口也关闭。2026-12-27 用 `go tool mygo build -skip-installer .` 的发布入口在隔离的临时 `APPDATA` / `LOCALAPPDATA` 目录中验证：仅含合成账户配置、不保存真实凭证。

- 点击主窗口侧栏底部的「设置」打开独立 `Mailvell 设置` 窗口，点击「邮箱」标题右侧的账号管理图标打开独立 `Mailvell 账号管理` 窗口，两者的 `owner` 均为主窗口且主窗口保持 `enabled=true`；再次选择同一项仍只有一个对应窗口并回到前台。
- macOS 所有窗口使用系统原生标题栏。Windows 设置窗口和账号管理窗口均为无边框窗口，顶部 36 DIP 标题栏包含统一应用图标、窗口标题及最小化、关闭按钮，不显示「完成」按钮或内容区重复标题；真实鼠标点击两个窗口的关闭按钮可分别关闭对应窗口且不影响主窗口。
- 在账号管理窗口点击「添加邮箱」只在左侧增加草稿并在右侧显示编辑表单，不创建新窗口；展开或填写服务器、切换快速与手动模式同样不创建窗口。添加或编辑发件身份只在右侧切换为身份编辑页，不创建新窗口或模态对话框；保存或取消后回到账号详情，账号管理窗口与主窗口保持可用。
- 主窗口「写邮件」创建无所有者、非模态的独立顶层写信窗口，主窗口保持可用；主窗口、设置窗口、账号管理窗口和写信窗口同时存在时都可用，关闭任一辅助窗口不会关闭其他窗口。
- 当前界面不使用模态表单；MyGo 的子窗口所有权和 `Modal` 能力仍保留在窗口适配中，设置、账号管理和写信窗口都在主窗口保持可用的前提下打开。Windows 以外的平台按 MyGo 的 `Parent`/`Modal` 语义表现，本次未在 macOS/Linux 实机验证。未连接真实邮件服务器，也未在真实账户上执行快速验证、发送或真实凭证写入；这些路径由合成/回环测试覆盖。

## 代码入口与包依赖

根目录只保留薄入口 `main.go`（以及 `mygo.json`、`go.mod`、构建资源），它只调用 `internal/app.Run()`；根目录不保留应用实现或测试。

```text
main.go
  └─ internal/app             组合根、生命周期、应用编排与跨层回调接线
       ├─ internal/ui         MyGo 原生窗口与视图状态
       ├─ internal/mailsync   同步 worker/协调器/策略/只读会话/IDLE/预取
       ├─ internal/outbox     离线操作重放、SMTP 接受后的待归档副本
       ├─ internal/drafts     草稿指纹、防抖编辑器、串行保存队列
       ├─ internal/mailcore   配置、凭证、IMAP/SMTP/MIME 协议
       └─ internal/mailcache  SQLite 索引、正文缓存、队列/草稿/待归档持久化
```

依赖规则：

- `internal/mailcore`、`internal/mailcache` 是协议与持久化基础层，不依赖 MyGo 或上层包。
- `internal/mailsync`、`internal/outbox`、`internal/drafts` 是纯 Go 后台层，不导入 MyGo、`internal/ui` 或 `internal/app`。同步通过 `mailsync.Event` 类型化事件发布结果，通过 `mailsync.Queue` 接口调用队列重放；发件归档由 outbox 自己维护待重试副本栈；草稿通过注入的 `Schedule`、`Post`、`Notify` 回调使用窗口时钟和线程，不直接读写 UI 信号。
- `internal/ui` 只依赖 MyGo、视图模型和协议类型，不导入 `internal/app`；界面通过 `ui.Actions` 类型化回调请求应用工作，不自行执行网络或数据库任务。
- `internal/app` 是唯一组合根：持有配置、应用状态、邮箱快照与 UI 信号，校验后台事件的账户 scope，经窗口 `Post` 回到 UI 线程，并连接同步、发件队列、草稿与持久化层。

| 包与文件 | 职责 |
| --- | --- |
| `main.go` | 仅调用 `internal/app.Run()` 的进程入口 |
| `internal/app/run.go` | 打开配置和本地库、恢复目录和待归档副本、创建主窗口、退出前停止后台工作并保存布局 |
| `internal/app/app.go`、`types.go` | `app` 与共享 UI 状态、异步交互调度（`run`/`runProgress`/`runForm`、跨窗口一次性结果投递）、服务装配与回调接线 |
| `internal/app/windows.go` | 原生窗口适配与所有者/焦点管理、独立设置与账号管理窗口的打开、聚焦、关闭与生命周期 |
| `internal/app/navigation.go`、`read.go`、`search.go`、`queue.go` | 文件夹打开与快照发布、本地/远程读信、缓存优先搜索、离线操作的乐观更新与队列交互 |
| `internal/app/sync_events.go` | 消费类型化同步事件、校验 scope、发布文件夹快照与预取元数据，读取本地页 |
| `internal/app/compose.go`、`drafts.go` | 写信/回复/转发流程、发送与归档、草稿恢复与缺失身份提示；草稿编辑状态委托给 `internal/drafts` |
| `internal/app/account_edit.go`、`settings.go` | 账号与发件身份内联草稿保存、配置/快照更新与账户刷新 |
| `internal/app/cache_settings.go`、`cache_save.go`、`cache_usage.go`、`sync_settings.go` | 限额应用、缓存设置保存队列与用量合并、全局同步/草稿防抖设置持久化 |
| `internal/app/layout.go`、`ui_actions.go` | 布局偏好读写、阅读选择与附件另存等界面动作编排 |
| `internal/ui/state.go`、`model.go`、`actions.go`、`composer.go` | UI 信号/面板状态、邮件键与线程行模型、类型化回调、写信窗口字段 |
| `internal/ui/view.go`、`windowbar.go`、`border_*.go` | 主窗口布局、快捷键、状态栏、无边框窗口控制与 Windows 细边线处理 |
| `internal/ui/window_views.go` | 设置与账号管理窗口的窗口内容，以及按窗口的字号主题 |
| `internal/ui/inbox.go`、`threads.go`、`reader.go`、`thread_reader.go` | 账户导航、目录显示名、虚拟列表、基于已加载摘要的邮件线程分组、阅读区、操作菜单与未读数显示 |
| `internal/ui/compose_view.go`、`settings.go`、`accounts.go`、`account_editor.go`、`identity_editor.go`、`cache_settings.go`、`sync_settings.go` | 独立写信窗口、设置分类、账号列表、账号与发件身份内联编辑、缓存和同步设置表单 |
| `internal/mailsync` | 同步策略（`policy.go`）、每账户协调器（`coordinator.go`）、worker 调度（`worker.go`）、只读会话/增量/IDLE（`session.go`）、预取与让出（`prefetch.go`）、类型化事件（`events.go`）；不导入 MyGo |
| `internal/outbox` | 离线操作队列重放与永久失败原因（`queue.go`）、SMTP 接受后的待归档栈与仅重试归档（`delivery.go`）、队列事件（`events.go`）；不导入 MyGo |
| `internal/drafts` | 草稿串行保存/删除 worker（`service.go`）、防抖编辑状态机（`editor.go`）、身份指纹与模式归一化（`signature.go`）；不导入 MyGo |
| `internal/mailcore` | 配置、系统凭证、服务商预设；IMAP 分为 `client.go`（连接与会话）、`folders.go`（目录、列表与 STATUS）、`sync.go`（增量同步）、`message.go`（正文解析与读取）、`mutations.go`（显式已读与移动）、`prefetch.go`（BODY.PEEK 预取与 IDLE），另有 SMTP 与 MIME |
| `internal/mailcache` | SQLite 初始化与表结构（`schema.go`）、每账户缓存上限（`limits.go`）、摘要、分页与去重（`cache.go`）、同步事务（`sync.go`）、Zstd 文件、淘汰、已发送待办、离线操作队列和本地草稿 |
| `internal/testutil/imapmock` | 仅测试使用的可观察合成 IMAP 服务器（不进入应用运行路径） |

测试按验证范围和依赖边界放置，详见[测试分层](#测试分层)。

### 启动和同步

`internal/app.Run` 加载配置，通过 `mailcache.OpenCurrent` 打开本地库，在创建窗口前读取各账户已缓存的目录并恢复待归档任务。`app.start` 构建原生 UI，通过窗口上下文的 `Post` 在构建完成后启动 `mailsync.Coordinator.StartAll`（为每个已配置账户建立独立后台工作协程并排入 INBOX 刷新），同时打开当前文件夹并唤醒队列重放；启动时先读取队列数量显示待同步状态。切换文件夹时，普通 IMAP 优先使用内存快照，缺少快照时异步读取 SQLite。Gmail 共享标签视图每次异步查询本地索引，避免复用已过期的标签归属。仅在首次同步已排队或正在执行时显示切换目录的同步提示。本地读取不会触发该提示，仍在刷新间隔内的目录也不会因切换而重复请求服务器。已有网络缓存时错误不清空列表。

### 会话滚动已读

会话阅读器默认展开未读邮件和选中邮件。用户滚动后，正文可见高度达到 24 个逻辑像素（更短的正文需完整显示），或一次滚动越过已加载正文时，才为其他展开的未读邮件提交已读操作。阅读器通过临时卡片 ID 和本次定位序号回报，Go 端核验当前会话、定位序号、展开和加载状态并去重。滚动已读复用离线操作队列，不切换选中项、不打断当前正文读取。恢复位置和预取本身不触发已读。

### 主窗口与阅读会话恢复

主窗口沿用 MyGo 的 `StateKey`（`mail`）管理窗口几何信息。布局偏好与频繁变化的阅读位置分开保存。主窗口在首次渲染前根据缓存作用域和目录选择目标文件夹。后台读取本地摘要和选中正文后，回到窗口上下文核对账户、文件夹、版本及用户操作，再提交结果并启动同步。恢复选中项跳过普通打开邮件的已读操作，其他展开卡片初次只查本地缓存。

列表按完整邮件键、线程子行标志和行内偏移定位。WebView 使用临时卡片编号和卡片内偏移，在正文布局变化时重新定位，用户开始操作后交还滚动控制。会话写入器合并 400 毫秒内的连续变化，在同目录写临时文件并替换，退出时等待最后一份快照落盘。恢复期间及搜索结果页不会覆盖上次阅读记录。

重启、未读标志、新邮件插入和 UIDVALIDITY 失效由 `internal/app/session_test.go` 验证。WebView 冒烟测试另行检查延迟布局下的定位和手动滚动。

### IMAP 增量同步与后台调度

普通 IMAP 的 `mailcore.Session` 持有一个账户的只读持久连接；`Folders`/`FoldersWithStatus`、`Status`、`ListPage`、`Sync` 和 `Prefetch` 都复用它，分别使用 LIST/LIST-STATUS、STATUS、`EXAMINE` 和 `BODY.PEEK`，避免按文件夹、UID 标记或预取重复 TLS/LOGIN。`mailsync.Coordinator` 为每个账户启动一个工作协程，按优先级和请求序号合并同一文件夹的刷新；运行期间到达的非强制刷新被当前 pass 覆盖，手动刷新会保留一次后续强制 pass。同步事件通过 `SetSelected(accountID, folder)` 告知每个 worker 当前可见文件夹；切换文件夹不会取消工作协程中的同步，也不影响其他账户的 worker。

调度角色按生效配置动态计算，优先级从高到低如下：

- 显式手动刷新、加载旧页、队列重试和 IDLE 事件请求先于后台到期任务；
- 当前选中文件夹使用“当前文件夹检查”（默认 60 秒）的 `EXAMINE` 检查；离开后立即按其他文件夹角色（默认 900 秒）计算下次到期，不再保留高频；
- IMAP 账户的 INBOX 优先进入 IDLE；事件到达后立即排入强制刷新。IDLE 正常且 INBOX 未被选中时，安全核对按默认 900 秒（15 分钟）的 `EXAMINE` 执行；无 IDLE、服务器拒绝 IDLE 或 IDLE 断开时，INBOX 按默认 60 秒轮询。INBOX 正被选中时，当前文件夹的高频角色优先；
- 切回 INBOX 时，距上次成功检查已满 30 秒就追加一次后台检查。更短的自定义间隔仍生效，同一目录已有任务或处于失败退避时不额外强制刷新。
- 协调器每 5 秒采样一次网络状态和系统时间。Windows 优先读取系统联网提示，其他平台或提示不可用时检查本地网络接口地址。从离线转为在线或采样间隔超过 10 秒（可能从睡眠恢复）时，取消旧会话并优先核对所有账户的收件箱。短暂断网、网卡地址不变的上游故障可能未被检测到，常规定时检查和失败退避仍会运行。
- 其他非选中、非 INBOX 文件夹按“其他文件夹低频检查”（默认 900 秒）到期。每个账户最多跟踪 12 个目录（含 INBOX 和当前选中）；超出时按最近访问顺序淘汰非当前、非 INBOX 且无待处理请求的目录，避免打开大量目录后形成请求风暴。被淘汰目录缓存和同步基线仍保留，重新打开时按当前角色重新判断；
- 目录列表刷新（默认 900 秒）独立于消息检查；支持 LIST-STATUS 时一次 `LIST ... RETURN (STATUS (...))` 同时返回目录与状态，否则回退普通 LIST。请求失败时回退普通 LIST 并标记未合并，不会把空状态当作未变化。

其他非选中目录的探活仅在服务器声明 CONDSTORE、本机 `folder_sync` 基线完整（UIDVALIDITY、UIDNEXT、HIGHESTMODSEQ 均非零）且服务器确认支持时进行：到期时使用单个 `STATUS`；目录刷新合并得到 `LIST-STATUS` 时，则在探测当时立即消费这些状态，可靠基线且未变化的目录记为已验证，可靠基线确实变化的目录立刻排入低频 `EXAMINE` 同步，不保留可能过期的状态缓存；缺失 CONDSTORE/NOMODSEQ 或基线不完整的目录不被 LIST-STATUS 计数误导，仍按自己的低频到期时间做完整 `EXAMINE`/UID-FLAGS 对账。只有 UIDVALIDITY、UIDNEXT、HIGHESTMODSEQ 全部匹配才跳过 `EXAMINE`；`MESSAGES`/`UNSEEN` 变化或相同都不能单独作为跳过依据（同数量已读/未读交换、标记变化、删除都会体现在 HIGHESTMODSEQ）。STATUS 返回变化、返回零/缺失 HIGHESTMODSEQ、命令失败、服务器不支持 CONDSTORE、NOMODSEQ 或基线不完整时，一律进入下一层 `EXAMINE` 增量或完整 UID/FLAGS 对账，绝不把失败探活当作无变化。当前选中文件夹与 INBOX 永远不走 STATUS 省略路径（LIST-STATUS 中顺带出现的当前 mailbox 状态不会被用于跳过 EXAMINE/IDLE）。每个账户工作协程串行使用自己的会话，账户之间保持适度并发；后台到期任务按最早到期时间选择，预取在无请求和到期任务时才运行，新的目录请求会取消正在进行的预取并在当前消息之间让出，剩余项在同一会话稍后继续，避免 worker starvation。

`folder_sync` 按账户 scope 与文件夹保存 UIDVALIDITY、UIDNEXT、HIGHESTMODSEQ。`Cache.State` 返回这些基线及全部已缓存 UID；空文件夹若已记录 UIDVALIDITY 也是可增量同步的状态。服务器声明 CONDSTORE 且 `EXAMINE` 返回非零 HIGHESTMODSEQ 时：

- UIDNEXT 与 HIGHESTMODSEQ 都和缓存一致时，直接复用缓存，不发 `UID FETCH` 或 `UID SEARCH`；
- 标记变化用 `UID FETCH ... (CHANGEDSINCE <modseq>)` 稀疏获取，并用独立的 `UID SEARCH` 对已缓存 UID 做存在性核对；稀疏结果不得当作删除；
- 高于已缓存最高 UID 的新邮件只在 UIDNEXT 表明可能存在时搜索并获取信封；
- UIDVALIDITY 变化或新邮件超过一页时，`Sync` 在已选中的只读会话内返回完整最新页，工作协程用 `StorePage` 原子替换；不再重复 `EXAMINE`；
- `ApplySync` 只有在所有命令成功后才把消息变更和新的 UIDNEXT/HIGHESTMODSEQ 在同一 SQLite 事务提交。任何失败都保留旧基线，下一次从旧基线重试。采用 `EXAMINE` 时观察到的 HIGHESTMODSEQ 快照，而不是同步结束时的更高值，因此并发新增会在下一轮再次核对。

摘要同步通过一次 `BODY.PEEK[HEADER.FIELDS (...)]` 获取 RFC 5322 标准地址、主题、日期、线程邮件头和 RFC 2369/2919 邮件列表头，统一在 `mailcore/headers.go` 解码，优先使用原始邮件头，IMAP ENVELOPE 作为兼容回退。已有摘要尚未完整获取标准字段时，下一次该文件夹同步会补查并保留正文缓存、更新摘要搜索索引；使用 References，缺失时使用 In-Reply-To，按引用 ID 归组，不进行正文或服务商专属匹配。打开线程时，已展开的非选中邮件先读本地正文，同一批缺失的正文共用一个只读 IMAP 会话读取，按邮件键投递结果。切换线程会取消旧读取，批量读取不写已读标记。

线程摘要保留文件夹排序。展开后的列表和阅读区按邮件日期从早到晚排列，同一时间按 UID 升序排列。点击摘要会直接选中并展开最早的未读邮件。全部已读时，在本次运行中恢复上次打开的一封，首次打开或原邮件已移除则选最新一封。点击具体子邮件始终以该邮件为准。

`go-imap/v2@v2.0.0-beta.10` 的 `SelectOptions` 只有 `ReadOnly` 与 `CondStore`，没有 QRESYNC 选择参数或 VANISHED 响应 API；能力常量 `QRESYNC` 仅用于测试服务器声明，客户端不启用 QRESYNC、不解析也不伪造 VANISHED，删除始终由 UID 核对。未声明 CONDSTORE、返回 `NOMODSEQ`、HIGHESTMODSEQ 为零或缺失，或服务器不再声明 CONDSTORE 时，`Sync` 回退为拉取所有已缓存 UID 的 FLAGS 并搜索新 UID，同时把基线 HIGHESTMODSEQ 清零；下一次仍走完整标记核对。

服务器声明 IDLE 且实际命令成功时，每个账户的工作协程在已成功同步 INBOX 后进入 IDLE 等待 EXISTS、EXPUNGE 或 FETCH 事件；`mailcore.Session.Idle` 的单次等待上限由“IDLE 单次最长等待”配置限制（默认 1200 秒/20 分钟，最大 1680 秒/28 分钟，低于 RFC 建议的 29 分钟），并会被最近到期的文件夹、目录列表或策略重算任务提前终止。事件触发一次强制 INBOX 增量同步。IDLE 仅监听每个账户的 INBOX，其他文件夹由各自角色的到期时间或进入时的 stale 请求触发。没有 IDLE、服务器拒绝 IDLE 时工作协程改用定时轮询；会话创建、命令、IDLE 或 STATUS 回退失败会丢弃/重建连接并记录失败次数，按配置的退避起点（默认 5 秒）到上限（默认 300 秒）做指数退避，手动刷新绕过退避。后台结果只会更新当前仍匹配的账户 scope 与文件夹，过期结果通过 UI 侧 scope 校验丢弃；非当前文件夹的结果只更新内存快照缓存，不改变选中文件夹或状态栏。

`internal/app/sync_events.go` 的 `loadLocalFolder` 读取 SQLite 时持有独立的 `folderRevision` 令牌，不把本地读取排在后台网络同步的队列重放锁后面；工作协程发布或文件夹切换一旦推进 revision，迟到的本地读取结果就会被丢弃。`internal/mailsync` 的 `syncFolder` 通过 `outbox.Service.FlushExclusive` 持有重放锁，先重放离线队列，再执行远端增量并 `ReapplyQueue`，因此同步期间入队的已读/移动意图不会被服务器旧标记覆盖；队列 worker 随后按顺序写回服务器。

主窗口创建后，`restoreDrafts` 在后台读取 `drafts` 表，通过窗口上下文 `Post` 回 UI，再经 `openComposer` 逐份恢复为独立写信窗口；恢复不会触发 SMTP。每个独立写信窗口用 `ui.Watch` 收集字段与附件变化，通过窗口 `Context.After` 做防抖（默认 800 毫秒，读取全局 `Sync` 设置，允许 100–60000 毫秒），`ui.Tester.Advance` 可直接推进该时钟。全局防抖设置修改时，`updateConfig` 会对仍打开的写作窗口按新延迟重排尚未触发的计时器；关闭、发送、放弃和 `stopDrafts` 的强制保存不等待计时器。触发后在 UI 线程生成快照（附件字节只复制切片，不再原地修改）并交应用级单工作协程串行执行保存或删除，完成后通过窗口 `Post` 回 UI；已完成或关闭的窗口丢弃过期结果。保存期间继续编辑会记录新版本，旧快照完成后不会覆盖新内容；发送成功或确认放弃时取消待触发计时器，并把删除排在同一队列中已入队的保存之后，避免迟到保存复活草稿。`stopDrafts` 在退出时冲刷仍打开的草稿并等待队列排空后再关闭数据库。

草稿的账户和发件身份指纹由 `internal/drafts/signature.go` 计算并保存在 `drafts` 表。恢复时若账户、发件身份被删除或被修改，窗口保留正文与附件，不自动选中任何发件人，显示明确中文提示；原账户删除但仍有其他账户时列出其余账户的发件身份供重新选择。草稿模型保留旧的 `Inline` 来源标记，早先保存的内嵌回复仍恢复为独立写信窗口；当前界面不再创建内嵌回复。草稿只保存到本地 SQLite，不执行 IMAP Drafts 的 APPEND、删除或读取。

离线操作的入队事务同时写入 `operations` 并立即更新本地摘要。普通 IMAP 移动会移除源目录记录，Gmail 共享索引会更新邮件的标签归属；界面随后应用同一结果，再异步交给后台队列。`internal/outbox/queue.go` 按 `seq` 顺序重放，并通过 `FlushExclusive` 与同步共享重放锁。同步在刷新远程列表前先重放队列；远程写入缓存后再调用 `ReapplyQueue` 恢复尚未完成或失败的乐观状态，并从缓存重读页面，避免旧服务器标记或已移动邮件覆盖本地结果。同一邮件的前序操作永久失败时，后续操作也会标记为未完成并暂停。账户被删除、服务器/端口/登录名改变（scope 不一致）、UIDVALIDITY 变化、源或目标文件夹不存在，以及服务器明确拒绝的永久错误，都会写入中文原因并将该项标记为失败，自动重放会跳过它；网络、超时等临时错误保留原顺序等待下次启动、打开账户、同步、刷新或「重试」。源 UID 已不在文件夹（例如服务器在超时前已完成移动）按已完成处理，已读操作写入明确的已读目标而不是取反。

默认本地搜索由 `searchChanged` 在 UI 线程生成递增序号并取账户、文件夹和已加载页快照，随后在后台通过 `Cache.Search` 只读 SQLite；查询会随下一次输入、切换文件夹或关闭窗口取消，结果经窗口上下文 `Post` 返回，只有序号和账户 scope、文件夹都匹配才会写入 `search` 信号。搜索结果保存在独立的 `search` 视图，不修改 `box.Items`，因此清空查询无需重新加载即可恢复已加载页、列表滚动（搜索使用独立滚动状态）、选中邮件和阅读正文。打开设置或账号管理窗口、编辑账户和打开写作窗口都不会清除搜索、选中邮件或列表滚动。跨页命中通过 `locate` 解析：标记、移动、归档、删除和回复都从已加载页或当前结果中取目标，仍走原有离线队列和乐观更新；回复作为独立写作窗口打开，移动或归档原信不会影响已打开的草稿。结果上的移动或删除会同步从结果列表移除并调整计数。打开未读命中时，正文已缓存则本地读取并只把标已读写入离线队列，否则沿用按需下载及失败提示。`publish` 会把仍在新加载页中的结果更新为最新摘要，并以「已加载页或当前结果」判断选中邮件是否仍存在。缓存不可用或查询失败时退化为过滤已加载摘要，并在界面注明范围与错误原因。

`internal/app/app.go` 的 `runProgress`/`runForm` 为交互请求分配序号，用于读取正文、写操作、内联表单和队列重试等交互任务；切换目标会取消旧交互请求，过期回调无法覆盖新视图。交互完成结果经 `postAcrossWindows` 投递给首个仍存活的窗口上下文并且只运行一次，因此账号管理窗口随所有者关闭时，进行中的账号或发件身份保存仍会释放交互锁并只提交一次，不产生过期 UI 更新。文件夹同步与预取不在交互任务中运行，因此导航不会取消它们。发送等需要等待服务器的写操作进行时锁定入口；标记已读、移动、归档和删除只做短暂的本地入队，随后释放入口并立即显示乐观结果。后台预取由同步工作协程在成功刷新后使用同一只读会话执行，只发送 EXAMINE 和 BODY.PEEK；取消登记在设置变更或窗口关闭时触发，切换文件夹不会取消。完成后通过 `mailsync.PrefetchEvent` 回到应用，再按消息键更新本地可用标记，并从数据库回填正文摘要与附件标记。

### 每账户缓存设置

`internal/app.Run` 打开本地库后，`applyCacheLimits` 把账户配置中的正文缓存上限按缓存范围（账户 ID、收件主机、端口和登录名生成的 scope）写入 `Cache`，并在创建窗口前调用 `Trim` 清理超限与孤立对象。`internal/mailsync/prefetch.go` 每次后台批次都从当前配置按账户读取自动离线范围，0 表示关闭且不启动预取；范围或账户设置改变会取消所有账户正在运行的批次，并用代数令牌阻止取消后启动迟到的批次。预取由成功同步触发并进入低优先级队列，不新增轮询定时器；没有目录请求或到期任务时才运行，新目录请求、到期的目录/列表检查或待处理的 IDLE 服务器事件都会让当前批次在消息之间让出，`mailcore.Session.PrefetchWithYield` 保留会话并把未完成消息重新入队。切换文件夹不取消批次。关闭自动离线只停止后台预取，手动打开邮件仍走 `Client.Read` 后 `PutBody` 按需缓存。账户配置缺失新字段时，`Account.OfflineWindow()` 和 `Account.CacheLimitBytes()` 返回 90 天和 5 GiB；显式关闭保存为指针指向 0，与缺失字段不同。

设置窗口的「存储与缓存」页的每次修改由 `internal/app/cache_save.go` 排队，后台逐账户调用 `Store.PutAccount(cfg, item, "", "")`，只改 `OfflineDays` 和 `CacheLimit`，空密码在服务器、地址和登录名未变时沿用凭证，不写入凭证存储。保存成功后经窗口 `Post` 更新配置与磁盘限额，调用 `Trim`，重新读取该账户用量，并把淘汰后的正文可用标记合并回当前列表与窗口状态；保存失败会回退选项并显示原因。保存期间的再次修改会在当前保存完成后继续执行，较早结果不会覆盖较新选择。账号内联编辑、身份保存和添加邮箱继续使用同一配置信号；内联保存邮箱时从当前配置复制目标，因此保留自动离线范围和缓存上限。

用量读取在后台用 `Cache.Usage` 按账户引用的不同 `objects.hash` 求和，每次刷新递增序号并取消上一次读取；`Post` 回 UI 时同时校验序号和账户仍存在，丢弃已删除账户或过期请求的结果。保存、用量读取和清理都不在 UI 线程执行，缓存不可用时仍可显示、保存设置，并显示「用量不可读」或「已保存，但清理缓存失败」等含原因的中文状态。`Untracked` 和 `StaticEffects` 在 headless 测试中为空：页面不使用读取不到信号的静态 `Effect`，刷新由进入页面的操作触发。

`mailcache` 为每账户独立计量：`Usage` 统计该账户引用的不同正文对象压缩大小，共享对象在每个引用账户中各计一次；`trim` 在单个事务中先删除无引用的孤立对象，再逐账户按上限和 `objects.touched`（打开或写入正文时更新）淘汰最久未打开的对象，并通过 `UPDATE messages SET hash=NULL WHERE scope=? AND hash=?` 只解除该账户的引用。只有没有任何消息再引用该对象时才删除 `objects` 行，事务提交后再删除对应文件。`SetCacheLimits`/`SetCacheLimit` 只更新内存中的 scope→上限映射，非正上限回退为 5 GiB，`Trim` 持有现有正文互斥锁，`PutBody` 写入后调用同一清理逻辑。`mailcore` 的 `OfflineOptions`/`CacheLimitOptions` 和 `ValidOfflineDays`/`ValidCacheLimit` 约束设置档位，`PutAccount` 拒绝自动离线范围或缓存上限的非法值；数据库结构版本为 `user_version=6`（新增 `folder_sync`），不兼容旧库保留原文件并另建 `cache-v6`。

### 全局同步与草稿防抖设置

`mailcore.Config.Sync` 保存全局 `SyncSettings` 的显式覆盖，只有 `mailboxes.json` 配置格式变化，不改 SQLite 结构。字段为零或在 JSON 中省略表示未设置；旧配置没有 `Sync` 段、字段缺失、为零、为负、超出范围或退避起点大于上限时，`EffectiveSync()` 用默认值安全补齐/清理，已有账户和凭证不受影响。`SyncSettings.Overrides()` 返回与默认值不同且通过同样清理的显式项，供设置页回填空白输入框。设置页写入路径 `Store.PutSyncSettings` 先调用 `Validate()`：零值表示未设置，非零值必须落在允许范围内，并按生效默认值计算后退避上限不得小于起点；通过校验后丢弃与默认值相同的项，只持久化显式覆盖，全部为空时移除 `Sync` 段。所有 `Store` 写入方法通过进程内互斥和“读取最新配置后只合并自身字段”避免缓存设置、账户编辑与同步设置并发保存时互相覆盖，且 `PutSyncSettings` 不触碰凭证。保存成功后 `updateConfig` 原子替换运行配置并唤醒各账户 worker 重算到期时间，不重建连接、不清空请求或队列；仅草稿防抖变化时重排已打开的写作窗口计时器。

| 设置项（设置页中文标签） | 默认值 | 合法范围 / 单位 |
| --- | --- | --- |
| 收件箱 IDLE 安全核对 | 900 秒（15 分钟） | 30–86400 秒 |
| 无 IDLE 收件箱轮询 | 60 秒（1 分钟） | 5–86400 秒 |
| 当前文件夹检查 | 60 秒（1 分钟） | 5–86400 秒 |
| 其他文件夹低频检查 | 900 秒（15 分钟） | 10–86400 秒 |
| 文件夹列表刷新 | 900 秒（15 分钟） | 10–86400 秒 |
| IDLE 单次最长等待 | 1200 秒（20 分钟） | 30–1680 秒（上限 28 分钟 < RFC 建议 29 分钟） |
| 失败退避起点 | 5 秒 | 1–3600 秒 |
| 失败退避上限 | 300 秒（5 分钟） | 1–86400 秒，且 ≥ 起点 |
| 同步任务超时 | 180 秒（3 分钟） | 5–1800 秒 |
| 草稿自动保存防抖 | 800 毫秒 | 100–60000 毫秒 |

设置窗口的「同步与自动保存」页分组展示这些字段：未设置项的输入框为空，默认值仅通过输入框占位提示和说明文案展示；保存后表单按实际持久化结果刷新，只有与默认值不同的显式值才会写入配置。表单使用中文单位（秒/毫秒）、输入范围校验、「保存并应用」和「恢复默认」，并拒绝用户显式输入的零、负数、越界值、非整数、整数溢出及退避上下限反转；「恢复默认」清除全部显式覆盖并立即作用于运行中的 worker。`SyncSettings.Validate()` 的错误带具体中文字段名和范围，整数溢出由 `strconv.ParseInt` 拦截，`Store.PutSyncSettings` 再用同一校验保护非 UI 调用方。紧急关闭、发送成功、确认放弃和正常退出仍绕过防抖直接保存/删除草稿。

### 读取和发送

命中正文缓存时先校验、解压，通过 `mailcore.DecodeMessage` 解析正文和附件。未命中时从 IMAP 下载并缓存原始字节。`Client.Read` 只以 EXAMINE 和 BODY.PEEK 读取正文，不修改已读状态；正文成功展示后由离线队列入队标为已读，缓存正文离线打开走同一路径。网易预设在已验证的 TLS 连接上先完成 ID 交换，再由 IMAP 库登录。HTML 正文保留文档结构、内嵌样式表和行内样式。预览失败或超过大小限制时回退到纯文本。

### HTML 阅读器

「加载图片」立即允许当前邮件访问远程图片，后台将单封授权写入本地缓存。切换邮件不会取消写入，正常退出前会等待保存完成。单封阅读与会话预读通过同一条正文查询恢复授权。授权只记录用户选择，不保存远程图片本身。

单封与多封共用 `internal/ui/conversation.go`。操作栏和标题由 MyGo 绘制，下面的阅读面板持有一个固定视口的临时 Untrusted WebView。有账户时预先创建阅读器。切换目录或清空选择时清除会话内容和链接映射，保留 WebView。切换邮件、展开历史或授权单封图片时复用该实例。变更代理时只重建 WebView，保留 Go 会话。该边界让整个会话只有一个主滚动区域，正文高度变化无需触发原生布局。

- 桌面端依赖系统 WebView。创建失败、初始化超时、页面更新失败或渲染进程退出时，阅读区自动重建一次，再次失败则显示修复指引和「重试阅读器」。手动重试重新获得一次自动重建机会。重建时丢弃旧页面的回调，向新页面发送当前完整快照并恢复阅读锚点。首次页面更新成功前暂缓选择触发的正文读取，避免阅读器不可用时因选择而标为已读。
- Go 持有邮件键、附件、链接目标和授权。后台按快照清洗正文，串行投递增量更新。页面只收到展示字段和临时卡片编号。页面命令只包含编号、操作名和索引，由 Go 校验当前会话、锁定状态、目标和范围。切换会话取消读取，弃用旧卡片编号。
- `internal/ui/reader/index.html` 和 `reader.js` 通过 `go:embed` 打包。宿主只在本地阅读器运行应用脚本。邮件头、纯文本和附件名均作为文本插入。每封 HTML 正文经 `mailhtml.Render` 清洗后写入单独的 `iframe.srcdoc`。沙箱仅允许 `allow-same-origin` 供父页面观察布局，严禁同时允许脚本。每封邮件的 CSS、选择器和固定定位局限在自己的文档内。
- WebView 的 ContentRules 限制资源类型、阻止 Cookie，代理无效时禁止远程资源。每封正文的 CSP 单独限制图片，默认只允许 data 图片，获准时才允许 HTTP(S) 图片（含 CSS 背景图）。授权后由系统 WebView 按配置的代理加载。禁止 Referer、邮件脚本、嵌套框架、表单、远程样式、字体和连接。仅接收用户点击的已映射 HTTP(S) 链接并交给系统浏览器，阻止页面导航。允许图片仍会暴露 IP 地址和阅读时间。规则只约束邮件页面，WebView2 自身可能连接 Edge 配置服务。
- 阅读器先定位目标邮件，用户开始操作后停止跟随。通过 ResizeObserver 更新子文档高度，保留视口顶部卡片和正文内可见元素的位置。极端布局无法收敛时，该封回退为纯文本。

同一目录切换会话时，在常驻 WebView 内用一个隐藏容器预排版新会话。旧页面禁止交互，目标纯文本就绪或 HTML 完成首次测量后，在同一浏览器任务内移除旧页面并显示新页面，不移动 iframe。页面通过临时卡片编号通知原生标题更新。快速连选只保留一个待显示页面，沿用第一次切换的 200 ms 期限。超时后先显示新会话的邮件头和读取状态，读取失败则显示重试。清空选择、跨账户、跨目录或 UIDVALIDITY 变化时立即清除旧页。空选时保留阅读器的完整布局，用原生引导页覆盖工具栏、标题和正文并屏蔽交互。目录内首次选择也在隐藏容器中预排版，收到匹配的页面就绪通知才移除引导页，沿用同一超时机制。后台只消费最新完整快照，按上次提交的版本计算变化。只有结构变化才传递卡片顺序，焦点和邮件头变化不重建正文。子文档通过加载事件和帧回调确认就绪。已授权的远程图片属性（src、srcset、background）在正文首次布局后恢复，CSS 背景图仍由浏览器按样式加载。

`go test ./internal/ui ./internal/mailcache -run '^$' -bench BenchmarkReader -benchmem` 可对比增量更新与正文解码成本。常规测试检查 1、27、500 封会话的单条摘要更新不超过 1 KiB，重复快照不发送。原生冒烟程序还会检查切换时的节点和 WebView 复用，分别输出 HTML 与纯文本从提交到 DOM 就绪的中位数和 P95。隐藏窗口计时不代表屏幕显示时间，在同一机器上对比，避免给 CI 设置固定毫秒阈值。

macOS 和 Windows 可运行 `CGO_ENABLED=0 go run -tags reader_smoke ./tests/e2e/reader_webview`（PowerShell 先设置环境变量）。使用合成邮件和回环服务器验证样式与图片权限隔离、授权与撤销、延迟图片、段落位置、快速切换、折叠、滚动已读和渲染失败后的页面重建。无头测试直接观察同一会话控制器的卡片快照和命令，无法验证真实 DOM 的布局或滚动行为。Windows 还检查手动代理。MyGo beta.16 在本机即使加载空白 WebView，UI 线程结束进程时也能复现 0xc0000409。桌面入口和冒烟程序都在事件循环及应用清理完成后才从另一线程退出。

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

- `go test -run 'TestInboxThroughView|TestIncrementalRefresh|TestRestartRestoresCachedPagesAcrossFolders' -count=1 ./tests/ui` 使用本地 TLS IMAP 和 MyGo Tester，检查预取未改已读、打开正文、移动、关闭服务器、重启及离线读取。
- `go test -run 'TestOfflineQueue|TestQueue' -count=1 ./tests/ui` 使用可切换的本地回环代理和 MyGo Tester，检查离线标记、移动、归档、删除的即时界面与缓存更新，重启和恢复网络后的顺序重放，以及永久冲突的中文原因与放弃处理。
- `go test -run TestDraft -count=1 ./internal/app` 使用 MyGo Tester 和同一临时缓存重建应用，检查独立写信窗口自动保存、重启后内容与附件恢复、恢复草稿的放弃确认与删除、发送成功删除、失败保留并可恢复、缺失或修改账户/发件身份的中文提示与重新选择，并检查 `Untracked` 和 `StaticEffects` 为空。
- `go test -run 'TestSettingsWindowPreservesMainContextAndReopens|TestSettingsMenuOpensSeparateWindows|TestSettingsAccountContext|TestManualAccountThenExtraIdentity|TestInlineAccountDraftValidationAndFirstRun|TestInlineAccountEditKeepsMainContextAndDoesNotDuplicate|TestReplyWindow|TestComposeForcedCloseProcessesLateResultOnce|TestInlineAccountSaveCompletesAfterOwnerAndMainCloseWithComposeOpen' -count=1 ./internal/app` 使用 MyGo Tester 和无头窗口适配器，检查「设置与账号」菜单的「设置」「账号」两项分别打开独立窗口、设置窗口仅含三个分类且不含账号管理、账号管理窗口与设置窗口并存和互不关闭、两个窗口各自的聚焦复用/原生关闭/重开、当前分类与选中账户保持、账号内联编辑与「新邮箱」草稿、快速/手动新增、失败保留输入与重试、重置与服务器折叠、保存后草稿转正式账号、主窗口选择和搜索/滚动保持、发件身份在账号管理右侧内联新增与编辑且不创建新窗口、保存失败保留输入、取消丢弃草稿并返回账号详情、独立回复与写信窗口、多窗口、发送中拦截关闭、强制销毁后的迟到结果只处理一次、所有者链关闭后仍由存活写信窗口完成迟到账号保存及主视图不被替换。
- `go test -run TestSearch -count=1 ./internal/app` 使用 MyGo Tester 和临时缓存，检查输入后异步出现跨页旧命中、中文与正文搜索、缓存不可用/查询失败降级、截断总匹配数、离线打开并标已读入队、清空查询恢复列表与选中和滚动、连续输入丢弃旧结果、切换文件夹取消旧结果，以及在结果上标记已读/未读、移动、归档、删除和草稿确认都走离线队列并更新显示；同时检查搜索不发起网络请求、不改变已读状态、不下载未缓存正文（打开时按需读取并提示失败），并验证 `Untracked` 和 `StaticEffects` 为空。
- `go test -run TestCacheSettings -count=1 ./internal/app` 使用 MyGo Tester、临时配置与临时缓存，检查「存储与缓存」显示每账户的自动离线范围、上限和用量；修改后立即写入临时 `mailboxes.json`，重建应用后仍保留；缺失字段显示 90 天和 5 GiB；关闭自动离线后同步不再后台预取，但手动打开仍缓存正文；把上限调低后该账户超限正文立即回收、用量文本更新、另一账户正文不受影响；保存失败、用量读取失败和缓存不可用时的中文提示与回退；账号管理窗口内联编辑邮箱并保存后保留缓存字段；并检查 `Untracked` 和 `StaticEffects` 为空。
- `go test -run 'TestRapidFolderSwitch|TestSyncNavigation|TestSyncServerFailure|TestCondStoreUIDValidity|TestNOModSeqFallback|TestPollingFallback|TestFolderRefreshCoalesces|TestLoadMore' -count=1 ./tests/ui ./internal/app` 使用合成 `imapmock` 服务器和 MyGo Tester，检查重复切换已缓存且 fresh 的文件夹立即显示且不重复 LOGIN/LIST/EXAMINE、同步和预取共用一个只读会话、IDLE 事件驱动后台同步不切换当前视图、导航不取消进行中的同步且队列乐观状态能在远程旧标记覆盖后恢复、服务器断开后的退避与重连、CONDSTORE 增量与 UIDVALIDITY 单次 `EXAMINE` 全量替换、NOMODSEQ 和无 IDLE 的轮询降级、进行中刷新请求的合并，以及滚动到列表末尾自动加载更早邮件的分页与失败重试。
- `go test -run 'TestOtherFolderStatusProbe|TestStatusFallbackWithoutReliableModSeq|TestSelectedFolderHighFrequency|TestIdleInboxSafety|TestNoIdleInbox|TestFolderListStatusCombinesProbes|TestManyOpenedFoldersBoundedLowFrequencyProbes|TestPrefetchYieldsToManualRefresh|TestSyncSettingsUIValidationPersistenceAndRestore|TestSyncSettingsRuntimeApplyWithoutReconnect|TestDraftDebounceSettingAndRuntimeReschedule' -count=1 ./tests/ui ./internal/app` 检查非选中目录 STATUS 无变化跳过、同数量已读/未读交换仍触发增量、UIDVALIDITY 替换、STATUS 失败一次后安全回退并恢复探活、无 CONDSTORE/NOMODSEQ 的低频完整 UID/FLAGS 对账、当前文件夹高频与离开立即降级、IDLE 安全核对和事件即时刷新、无 IDLE 的快速轮询、LIST-STATUS 合并与目录列表独立周期、打开大量目录后的跟踪上限与请求量、预取让出给手动刷新且不重连、设置页校验/持久化/恢复默认/运行期生效，以及草稿防抖配置与强制落盘。
- `go test -count=1 ./internal/mailsync ./internal/outbox ./internal/drafts ./internal/ui` 检查同步策略/退避/目录角色、预取离线窗口与单批上限、队列永久失败原因、草稿防抖状态机/保存删除顺序/身份指纹，以及目录显示名和时间格式等纯视图模型。
- `go test -count=1 ./internal/mailcache ./tests/integration/cache` 检查数据库重开、账户隔离、UID 回收、原信校验、附件、分页、待归档副本、离线操作队列、本地草稿的保存、顺序、更新、删除、附件字节往返与损坏报告，全文搜索的主题/发件人/收件人/抄送/正文匹配、中文与大小写、`%` `_` `\` 字面匹配、跨页旧命中、结果顺序与上限、正文淘汰后仍可搜索和摘要/标记更新不清除搜索文本，每账户独立配额、按访问时间淘汰、共享对象每账户计量一次、只解除超限账户引用、最后一个引用消失后删除对象与文件、清理孤立对象、非法/零/负上限回退默认值，以及 `folder_sync` 基线持久化、失败合并不更新基线、空文件夹增量状态和旧版库原样保留。
- `go test -count=1 ./internal/mailcore ./internal/mailauth ./tests/integration/...` 检查本地 TLS/STARTTLS、认证、MIME、凭证回滚，显式已读目标、移动幂等和永久冲突，每账户缓存字段的 JSON 往返、旧配置缺省值、显式关闭、非法值校验和保存缓存设置不写入凭证或改动收发服务器；合成 IMAP 用例还覆盖 CONDSTORE 的 UIDNEXT/HIGHESTMODSEQ 无变更快路径、稀疏 CHANGEDSINCE 标记不当作删除、UID 搜索核对删除、新 UID、UIDVALIDITY/超页全量回退、失败不推进基线、无 CONDSTORE/NOMODSEQ/零 HIGHESTMODSEQ 降级、QRESYNC 能力不伪造命令、IDLE 事件与 `BODY.PEEK` 只读预取、STATUS 与 LIST-STATUS 响应；设置测试覆盖全部默认值/合法范围、零负数越界与退避反转、旧配置缺省和损坏字段清理、`PutSyncSettings` 不触碰账户/凭证，以及并发保存时保留最新全局设置。
- 需查看合成截图时，先创建 `build` 目录，在当前会话设置 `$env:MAILVELL_RENDER='1'`，然后运行 `go test -count=1 -run 'TestView|TestMailbox|TestQuickSetupDuplicate' ./internal/app`。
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

界面调整按[交互与布局设计草案](interaction.md)分阶段推进，五个阶段均已完成。设置与账号管理使用独立原生窗口，账号与发件身份都在管理窗口右侧内联编辑，写信、回复和转发使用独立原生窗口，主窗口保持邮件导航、阅读与搜索；离线操作队列覆盖当前账户当前文件夹内已缓存/已加载邮件的标记、移动、归档和删除；本地草稿恢复覆盖自动保存、启动恢复、早先内嵌草稿的独立恢复和缺失身份提示，只写本地 SQLite，不写服务器草稿箱；正文全文搜索覆盖当前文件夹的全部已缓存摘要与已缓存正文纯文本（最多显示 200 封，降级时仅搜索已加载摘要）；每账户缓存设置支持每账户独立的自动离线范围（关闭、7、30、90、180、365 天，默认 90 天）和正文缓存上限（64 MiB、512 MiB、1 GiB、2 GiB、5 GiB、10 GiB），按账户计量与淘汰，共享去重对象在仍有其他账户引用时保留，页面显示用量并在后台保存。后台同步已实现每账户只读会话复用、CONDSTORE 增量与安全回退、INBOX IDLE 事件驱动与安全核对、当前文件夹高频/离开后降级的其他文件夹低频、STATUS/合并 LIST-STATUS 探活与失败回退、跟踪目录上限与预取公平让出、指数退避，以及全局同步时间/草稿防抖设置、范围校验、恢复默认和运行期生效；**尚未实现** QRESYNC/VANISHED、所有文件夹的实时推送、全历史后台同步、跨文件夹搜索、独立全文索引、更多缓存档位或全局总量上限、配置与缓存导出备份。后续可选方向包括在库提供真实 QRESYNC API 后接入 VANISHED、扩展多文件夹事件订阅、跨文件夹搜索与独立全文索引、全历史后台同步、更多缓存档位或全局总量上限、配置与缓存导出备份等。

下一阶段的新增功能已单独整理为[后续功能路线图](roadmap.md)，包含实施优先级、依赖、边界与验收；尚未实施，不影响上述完成状态。
