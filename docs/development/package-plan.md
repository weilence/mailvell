# Go 包边界与重构顺序

[文档导航](../README.zh-CN.md) · [当前代码地图](code-map.md)

本文记录目标结构和评审结论。当前包名与实际依赖以代码地图为准。目标是让投递、离线修改、协议适配和窗口展示能够独立修改和验证。目录按业务归属组织，只有需要独立维护的能力才建立子包。

## 目标结构

路径相对于 `internal/`。下表中的名称用于讨论迁移，实施时逐项核对导入冲突。

| 目录 | 职责与边界 |
| --- | --- |
| app | 启动、装配、窗口生命周期、配置更新和异步结果交接。持有具体实现，协调跨模块操作 |
| account、account/oauth | 账户、身份、服务商预设与凭证一致性。子包负责浏览器授权、回调和令牌刷新 |
| mail | 邮件、目录、附件、会话、邮件身份。只保留跨实现共享的语义 |
| mail/codec、mail/html | 前者处理 MIME 编解码和邮件头，后者负责不受信任 HTML 的清理与阅读展示数据 |
| mail/operations | 标记、移动与标签修改的入队、重放、冲突和放弃 |
| mail/delivery | 提交、接受结果、已发送副本与归档重试。没有待发送任务时无需增加持久发件箱 |
| mail/drafts | 编辑器防抖、身份核对、串行写入和删除顺序 |
| mail/sync | 账户调度、连接生命周期、目录对账和预取。包名为 mailsync，避免与标准库冲突 |
| mailcore | 统一配置、凭证事务、后端选择与收发路由 |
| protocol | 后端、会话及可选能力契约，连接依赖与错误分类 |
| protocol/imap、protocol/smtp、protocol/gmail | 分别实现 IMAP、SMTP 和 Gmail API。Gmail IMAP 扩展随 IMAP 实现维护 |
| storage | 统一管理 SQLite、正文对象和事务。按文件区分索引、队列、草稿及归档 |
| ui | 主窗口、导航与共享视图状态。先试拆 ui/composer，再评估 ui/reader、ui/inbox 和 ui/settings |
| testutil | 保留现有回环服务、临时凭证和 UI 测试工具 |

暂不增加 platform、widgets 或通用服务包。只有多个独立调用方确实需要同一种行为时才提取。保留单一存储包，避免离线操作和本地摘要分别提交。

## 不能直接按文件搬迁的边界

### 邮件模型与协议

邮件模型属于 `mail`，共享后端契约放在 `protocol`，两者都不导入具体适配器。`mailcore.Client` 按账户选择后端，并为独立发件身份选择 SMTP。同步调度器按需查询 `GmailIMAPSession` 等可选能力，不依赖具体会话类型。把 IMAP UID 与本地键的转换留在协议边界。保留普通 IMAP 的 UIDVALIDITY 校验和 Gmail 跨标签共享身份。

正文解码和邮件构建已移入 `mail/codec`，IMAP、SMTP、Gmail API 与本地缓存按需调用。SMTP 提交与 IMAP 追加副本分别归入对应适配器。提交使用的发件身份和归档使用的所属邮箱必须分开选择。

### 配置与授权

`mailcore.Config` 还包括同步策略、远程图片授权与代理。账户、发件身份及预设已移入 `account`。统一配置文件、写入锁和凭证回滚流程仍由 mailcore 管理，避免多个模块各自覆盖整份配置。授权子包保留服务商、协议和授权引用等基础类型，不能反向导入 account。验证邮箱、切换协议和保存配置由上层协调。

### 离线操作与投递

`mail/operations` 与 `mail/delivery` 已分开。切换协议前，应用层检查投递服务中的待归档副本，并通过一次数据库查询检查未完成操作和持久化副本。发送期间仍禁止切换。同步协调器只需要离线重放能力。不要让归档重试获得重新提交邮件的路径。

当前 `FlushExclusive` 在同一把锁内执行队列重放和远程对账。双账户回环用例 `TestTwoAccountSync` 暂停第一个账户的 FETCH 150 ms，三次本地运行中第二个账户均在约 154–159 ms 后完成。两个账户的数据相互独立，但慢账户会延迟另一账户的对账。用例只校验结果并记录耗时，不把串行顺序作为约束。按账户隔离时，队列查询、重放锁、失败处理与释放逻辑必须一起调整。仅拆锁可能导致两个工作协程同时执行同一项操作。

### 窗口和存储

写信视图仍有定义在 `ui.View` 上的方法。先让写信组件只接收自身状态和所需动作，由父窗口负责组装。若拆分需要公开整份窗口状态，则保留原包。移动阅读器时一起检查内嵌页面、脚本路径、无头替代实现和旧会话回调丢弃。

草稿服务通过回调访问存储，但记录类型仍来自 storage。先保留这个方向。若以后由 storage 实现草稿服务定义的接口，须先解除草稿服务对 storage 记录类型的依赖。UI 对缓存作用域和搜索上限的引用不代表执行了数据库操作。

## 迁移顺序与验收

前五步已完成。每一步单独验证。行为修复、包移动和并发策略调整分开提交。无需一次创建全部目录。

| 顺序 | 工作 | 通过条件 |
| --- | --- | --- |
| 1 | 为已复现的归档和离线重放缺陷补测试并修复 | 内存副本与落盘副本都拒绝归档到已更换的邮箱。失败操作跨重放周期仍约束同一邮件的后续操作，重试后保留最新意图 |
| 2 | 在现有依赖上拆分 operations 和 delivery | 断网重启后先重放再同步。SMTP 已接受后，即使重启也只重试归档。两类待办都能阻止错误的协议切换 |
| 3 | 从 mailcore 提取账户、邮件模型和编解码 | 两种 Google 连接方式、独立 SMTP 身份、凭证回滚与合成 MIME 往返测试通过。基础 mail 不导入具体适配器 |
| 4 | 分离协议工厂和具体适配器 | 调度器通过可选能力访问 Gmail IMAP 扩展，移除对具体会话的类型断言。普通 IMAP、Gmail API 和 Gmail IMAP 均覆盖读取与同步 |
| 5 | 调整同步、存储、草稿和 HTML 包归属 | 逐包迁移，同版本重启、事务边界与阅读安全约束保持一致。用双账户回环测试单独评估同步并发 |
| 6 | 试拆写信界面，回看 app 和 ui 的剩余职责 | 多窗口焦点、恢复草稿、发送期间关闭保护和切换账户场景通过。无新增可写全局状态 |

每步用 [代码地图中的命令](code-map.md#依赖核对)检查生产依赖，按[测试分层](testing.md#测试分层)验证，并同步更新实际代码地图。重点覆盖现有的 `TestOfflineReplayBeforeFirstSync`、`TestArchiveRetryAfterRestart` 和 `TestSwitchRequiresEmptyMailboxQueue`。第二步的协议切换用例为 `TestGoogleProtocolSwitchWithPendingWork`。第一步的回归用例为 `TestArchiveRetryRequiresOriginalMailboxAndSender`、`TestFailedOperationBlocksLaterIntentAcrossRestart` 和 `TestOperationTargetAcrossFolders`。
