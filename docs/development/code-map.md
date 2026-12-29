# 代码地图

本页描述当前代码。后续调整见 [Go 包边界与重构顺序](package-plan.md)。

[文档导航](../README.zh-CN.md)

根目录 `main.go` 调用应用入口。下表列出生产包的直接内部依赖，省略标准库、第三方库和测试依赖。包名相对于 `internal/`。

| 包 | 主要职责 | 直接依赖 |
| --- | --- | --- |
| app | 应用装配、窗口生命周期、异步结果与用户操作 | drafts、mail/delivery、mail/operations、mailauth、mailcache、mailcore、mailhtml、mailsync、ui |
| ui | 原生控件、阅读器、视图状态和交互 | mailauth、mailcache、mailcore、mailhtml |
| drafts | 草稿串行保存与删除 | mailcache、mailcore |
| mailsync | 账户调度、目录同步和预取 | mailcache、mailcore |
| mail/operations | 离线标记、移动和标签操作的重放、失败与重试 | mailcache、mailcore |
| mail/delivery | 邮件提交、已发送副本归档与重试 | mailcache、mailcore |
| mailcache | SQLite 索引、正文对象与待办持久化 | mailcore |
| mailhtml | 邮件 HTML 清理和渲染 | mailcore |
| mailcore | 账户模型、协议、MIME 与投递 | mailauth |
| mailauth | OAuth 授权、回调与刷新 | 无 |

## 依赖核对

```powershell
go list -f '{{.Name}} {{join .Imports " "}}' ./internal/...
```

## 如何解读依赖

- ui 引用 mailauth 的服务商类型和常量，并使用 mailcache 的账户范围计算与搜索上限。这些引用本身不涉及网络或数据库访问。
- ui 调用 mailhtml 渲染正文，涉及不受信任内容的清理。调整阅读器边界时需保留[安全约束](../architecture/security.md)。
- 应用层把 mail/operations 的离线重放接口交给 mailsync。写信窗口通过 mail/delivery 提交邮件，实际协议操作由 mailcore 执行。归档重试只处理已接受的副本。当前没有持久化的待发送队列，详见[发送与草稿](../architecture/sending.md)和[路线图](../roadmap.md)。
- 测试辅助包与跨包测试见[测试分层](testing.md#测试分层)。
