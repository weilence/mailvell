# Accounts and sender identities

English · [简体中文](accounts.zh-CN.md) · [Documentation](../README.md)

## Add a mailbox

Select **添加邮箱**. Automatic setup recognizes 163, 126, yeah.net, QQ, Gmail, Outlook.com, Hotmail, Live, MSN, iCloud and Yahoo Mail. Choose **手动设置** for custom hosts, ports, encryption and credentials. Enable IMAP and SMTP for password accounts. Use an app password or authorization code if required. Verification sends no test message.

## Add mailboxes on another device

In encrypted mode, the welcome screen suggests saved mailboxes on first launch. Skip or select any subset. Later, choose **从已保存的邮箱添加** on the welcome screen or in **账号管理**. Only mailboxes missing on this device appear. Check the servers and usernames before confirming. Verification opens the inbox read-only and signs in to SMTP without sending mail.

- Newly saved mailbox passwords, app passwords and connection details can roam through the OS. macOS requires a signed app with keychain access and iCloud Keychain on the same Apple Account. Windows roaming depends on profile policy and may be local only. Unsigned development builds may only support local storage. Existing local entries stay local.
- For Windows to Mac transfers or when roaming is unavailable, open **账号管理 → 加密配置迁移**. Enter and confirm a transfer password of at least 12 characters. Select **导出加密配置** and choose a new filename. The file contains all password-based mailboxes, their independent senders, display names, server settings, sent-copy preferences and credentials. Keep the file and password separate.
- On the destination, enter the password on the same page, select **选择文件并解密**, review the servers and select mailboxes to add. Only import trusted files. Existing mailboxes are skipped. The file is a snapshot. Mail syncs again from the server. Sign in to OAuth accounts again and recreate their independent senders. Drafts, caches, device preferences and local encryption keys stay on the original device.
- Plaintext mode disables discovery and encrypted account transfer. Switching modes retains existing system credentials.

## Browser sign-in

[Configure OAuth](oauth.md) for Google, Outlook.com or Microsoft 365. For Outlook.com and Microsoft 365, select **微软连接方式 → Microsoft Graph（推荐）**. Existing IMAP accounts keep their settings until you choose **重新授权并保存**. Graph indexes the folders in your primary mailbox, including Junk Email and Deleted Items. Each folder syncs independently. Moving a message preserves its cached body. The separate Exchange Online Archive mailbox is unavailable. Graph saves sent mail automatically for the default sender. For independent SMTP senders, confirm that the SMTP provider saves copies before sending.

Under **Google 连接方式** choose Gmail API (default) or IMAP + SMTP. Standard Gmail password accounts can use **改用 Google 登录**. Resolve pending or failed changes and sent copies first. **重新授权并保存** saves all edits after verification. **重新授权** alone only refreshes credentials. Each protocol has a separate cache. Switching back can reuse an existing cache.

## Add a sender

Open **账号管理** beside **邮箱**, select the mailbox and choose **添加发件身份**. Enter the address, optional name, independent SMTP credentials and sent-copy preference. The sender shares the mailbox inbox. Replies prefer matching recipient addresses, with the default sender breaking ties.

Attachments may total 18 MiB and the encoded message may reach 25 MiB. Gmail presets and new OAuth accounts default to provider-managed sent copies. If submission is uncertain, check before resending. For a missing copy after acceptance use **仅重试归档** (retry archiving only).

## Remove an account

In **账号管理**, select the saved mailbox, choose **删除账号**, and check the address. For discoverable mailboxes, **仅从本机移除** keeps the shared login available for reuse. **同时删除同步凭证** can prevent sign-in on other devices using the same credentials. For other accounts select **确认删除**. Finish sending, resolve queued changes and archive pending sent copies first.

Mailvell removes the mailbox, its sender identities, local-only credentials, sender image permissions and cached mail from this device. Server mail stays intact. Local drafts and their attachments remain available. Choose a new sender before sending them. If you removed the last mailbox, add one first.
