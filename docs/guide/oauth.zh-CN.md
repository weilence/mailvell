# Google 和 Microsoft 邮箱授权

[English](oauth.md) · 简体中文 · [文档导航](../README.zh-CN.md)

Mailvell 使用系统浏览器登录，开发者需要先注册桌面应用。启动进程从环境读取下列配置，各家可单独配置。不要把凭据放进仓库、命令历史、日志或截图。修改环境变量后，从设置过这些变量的环境重新启动应用。直接从 Finder 启动的应用通常不会继承终端变量。

| 服务 | 进程环境变量 | 应用类型 |
| --- | --- | --- |
| Gmail / Google Workspace | `MAILVELL_GOOGLE_CLIENT_ID` 和桌面凭据中的 `MAILVELL_GOOGLE_CLIENT_SECRET` | Desktop app |
| Outlook.com / Microsoft 365 | `MAILVELL_MICROSOFT_CLIENT_ID` | Mobile and desktop applications，公共客户端 |

## Google

1. 在 Google Cloud 中配置 OAuth 同意屏幕，测试期间添加测试用户。按 [Google 桌面应用指南](https://developers.google.com/identity/protocols/oauth2/native-app) 创建桌面客户端，使用该客户端的 ID 和桌面密钥。桌面客户端无法保证应用密钥保密，授权同时使用 PKCE。
2. 使用默认的 **Gmail API** 时，在同一个 Google Cloud 项目中[启用 Gmail API](https://developers.google.com/workspace/gmail/api/quickstart/go)。新授权请求 [`https://www.googleapis.com/auth/gmail.modify`](https://developers.google.com/workspace/gmail/api/auth/scopes)，允许读取、修改和发送邮件，不授予绕过回收站的永久删除权限。公开分发前需要评估受限范围的审核要求。回调使用 `http://127.0.0.1` 的临时端口。
3. 使用 **IMAP + SMTP** 时，浏览器授权按 [Google XOAUTH2 说明](https://developers.google.com/workspace/gmail/imap/xoauth2-protocol) 请求 `https://mail.google.com/` 完整邮件访问权限。此路径不调用 Gmail API。也可填写应用专用密码。
4. 在「账号管理 → 添加邮箱」填写邮箱地址，选择「Google 连接方式」后点击「使用 Google 登录」或「Google」。Google Workspace 自定义域名也可使用此入口。已有标准 Gmail 密码账号可选择「改用 Google 登录」。

### Google 登录后提示拒绝访问

选择 Gmail API 并完成浏览器登录后，Mailvell 用 `users.getProfile` 核对邮箱。此时出现 HTTP 403 时，先按提示中的原因处理。

- 如果提示 `SERVICE_DISABLED`，请在 [Google Cloud 凭据](https://console.cloud.google.com/apis/credentials) 中找到与 `MAILVELL_GOOGLE_CLIENT_ID` 对应的桌面客户端。保持选中同一个项目，打开 [Gmail API](https://console.cloud.google.com/apis/library/gmail.googleapis.com)，点击「启用」。等待几分钟后重新登录。
- 如果提示缺少 `gmail.modify`，重新授权时允许 Gmail 读写。若组织策略阻止访问，请联系 Workspace 管理员。
- 如果提示频率或配额限制，按 [Gmail API 错误说明](https://developers.google.com/workspace/gmail/api/guides/handle-errors) 等待或检查项目配额。

## Microsoft

1. 在 Microsoft Entra 注册支持组织目录和个人 Microsoft 账号的应用。按[桌面应用注册说明](https://learn.microsoft.com/en-us/entra/identity-platform/scenario-desktop-app-registration)添加移动和桌面平台，系统浏览器的重定向 URI 填 `http://localhost`。回调端口运行时选择，无需客户端密钥。
2. 个人邮箱选择「Outlook.com」，工作或学校邮箱选择「Microsoft 365」。默认的 Microsoft Graph 需要委托权限 [User.Read、Mail.ReadWrite、Mail.Send](https://learn.microsoft.com/zh-cn/graph/permissions-reference) 和 offline_access。登录时核对主邮箱地址并检查收件箱访问，无需开启 IMAP 或 SMTP。
3. 仅在选择「IMAP + SMTP」时，按 [Exchange Online 的 OAuth 指南](https://learn.microsoft.com/en-us/exchange/client-developer/legacy-protocols/how-to-authenticate-an-imap-pop-smtp-application-by-using-oauth) 配置委托权限。Mailvell 请求 `offline_access`、`https://outlook.office.com/IMAP.AccessAsUser.All` 和 `https://outlook.office.com/SMTP.Send`。仅有 Microsoft Graph 的 Mail 权限无法用于这两个协议。
此模式下，个人 Outlook、Hotmail、Live、MSN 邮箱选「Outlook.com」，并在[网页版设置](https://support.microsoft.com/en-us/outlook/pop-imap-and-smtp-settings-for-outlook-com)中开启 IMAP。工作或学校邮箱选「Microsoft 365」。组织需要允许 IMAP、[SMTP AUTH](https://learn.microsoft.com/en-us/exchange/clients-and-mobile-in-exchange-online/authenticated-client-smtp-submission) 和应用授权。策略不允许时请联系管理员，客户端不会回退为密码认证。

## 验证与维护

| 登录入口 | IMAP，TLS 993 | SMTP，STARTTLS 587 |
| --- | --- | --- |
| Google（IMAP + SMTP） | imap.gmail.com | smtp.gmail.com |
| Outlook.com | outlook.office365.com | smtp-mail.outlook.com |
| Microsoft 365 | outlook.office365.com | smtp.office365.com |

浏览器中选择与填写地址一致的账号。Gmail API 模式通过 `users.getProfile` 核对邮箱主地址，不连接 IMAP 或 SMTP。上表中的 IMAP 连接只读打开 INBOX 并验证 SMTP 登录。验证不会发送测试邮件。授权可在账号管理窗口取消，等待上限为三分钟。Gmail 默认发件人由 Google 保存已发送副本。使用 IMAP 的 Microsoft 账号可在「发信与已发送」中调整。

授权过期或被撤销时，在账号管理中选择对应邮箱，点击「重新授权」。需要撤销授权时，在 Google 或 Microsoft 账号的应用权限页面操作。同一后端重新授权保留缓存。更改「Google 连接方式」或「微软连接方式」后点击「重新授权并保存」。仅修改下拉选项不会生效。验证成功后一起保存当前账号的所有修改。单独点击「重新授权」只更新当前连接的凭证，保留尚未保存的表单内容。切换账号会保留各自的修改。重置会恢复当前账号的已保存配置，关闭账号管理时可以选择继续编辑或放弃全部未保存修改。取消、验证失败或配置写入失败会保留原配置。切换前先处理待同步、失败和待归档任务，切换后保留账户 ID 和独立 SMTP 身份，旧协议的缓存和离线操作不会迁移。仅在新配置写入成功后清理原凭证。
