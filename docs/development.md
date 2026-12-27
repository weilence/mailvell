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
| `main.go` | 应用启动、MyGo 状态、异步调度、同步、分页、选中和退出前草稿冲刷 |
| `queue.go` | 离线操作的乐观更新、后台重放、账户冲突和失败状态 |
| `view.go` | 窗口布局、快捷键、选信和归档重试 |
| `windowbar.go`、`border_windows.go` | 无边框窗口的拖动区、窗口控制按钮和 Windows 细边线处理 |
| `inbox.go`、`reader.go` | 账户导航、目录显示名、虚拟列表、阅读区与操作菜单 |
| `settings.go` | 设置页的账户分类、账户详情与发件身份管理入口 |
| `compose.go` | 独立写信窗口、阅读区内嵌回复、自动保存触发、放弃确认与发送 |
| `drafts.go` | 草稿身份指纹、后台串行读写队列、启动恢复和缺失身份提示 |
| `layout.go` | 启动时读取栏宽、列表密度、字号和主题偏好，主事件循环退出后保存 |
| `setup.go`、`forms.go` | 快速添加、手动配置和发件身份表单 |
| `prefetch.go` | 当前文件夹的后台只读预取、取消和预览元数据回填 |
| `internal/mailcore` | 配置、系统凭证、服务商预设、IMAP（显式已读与移动）、SMTP 和 MIME |
| `internal/mailcache` | SQLite 初始化、摘要、Zstd 文件、去重、淘汰、已发送待办、离线操作队列和本地草稿 |

### 启动和同步

`main` 加载配置，通过 `mailcache.OpenCurrent` 打开本地库，在创建窗口前读取各账户已缓存的目录并恢复待归档任务。`app.start` 构建原生 UI，通过窗口上下文的 `Post` 在构建完成后发起当前账户的首次同步并唤醒队列重放，同时安排空闲刷新；启动时先读取队列数量显示待同步状态。每个文件夹先通过 `Cache.Load` 分页读取本地快照。IMAP LIST 返回后立即显示更新的目录，再等待邮件列表。刷新已缓存文件夹时，`Cache.State` 提供 UIDVALIDITY 和全部已缓存 UID，`Client.Sync` 只为这些 UID 读取标记、用 UID SEARCH 检查高于最高缓存 UID 的新邮件，`ApplySync` 在事务内合并新增、删除和已读变化；随后从缓存重读最新一页。UIDVALIDITY 变化、新邮件超过一页或缓存合并失败时，改用 `StorePage` 在事务内更新最新 UID 区间，保留匹配正文。已有缓存时网络错误不清空列表。

主窗口创建后，`restoreDrafts` 在后台读取 `drafts` 表，通过窗口上下文 `Post` 回 UI，再经 `openComposer` 逐份恢复为独立写信窗口；恢复不会触发 SMTP。写信窗口和阅读区内嵌回复用 `ui.Watch` 收集字段与附件变化，通过窗口 `Context.After` 做 800 毫秒防抖，`ui.Tester.Advance` 可直接推进该时钟。触发后在 UI 线程生成快照（附件字节只复制切片，不再原地修改）并交应用级单工作协程串行执行保存或删除，完成后通过窗口 `Post` 回 UI；已完成或关闭的窗口丢弃过期结果。保存期间继续编辑会记录新版本，旧快照完成后不会覆盖新内容；发送成功或确认放弃时取消待触发计时器，并把删除排在同一队列中已入队的保存之后，避免迟到保存复活草稿。`stopDrafts` 在退出时冲刷仍打开的草稿并等待队列排空后再关闭数据库。

草稿的账户和发件身份指纹由 `drafts.go` 计算并保存在 `drafts` 表。恢复时若账户、发件身份被删除或被修改，窗口保留正文与附件，不自动选中任何发件人，显示明确中文提示；原账户删除但仍有其他账户时列出其余账户的发件身份供重新选择。草稿只保存到本地 SQLite，不执行 IMAP Drafts 的 APPEND、删除或读取。

离线操作的入队事务同时写入 `operations` 并乐观更新本地摘要（已读目标）或删除源文件夹中的邮件（移动）；界面随后应用同一结果，再异步交给后台队列。`queue.go` 按 `seq` 顺序重放，读取或写入缓存和服务器同步共用同一把互斥锁。同步在刷新远程列表前先重放队列；远程写入缓存后再调用 `ReapplyQueue` 恢复尚未完成或失败的乐观状态，并从缓存重读页面，避免旧服务器标记或已移动邮件覆盖本地结果。同一邮件的前序操作永久失败时，后续操作也会标记为未完成并暂停。账户被删除、服务器/端口/登录名改变（scope 不一致）、UIDVALIDITY 变化、源或目标文件夹不存在，以及服务器明确拒绝的永久错误，都会写入中文原因并将该项标记为失败，自动重放会跳过它；网络、超时等临时错误保留原顺序等待下次启动、打开账户、同步、刷新或「重试」。源 UID 已不在文件夹（例如服务器在超时前已完成移动）按已完成处理，已读操作写入明确的已读目标而不是取反。

`runProgress` 为交互请求分配序号。读取本地快照可以先发布一次，网络结果稍后发布。切换目标会取消旧请求，过期回调无法覆盖新视图。发送等需要等待服务器的写操作进行时锁定入口；标记已读、移动、归档和删除只做短暂的本地入队，随后释放入口并立即显示乐观结果。后台预取有独立取消函数，只发送 EXAMINE 和 BODY.PEEK，完成后按消息键更新本地可用标记，并从数据库回填正文摘要与附件标记。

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
- `go test -count=1 ./internal/mailcache` 检查数据库重开、账户隔离、UID 回收、原信校验、附件、分页、待归档副本、离线操作队列和本地草稿的保存、顺序、更新、删除、附件字节往返与损坏报告。
- `go test -count=1 ./internal/mailcore` 检查本地 TLS/STARTTLS、认证、MIME、凭证回滚、投递结果，以及显式已读目标、移动幂等和永久冲突。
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

界面调整按[交互与布局设计草案](interaction.md)分阶段推进，五个阶段均已完成。离线操作队列已覆盖已缓存/已加载邮件的标记、移动、归档和删除。本地草稿恢复已覆盖自动保存、启动恢复、内嵌回复独立恢复和缺失身份提示，只写本地 SQLite，不写服务器草稿箱。刷新已缓存文件夹时按 UID 增量同步新邮件、已读标记和删除，未做全历史后台同步或全账户实时推送。后续可扩展正文全文搜索和每账户缓存设置。
