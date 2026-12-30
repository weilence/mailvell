# 代码地图

本页描述当前代码。拆分依据与验收记录见 [Go 包边界与重构顺序](package-plan.md)。

[文档导航](../README.zh-CN.md)

[双入口](#双入口)分别启动桌面应用和 CLI。下表列出生产包的直接内部依赖，省略标准库、第三方库和测试依赖。包名相对于 `internal/`。

| 包 | 主要职责 | 直接依赖 |
| --- | --- | --- |
| account | 账户、身份、服务器预设与凭证引用规则 | account/oauth |
| mail | 邮件与目录模型、本地邮件键、邮件头和 Gmail 视图规则 | 无 |
| mail/codec | MIME 构建、解析、地址显示与正文预览 | account、mail |
| app | 应用装配、存储启动与迁移、窗口生命周期、异步结果与用户操作 | account、account/oauth、mail、mail/codec、mail/delivery、mail/drafts、mail/html、mail/operations、mail/sync、mailcore、profile、protocol、storage、ui、ui/composer、vault |
| ui | 原生控件、阅读器、视图状态和交互 | account、account/oauth、mail、mail/codec、mail/html、mailcore、storage、ui/composer |
| ui/composer | 单个写信窗口的表单状态、输入控件和操作回调 | mail |
| mail/drafts | 草稿串行保存与删除 | account、mailcore、storage |
| mail/sync | 账户调度、目录同步和预取 | account、mail、mailcore、protocol、storage |
| mail/operations | 离线标记、移动和标签操作的重放、失败与重试 | account、mail、mailcore、protocol、storage |
| mail/delivery | 邮件提交、已发送副本归档与重试 | account、mail、mailcore、storage |
| cli | 只读命令、JSON 输出、安装和读取内嵌技能 | account、mail、mail/codec、mailcore、profile、storage、vault |
| profile | 当前数据目录、存储锁、解锁、模式切换与凭证迁移 | mailcore、storage、vault |
| vault | 本地密钥初始化、派生、文件存储模式与明文凭证 | 无 |
| storage | SQLite 索引、正文对象与待办持久化 | account、mail、mail/codec、mailcore、protocol、vault |
| mail/html | 邮件 HTML 清理、渲染、跟踪器识别、远程图片下载与本地协议交付 | mailcore |
| mailcore | 配置写入与凭证事务、后端选择与收发路由 | account、account/oauth、mail、mail/codec、protocol、protocol/gmail、protocol/imap、protocol/smtp、vault |
| protocol | 会话与可选能力契约、连接依赖、协议错误 | account、account/oauth、mail |
| protocol/imap | IMAP 会话、Gmail 扩展、同步和归档 | account、mail、mail/codec、protocol |
| protocol/smtp | SMTP 登录与提交 | account、mail、mail/codec、protocol |
| protocol/graph | Microsoft Graph 目录、同步、原信与发送 | account、account/oauth、mail、mail/codec、protocol |
| protocol/gmail | Gmail API 会话、标签、同步与发送 | account、account/oauth、mail、mail/codec、protocol |
| account/oauth | OAuth 授权、回调与刷新 | 无 |

## 依赖核对

```powershell
go list -f '{{.ImportPath}} {{join .Imports " "}}' ./internal/...
```

## 如何解读依赖

- mail 不导入其他内部包。IMAP 库的 UID 只在协议边界与 mail.LocalID 转换。mail/codec 由协议客户端和本地缓存共同使用，离线解码无需创建网络客户端。

- ui 引用 account/oauth 的服务商类型和常量，并使用 storage 的账户范围计算与搜索上限。这些引用本身不涉及网络或数据库访问。
- ui 调用 mail/html 渲染正文，涉及不受信任内容的清理。调整阅读器边界时需保留[安全约束](../architecture/security.md)。
- 应用层把 mail/operations 的离线重放接口交给 mail/sync。写信窗口通过 mail/delivery 提交邮件，mailcore 选择相应的协议适配器。归档重试只处理已接受的副本。当前没有持久化的待发送队列，详见[发送与草稿](../architecture/sending.md)和[路线图](../roadmap.md)。
- 测试辅助包与跨包测试见[测试分层](testing.md#测试分层)。

## 双入口

根目录 `mygo.json` 的 `main` 指向 `./cmd/mailvell-desktop`。桌面启动与迁移决策在 `internal/app`，CLI 入口为 `cmd/mailvell/main.go`。两者共用 `internal/profile`。CLI 通过 `Profile.OpenExisting` 和只读的 `storage.OpenExisting` 打开已有数据，避免创建密钥或初始化数据库。见[构建方式](building.md)和[共享数据规则](../architecture/cli.md)。
