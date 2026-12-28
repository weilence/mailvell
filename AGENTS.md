# Mailvell 仓库协作指南

Mailvell 是 Go + MyGo 原生桌面邮件客户端。面向多邮箱、独立 SMTP 身份和离线阅读。先读 [README](README.md)、[应用架构](docs/development.md) 和 [本地存储](docs/storage.md)。

## MVP 数据策略

当前 MVP 阶段允许从空数据重新开始。账户配置、数据库结构、缓存文件、凭证引用等可以直接按当前需求重新设计，无需旧版兼容、数据升级、迁移脚本或迁移测试。以全新初始化和同版本重启后的行为为验收基准。变更数据布局时同步更新 README 和 docs，说明哪些数据需要重新配置。重建本地数据时不要影响远端邮件。

本地开发时如果数据库结构与当前代码不一致或本机数据库损坏，直接在本地备份并修改该数据库（例如补齐缺失列、修正数据或重建本地缓存），使其与当前代码一致，不编写迁移代码，也不要让用户手工修库。修改前先确认应用未运行并保留一份备份。自动化测试仍使用临时目录，不接触真实本地数据。

## 开发流程

- 先查看 `git status -sb`，确认当前分支和本地改动。直接在主仓库的 `master` 分支开发，从仓库根目录执行命令，不创建或使用额外的 worktree。
- 按用户要求提交、合并或推送。沿用仓库配置的身份和英文 Conventional Commits。合并到 `master` 时保持线性历史，必要时先 rebase，再使用 `git merge --ff-only`。
- 以 `go.mod` 和 `.agents/skills/mygo-skills/SKILL.md` 为准。修改 MyGo 代码前运行 `go tool mygo skills`、`go tool mygo skills get maintenance`。检查固定版本的 API，保留纯 Go、无 CGO 构建。
- 界面使用中文，优先原生控件、主题色和键盘操作。列表用稳定的邮件键虚拟化。网络、压缩和数据库操作移出 UI 线程，工作协程只接收快照，结果通过窗口上下文 Post 提交，取消或丢弃过期结果。

## 功能与交互参考

功能设计与实现可以参考 Thunderbird、Foxmail、Gmail、Outlook、Mailspring、Apple Mail 等优秀和流行的邮件客户端，借鉴它们在邮箱导航、邮件列表、会话阅读、撰写回复、搜索和设置信息架构上的成熟做法。参考时仍要符合 Mailvell 的定位、MyGo 原生控件、三栏结构、离线优先和本仓库的数据约定，不照搬视觉。

## 邮件与隐私

- 默认测试只使用合成邮件、临时目录、内存凭证和回环服务器。真实账户验证按用户明确授权的范围进行。只读检查使用 EXAMINE 和 BODY.PEEK，不调用会自动设为已读的 Client.Read。
- 不在日志、提交、测试夹具或截图中放真实账户信息、授权码、邮件内容、数据库或附件。HTML 仅提取文字，禁用远程加载、脚本和任意导航。
- 每个邮箱账户同时具备 IMAP 收信和默认 SMTP 发信。额外的独立发件身份只属于该账户，拥有独立 SMTP 设置和凭证。不要为每个发件身份创建收件箱。凭证通过系统钥匙串管理，保存失败时回滚新凭证。
- 邮件身份包含账户、文件夹、UIDVALIDITY 和 UID。服务器变更后不得复用旧正文。SMTP 接受与 IMAP 归档是两个结果，归档重试不得再走 SMTP。

## 测试组织

- 单元测试和依赖私有实现的白盒组件测试放在原包，优先与主要实现文件同名（如 `queue.go` 和 `queue_test.go`）。纯辅助代码可独立放在 `*_helpers_test.go`，跨包共用的模拟服务和夹具放在 `internal/testutil`。
- 跨模块、协议和存储集成测试放在 `tests/integration/`，MyGo Tester 驱动的无头应用流程放在 `tests/ui/`，需要原生桌面进程的端到端流程放在 `tests/e2e/`。这些测试按业务场景命名。
- 优先从公开接口、界面行为和只读快照验证结果。需要控制私有回调、窗口生命周期或模拟数据库内部故障时，保留包内白盒测试，避免为迁移测试暴露可写内部状态。各层运行命令见[测试分层](docs/development.md#测试分层)。

## 验证

运行 `go test ./...`、`go vet ./...`、`go tool mygo vet .` 和 `git diff --check`。UI 变更补充 MyGo headless 用例，检查 Untracked 和 StaticEffects。Windows 发布入口和隔离启动方法见 [应用架构与测试](docs/development.md)。
