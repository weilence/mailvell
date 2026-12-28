# Google 和 Microsoft 邮箱授权

Mailvell 使用系统浏览器登录，开发者需要先注册桌面应用。启动进程从环境读取下列配置，各家可单独配置。不要把凭据放进仓库、命令历史、日志或截图。修改环境变量后，从设置过这些变量的环境重新启动应用。直接从 Finder 启动的应用通常不会继承终端变量。

| 服务 | 进程环境变量 | 应用类型 |
| --- | --- | --- |
| Gmail / Google Workspace | `MAILVELL_GOOGLE_CLIENT_ID` 和桌面凭据中的 `MAILVELL_GOOGLE_CLIENT_SECRET` | Desktop app |
| Outlook.com / Microsoft 365 | `MAILVELL_MICROSOFT_CLIENT_ID` | Mobile and desktop applications，公共客户端 |

## Google

1. 在 Google Cloud 中配置 OAuth 同意屏幕，测试期间添加测试用户。按 [Google 桌面应用指南](https://developers.google.com/identity/protocols/oauth2/native-app) 创建桌面客户端，使用该客户端的 ID 和桌面密钥。桌面客户端无法保证应用密钥保密，授权同时使用 PKCE。
2. [Gmail IMAP 和 SMTP](https://developers.google.com/workspace/gmail/imap/xoauth2-protocol) 使用完整邮件范围 `https://mail.google.com/`。公开分发前需要评估受限范围的审核要求。回调使用 `http://127.0.0.1` 的临时端口。
3. 在「账号管理 → 添加邮箱」填写邮箱地址，点击「Google」。Google Workspace 自定义域名也可使用此入口。已有标准 Gmail 密码账号可选择「改用 Google 登录」。

## Microsoft

1. 在 Microsoft Entra 注册支持组织目录和个人 Microsoft 账号的应用。按[桌面应用注册说明](https://learn.microsoft.com/en-us/entra/identity-platform/scenario-desktop-app-registration)添加移动和桌面平台，系统浏览器的重定向 URI 填 `http://localhost`。回调端口运行时选择，无需客户端密钥。
2. 按 [Exchange Online 的 OAuth 指南](https://learn.microsoft.com/en-us/exchange/client-developer/legacy-protocols/how-to-authenticate-an-imap-pop-smtp-application-by-using-oauth) 配置委托权限。Mailvell 请求 `offline_access`、`https://outlook.office.com/IMAP.AccessAsUser.All` 和 `https://outlook.office.com/SMTP.Send`。仅有 Microsoft Graph 的 Mail 权限无法用于这两个协议。
3. 个人 Outlook、Hotmail、Live、MSN 邮箱选「Outlook.com」，并在[网页版设置](https://support.microsoft.com/en-us/outlook/pop-imap-and-smtp-settings-for-outlook-com)中开启 IMAP。工作或学校邮箱选「Microsoft 365」。组织需要允许 IMAP、[SMTP AUTH](https://learn.microsoft.com/en-us/exchange/clients-and-mobile-in-exchange-online/authenticated-client-smtp-submission) 和应用授权。策略不允许时请联系管理员，客户端不会回退为密码认证。

## 验证与维护

| 登录入口 | IMAP，TLS 993 | SMTP，STARTTLS 587 |
| --- | --- | --- |
| Google | imap.gmail.com | smtp.gmail.com |
| Outlook.com | outlook.office365.com | smtp-mail.outlook.com |
| Microsoft 365 | outlook.office365.com | smtp.office365.com |

浏览器中选择与填写地址一致的账号。Mailvell 只读打开 INBOX 并验证 SMTP 登录，两项都成功才保存，不发送测试邮件。授权可在账号管理窗口取消，等待上限为三分钟。新 OAuth 账号默认由服务商保存已发送副本，可在「发信与已发送」中调整。

授权过期或被撤销时，在账号管理中选择对应邮箱，点击「重新授权」。需要撤销授权时，在 Google 或 Microsoft 账号的应用权限页面操作。重新授权或从标准密码配置切换时保留账户 ID、缓存和独立 SMTP 身份。仅在新配置写入成功后清理原凭证。

## 后续扩展

`internal/mailauth` 管理桌面授权、回调与令牌刷新。`internal/mailcore` 管理邮件服务器预设和 XOAUTH2 认证。两种认证方式共用邮件同步、发送与归档逻辑。当前只请求邮箱访问权限。将来添加联系人或日历时，为每项服务声明独立的权限和目标资源，按需授权，按资源隔离令牌缓存。不要将当前邮件访问令牌发送给其他 API。
