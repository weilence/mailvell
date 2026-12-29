# Accounts and sender identities

English · [简体中文](accounts.zh-CN.md) · [Documentation](../README.md)

## Add a mailbox

Select **添加邮箱**. Automatic setup recognizes 163, 126, yeah.net, QQ, Gmail, Outlook.com, Hotmail, Live, MSN, iCloud and Yahoo Mail. Choose **手动设置** for custom hosts, ports, encryption and credentials. Enable IMAP and SMTP for password accounts. Use an app password or authorization code if required. Verification sends no test message.

## Browser sign-in

[Configure OAuth](oauth.md) for Google, Outlook.com or Microsoft 365. For Outlook.com and Microsoft 365, select **微软连接方式 → Microsoft Graph（推荐）**. Existing IMAP accounts keep their settings until you choose **重新授权并保存**. Graph indexes the folders in your primary mailbox, including Junk Email and Deleted Items. Each folder syncs independently. Moving a message preserves its cached body. The separate Exchange Online Archive mailbox is unavailable. Graph saves sent mail automatically for the default sender. For independent SMTP senders, confirm that the SMTP provider saves copies before sending.

Under **Google 连接方式** choose Gmail API (default) or IMAP + SMTP. Standard Gmail password accounts can use **改用 Google 登录**. Resolve pending or failed changes and sent copies first. **重新授权并保存** saves all edits after verification. **重新授权** alone only refreshes credentials. Each protocol has a separate cache. Switching back can reuse an existing cache.

## Add a sender

Open **账号管理** beside **邮箱**, select the mailbox and choose **添加发件身份**. Enter the address, optional name, independent SMTP credentials and sent-copy preference. The sender shares the mailbox inbox. Replies prefer matching recipient addresses, with the default sender breaking ties.

Attachments may total 18 MiB and the encoded message may reach 25 MiB. Gmail presets and new OAuth accounts default to provider-managed sent copies. If submission is uncertain, check before resending. For a missing copy after acceptance use **仅重试归档** (retry archiving only).

## Remove an account

In **账号管理**, select the saved mailbox, choose **删除账号**, check the address and select **确认删除**. Finish sending, resolve queued changes and archive pending sent copies first.

Mailvell removes the mailbox, its sender identities, credentials, sender image permissions and cached mail from this device. Server mail stays intact. Local drafts and their attachments remain available. Choose a new sender before sending them. If you removed the last mailbox, add one first.
