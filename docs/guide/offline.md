# Offline reading and backup

English · [简体中文](offline.zh-CN.md) · [Documentation](../README.md)

## Before disconnecting

After a restart, folders that were empty at the last sync still appear empty. Mailvell checks for new mail in the background when online. A manual refresh still shows progress.

Check the offline count at the bottom of the list. A cached subject or search result does not guarantee that the body is available. Search covers the current folder and returns up to 200 local matches. Only an explicit Gmail search sends your query to Google (up to 100 results).

Select a web link in a plain text or HTML message to open it in your default browser. Mailvell also recognizes addresses such as `www.example.org` and `example.org/docs` and uses HTTPS for them. Right-click a link to copy its address.

## Attached messages

Select **邮件附件** to expand or collapse a message. Mailvell previews one level and blocks remote images inside the preview. Choose **另存为 .eml** to keep the original message with all its attachments.

## Remote images and proxies

Remote images are blocked by default. Permission can apply to one message or one sender in this account. Removing or replacing the body clears message permission. Loading images may reveal your IP address and reading time. Use system settings or specify an HTTP proxy by IP and port. Replace any previous direct, SOCKS or HTTPS proxy configuration. Invalid proxy settings block remote resources in the reader.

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

## Windows files and backup

- `%APPDATA%\mailvell` contains mailboxes.json (accounts and preferences), layout.json (appearance) and session.json (reading position).
- `%LOCALAPPDATA%\Mailvell` holds mail.db, SQLite side files, compressed messages, drafts, pending changes and sent copies. Include any cache-v6 subdirectory.
- Windows Credential Manager holds credentials. Mail and drafts on disk are unencrypted and can include Bcc details.

Exit all instances and copy both directories in full for the same version. Never remove the database or WAL separately. Reconfigure credentials on the destination system. Clearing the entire cache directory deletes local drafts and may lose the only sent copy. It does not delete remote mail. See [account setup](accounts.md).
