# 邮箱后端与认证

[文档导航](../README.zh-CN.md)

账户选择后端。授权同时绑定服务商和协议，不能根据邮箱域名推断令牌用途。Google 默认使用 Gmail API，也支持 IMAP 与 SMTP。Microsoft 登录默认使用 Graph，可另选 IMAP 与 SMTP。应用密码仅用于 IMAP 与 SMTP。

- `Backend` 处理原信、标记、移动、默认提交和归档。独立发件身份单独提交 SMTP，随后由所属邮箱归档。所有发送路径均禁止因归档失败重发。
- 目录适配层把协议目录转换为统一的 `Folder` 列表。`Name` 是稳定的目录键（IMAP 原始路径、Graph 文件夹 ID 或 Gmail 标签 ID），`ParentID` 指向父目录键，`Display` 表示当前层名称，`Role` 表示特殊用途。IMAP 按每条 LIST 的分隔符解析，NIL 表示完整字面名称。Gmail API 按标签全名关联父标签 ID。缺失父目录时补充不可选择的分组。未来有直接父 ID 的后端可直接填充 `ParentID`。
- 侧栏依照父子关系展示目录，移动菜单和标签菜单显示完整层级路径。不可选择的容器只负责展开，不能作为移动目标。默认系统目录优先，其余同级目录按名称排序。侧栏拖拽仅修改本地同级顺序，不改变远端目录或父子关系。目录切换、离线队列和同步均使用原始目录键。
- `MailboxSession` 处理目录、分页、同步、批量读取和预取。调度器通过 `IdleSession` 和 `StatusSession` 使用 IMAP 的可选能力。Gmail API 每个账户只定时检查一条[邮件历史](https://developers.google.com/workspace/gmail/api/guides/sync)，以当前选中标签或收件箱触发。首次打开标签和翻页时按标签 ID 查询列表，复用已同步的摘要，按邮件 ID 更新所有关联视图，用 `threadId` 对当前列表中的邮件分组。回复草稿保留原生会话 ID。
- [Gmail IMAP 扩展](https://developers.google.com/workspace/gmail/imap/imap-extensions)按能力和 SPECIAL-USE 识别。go-imap/v2 当前没有自定义 FETCH 字段接口，扩展读取使用单独的 go-imap v1 连接，普通目录、头部、正文、IDLE 和写操作仍用 v2。普通标签共用「所有邮件」的轮询，垃圾邮件和废纸篓按来源单独检查。没有 Gmail API 的历史游标，每轮检查已缓存 UID 的轻量标志和标签，只为新邮件拉取头部，稀疏标签通过 UID SEARCH X-GM-LABELS 补齐。
- `LabelEditor` 和 `RemoteSearcher` 分别提供标签修改和主动在线搜索。Gmail API 账户的右键菜单支持添加或移除标签。归档移除 INBOX，移至废纸篓调用 trash。默认发信使用 messages.send，密送写入提交给 Gmail 的 MIME。独立身份通过 messages.insert 保存副本，留空时在「所有邮件」中查找，或指定自定义标签。[Google 系统标签规则](https://developers.google.com/workspace/gmail/api/guides/labels)由服务商决定是否自动加上 SENT。

## 连接与凭证

IMAP 账户同时保存 `Incoming` 和 `Outgoing`。Gmail API 和 Graph 账户使用固定 API 地址，两组服务器字段为空。OAuth 账号的默认收发共用一个 Grant，重新授权时重建同步工作协程。同协议保留缓存范围，跨协议切换先检查待办，再验证新授权并更换凭证，切换成功后从收件箱重新同步。密码快速设置使用同一授权码分别验证和保存 IMAP、SMTP 凭证。手动设置可以分别指定两组主机、端口、登录名、TLS 模式和密码。账户保存把两个新凭证和配置作为一次操作处理，失败时回滚已写入的新凭证。

默认身份由账户配置生成。配置中的 `Identities` 只保存额外身份。回复时的选择规则见[写信设计](../design/composer.md)。

## 能力边界

Microsoft Graph 使用 v1.0 接口，批量获取系统目录 ID，递归列出子目录。收件箱本地键固定为 INBOX。[按文件夹增量同步](https://learn.microsoft.com/zh-cn/graph/delta-query-messages)，共用账号级邮件索引。移动时先核对移除事件对应的邮件是否仍属源目录，再通过账号级 ID 查询现有位置。请求使用 ImmutableId，原信通过 $value 加载，读取不会标为已读。现有 IMAP 和 SMTP 授权不能用于 Graph。详见[授权与隐私](security.md)、[原生 API 索引](storage.md)。
