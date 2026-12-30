# Offline reading and backup

English · [简体中文](offline.zh-CN.md) · [Documentation](../README.md)

## Before disconnecting

After a restart, folders that were empty at the last sync still appear empty. Mailvell checks for new mail in the background when online. A manual refresh still shows progress.

Check the offline count at the bottom of the list. A cached subject or search result does not guarantee that the body is available. Search covers the current folder and returns up to 200 local matches. Only an explicit Gmail search sends your query to Google (up to 100 results).

Select a web link in a plain text or HTML message to open it in your default browser. Mailvell also recognizes addresses such as `www.example.org` and `example.org/docs` and uses HTTPS for them. Right-click a link to copy its address.

## Attached messages

Select **邮件附件** to expand or collapse a message. Mailvell previews one level and blocks remote images inside the preview. Choose **另存为 .eml** to keep the original message with all its attachments.

## Remote images and proxies

Smart mode already permits ordinary images, so there is no **加载图片** button. If downloads fail, select **重试加载** to retry only failed images. All platforms allow common Fake-IP addresses such as `198.18.0.0/15` and shared addresses in `100.64.0.0/10`. Internal services using these ranges may receive requests. The VPN controls the final destination. If a domain resolves to both an allowed IPv4 address and a local IPv6 address in `fc00::/7`, Mailvell skips the blocked IPv6 address and uses IPv4.

Remote images are blocked by default. Permission can apply to one message or one sender in this account. Removing or replacing the body clears message permission. Loading images may reveal your IP address and reading time. Mailvell downloads permitted images locally and blocks loopback, link-local and standard private address ranges.

Remote and embedded CID images support static SVG logos. Common bitmap formats embedded in SVGs can display. Mailvell strips external image layers and SMIL animations and rejects SVGs containing scripts.

Under **设置 → 邮件隐私 → 远程图片**, select a mode and click **保存** for that account. The change applies to open messages immediately. **严格保护** (default) requires permission. **智能加载** loads ordinary images automatically. Both block suspected trackers. **全部加载** also loads suspected trackers automatically. Returning to strict mode restores the existing message and sender permissions.

Once a conversation appears, expanded messages may load remote images according to your settings, even before you scroll to them. Collapsed messages do not request images. Loading images alone does not mark a message as read.

Fresh images can be reused within an account, including after a restart. An expired image may trigger a request to check for changes. Static image URLs without a query or explicit lifetime may be reused for up to ten minutes. Tracker images are never cached. Use **设置 → 存储与缓存 → 清除图片缓存** to clear one account’s image cache. This leaves message bodies and permissions in place.

Under **设置 → 邮件隐私**, select **允许外部样式表** or **允许远程字体** for an account and save. Both are off by default and each can reveal your IP and reading time even in strict mode. Images in a stylesheet still require image permission. Stylesheets and fonts require a network connection when a message is reopened.

When blocking is enabled, Mailvell checks images locally using built-in checks and selected EasyPrivacy and Trocker rules shipped with the app. These checks also apply to redirects. Select **详情** to review blocked images by domain and purpose. Choose **允许加载** to load only the selected group once. If several groups are listed, **全部加载** loads all the images listed in this dialog for this message only. The exception expires when you close the message. Ordinary images can still reveal when you read mail.

For known uses, such as GitHub notification read status, select **官方说明** to open the provider’s documentation without allowing the image. Open the menu next to **允许加载**, choose **始终允许此来源（所有用途）** and confirm to allow all tracking images matching this account, sender and exact image host. Sender addresses can be spoofed. Remove the exception under **设置 → 邮件隐私 → 允许跟踪图片的来源**. This exception does not grant permission to load remote images.

In **网络与代理**, enter an HTTP proxy IP and port or use system settings. System mode reads static HTTP proxy settings on macOS and Windows and the HTTP_PROXY, HTTPS_PROXY and NO_PROXY environment variables on Linux. On Windows, system mode may connect directly if only automatic discovery is enabled. Configure a manual proxy if you rely on automatic discovery or scripts. Mailvell resolves image hosts locally. The proxy must support CONNECT to the target IP and port. A failed proxy connection never falls back to a direct connection.

## Pending changes

Read flags, moves, archiving and deletion update locally. **待同步** shows pending changes. Temporary failures retry in order. For a permanent conflict, review the reason and choose **重试** (retry) or **放弃未同步** (discard local changes and refresh from the server).

## Per-account cache

Open **设置 → 存储与缓存**. Automatic prefetch covers 7, 30, 90 (default), 180 or 365 days. Turning it off still allows caching on demand. The compressed body limit is 64 MiB, 512 MiB, 1 GiB, 2 GiB, 5 GiB (default) or 10 GiB per account. Lowering it can evict bodies immediately. Each account counts shared objects once. Search text, previews, drafts and pending sent copies are outside this limit. Changing the incoming server or login separates the old cache.

## Sync and autosave

In **设置 → 同步与自动保存**, leave fields blank for defaults. Use **保存并应用** to apply or **恢复默认** to reset. Times are in seconds except for draft saving.

| Setting | Default | Range |
| --- | --- | --- |
| Inbox check with IDLE | 900 | 30–86400 |
| Inbox polling without IDLE | 60 | 5–86400 |
| Current folder | 60 | 5–86400 |
| Other folders | 900 | 10–86400 |
| Folder list | 900 | 10–86400 |
| IDLE duration | 1200 | 30–1680 |
| Initial / maximum backoff | 5 / 300 | 1–3600 / 1–86400 |
| Sync timeout | 180 | 5–1800 |
| Draft delay (ms) | 800 | 100–60000 |

The sync timeout starts when a job begins and includes connection setup. Jobs for the same account run one at a time. Time spent waiting in the queue is separate.

## Drafts and sent copies

Drafts and attachments are local only. Reopening a draft never sends it. Re-select the sender if the account or identity changed. A crash may lose recent edits. If storage fails, drafts cannot be saved. After a successful submission use **仅重试归档** to retry only the sent copy. A crash between acceptance and saving the copy can leave it unavailable.

## Local encryption

Encryption is on by default. If key creation fails on a new installation, check macOS Keychain, Windows Credential Manager or Linux Secret Service. Retry or explicitly confirm **使用明文存储**. If an existing encrypted profile is locked, restore access to the original key before changing modes.

**Plaintext mode runs without a system keyring.** Programs that can read local files can read mail, drafts, attachments and settings and may gain mailbox access. The configuration directory’s `plain-v1/credentials.json` holds IMAP and SMTP passwords or app codes, including independent senders, and OAuth refresh tokens. Keep the directory writable so Mailvell can replace the file on token rotation. Access tokens stay in memory. Earlier plaintext development builds using temporary or keyring logins require signing in again.

- Set `MAILVELL_STORAGE_MODE=plain` on first launch to skip key creation and confirmation. The default is `encrypted`. Existing profiles ignore this variable. The desktop app still needs a graphical session.
- In plaintext mode, enter `env:MAILVELL_SECRET_WORK_PASSWORD` in a password or app code field. Supply `MAILVELL_SECRET_WORK_PASSWORD` to the process. Names must start with `MAILVELL_SECRET_` followed by letters, digits or underscores. Only the name is saved. An unset or empty variable blocks login. Restart after changing the launch environment. Refresh tokens cannot use environment references.
- On Linux use a dedicated user. New configuration directories use `0700` and credential files use `0600`. Restrict access to the process environment, files and backups.
- Enabling encryption copies current password values to the keyring and drops variable references. Disabling encryption writes active credentials to disk in plaintext. Historical keyring entries are retained.

In **设置 → 存储与缓存**, select **开启加密** or **关闭加密**. Save drafts and allow space for a complete copy. Confirmation restarts Mailvell immediately. Migration runs before synchronization and preserves accounts. If copying fails, retry or select **取消迁移并打开原数据**. The previous working copy is deleted after a successful switch. This does not securely erase disk traces or change external backups.

## If the local profile is locked

First check the OS account and unlock its keyring. The startup window offers three choices.

- **恢复** retries after the original master key is available or opens a previous Mailvell backup directory containing `config` and `cache`. Mailvell validates a copy and archives the current files before switching. Choose only trusted backups from the same version. Account transfer files use a separate import flow.
- **备份并重新开始** requires confirmation. Mailvell checks the new key and prepares an empty database before moving the original directories into a dated `backup-*` folder under the configuration root. The two directories must be on the same volume. Open the backup folder or enter the new encrypted profile and add your accounts again.
- **退出** leaves the data in place. Canceling the confirmation also leaves the profile intact.

**The backup still requires its original master key.** Without it, local drafts and pending sent copies remain inaccessible. Starting fresh leaves server mail and saved mailbox credentials intact.

## Windows files and backup

These paths show encrypted storage. For plaintext storage replace `vault-v1` with `plain-v1` and omit `keyref`. Include the configuration root’s `storage-mode` file if present.

- `%APPDATA%\mailvell\vault-v1` contains keyref (the key reference), mailboxes.json (accounts and preferences), layout.json (appearance) and session.json (reading position).
- `%LOCALAPPDATA%\Mailvell\vault-v1` holds mail.db, SQLite side files, compressed messages, drafts, pending changes and sent copies. Include any cache-v6 subdirectory.
- Windows Credential Manager stores the local master key and account credentials. The JSON files, database, WAL and compressed messages are encrypted. Files you export are outside this protection.

On macOS the two directories are under `~/Library/Application Support/mailvell` and `~/Library/Caches/Mailvell`. Linux uses `$XDG_CONFIG_HOME/mailvell` and `$XDG_CACHE_HOME/Mailvell` (normally `~/.config/mailvell` and `~/.cache/Mailvell`). Include the `vault-v1` subdirectory in each case.

Add mailboxes and sending identities again when upgrading from the older plaintext layout that predates storage modes. Mailvell leaves old files unencrypted in their original locations. Preserve any local drafts and pending sent copies before removing old files.

Exit all instances and copy both directories in full for the same version. Never remove the database or WAL separately. Restoring an encrypted profile requires both keyref and the original keyring entry. A file backup alone cannot recover encrypted drafts. If unlocking fails, check the original OS account and unlock its keyring. Never replace the key reference. There is no recovery password. Clearing the entire cache directory deletes local drafts and may lose the only sent copy. It does not delete remote mail. See [account setup](accounts.md).
