# Google and Microsoft sign-in

English · [简体中文](oauth.zh-CN.md) · [Documentation](../README.md)

Register a desktop application for each provider you use. Supply the following variables to the process and restart Mailvell from that environment. Finder may not inherit terminal variables. Keep credentials out of the repository, shell history, screenshots and logs.

| Provider | Environment variables | Application type |
| --- | --- | --- |
| Gmail / Google Workspace | `MAILVELL_GOOGLE_CLIENT_ID` and `MAILVELL_GOOGLE_CLIENT_SECRET` | Desktop app |
| Outlook.com / Microsoft 365 | `MAILVELL_MICROSOFT_CLIENT_ID` | Mobile and desktop applications (public client) |

## Google

1. Configure consent and test users. Create a [desktop client](https://developers.google.com/identity/protocols/oauth2/native-app) and use its ID and secret. Mailvell uses PKCE and a temporary port on `http://127.0.0.1`.
2. For the default Gmail API option, [enable Gmail API](https://console.cloud.google.com/apis/library/gmail.googleapis.com) in the same project. [gmail.modify](https://developers.google.com/workspace/gmail/api/auth/scopes) allows reading, changing and sending mail without permanent deletion bypassing Trash. Review restricted scope requirements before distribution.
3. IMAP + SMTP uses [XOAUTH2](https://developers.google.com/workspace/gmail/imap/xoauth2-protocol) with full `https://mail.google.com/` access. An app password is also an option.
4. In **账号管理 → 添加邮箱**, enter your address, choose **Google 连接方式** and sign in with Google. This also works for Workspace custom domains.

### Access denied after sign-in

For HTTP 403 during `users.getProfile`, check the reason. For `SERVICE_DISABLED`, find the desktop client in [Credentials](https://console.cloud.google.com/apis/credentials), enable Gmail API in that project and retry after a few minutes. For missing gmail.modify, grant read and write access again. Ask the Workspace administrator about policy blocks. For rate limits see [Gmail API errors](https://developers.google.com/workspace/gmail/api/guides/handle-errors).

## Microsoft

1. [Register a desktop app](https://learn.microsoft.com/en-us/entra/identity-platform/scenario-desktop-app-registration) for organizational and personal accounts. Set the redirect to `http://localhost` with a runtime port and no secret.
2. Choose Outlook.com for personal accounts or Microsoft 365 for work or school. For **Microsoft Graph** (default), grant delegated [User.Read, Mail.ReadWrite and Mail.Send](https://learn.microsoft.com/en-us/graph/permissions-reference) and request offline_access. Mailvell checks the primary address and inbox through Graph. IMAP and SMTP are optional.
3. Only for **IMAP + SMTP**, grant [delegated Exchange permissions](https://learn.microsoft.com/en-us/exchange/client-developer/legacy-protocols/how-to-authenticate-an-imap-pop-smtp-application-by-using-oauth) for `offline_access`, `https://outlook.office.com/IMAP.AccessAsUser.All` and `https://outlook.office.com/SMTP.Send`. Graph mail permissions alone do not cover these protocols.
For this option, personal Outlook, Hotmail, Live and MSN users should [enable IMAP](https://support.microsoft.com/en-us/outlook/pop-imap-and-smtp-settings-for-outlook-com). Choose Microsoft 365 for work or school. Ask the administrator to allow IMAP, [SMTP AUTH](https://learn.microsoft.com/en-us/exchange/clients-and-mobile-in-exchange-online/authenticated-client-smtp-submission) and consent. There is no password fallback.

## Verification and renewal

| Provider | IMAP，TLS 993 | SMTP，STARTTLS 587 |
| --- | --- | --- |
| Google (IMAP + SMTP) | imap.gmail.com | smtp.gmail.com |
| Outlook.com | outlook.office365.com | smtp-mail.outlook.com |
| Microsoft 365 | outlook.office365.com | smtp.office365.com |

Choose the same address in the browser. Gmail API checks the primary address via users.getProfile. IMAP accounts open INBOX read-only and verify SMTP login. No test message is sent. Cancel in **账号管理** or wait up to three minutes. IMAP sent-copy preferences are under **发信与已发送**.

Use **重新授权** to renew credentials. To revoke access, visit the provider’s permissions page. See [account setup](accounts.md) before changing protocols. Switching retains the account ID and senders. Pending operations do not transfer. Cancelled or failed changes leave the previous configuration intact.
