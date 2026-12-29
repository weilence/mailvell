# Mailvell

English · [简体中文](README.zh-CN.md)

Mailvell is a native desktop email client built with Go and MyGo. It lets you manage multiple mailboxes, choose which address to send from, and read cached mail offline. The interface is currently in Simplified Chinese.

**Early MVP.** Mailvell is not ready for production use. Local data formats may change between versions. You may need to add your accounts again or rebuild the cache.

## What works today

- Resume reading from the local cache after a restart. You can also start in the inbox or reopen the last folder without displaying a message. Startup preferences live in `layout.json` and reading positions in `session.json` next to the account configuration. Existing accounts need no changes.
- Expand nested IMAP folders and Gmail labels in the sidebar. The arrow expands a branch, and the folder name opens the mailbox. Mailvell remembers expanded branches locally. Drag folders within the same group to customize their order locally. Right-click a folder to restore the default order.
- Google sign-in defaults to the Gmail API for labels, threads, history sync and sending. Gmail API accounts store one summary and body per message across labels. All Mail and Inbox query the same local index. Existing Gmail API accounts rebuild their label index on sync without signing in again. Search stays local until you explicitly run a Gmail search. Google accounts can also use IMAP and SMTP with browser sign-in or an app password. When IMAP advertises X-GM-EXT-1 and exposes a selectable All Mail mailbox, the first successful sync rebuilds the local index using shared Gmail message IDs. Spam and Trash are read separately. No account reconfiguration is required. Other providers use IMAP and SMTP. Each account can have extra sender identities with their own SMTP settings and credentials, all sharing one inbox.
- Group replies into email threads using standard headers, read each thread continuously in the reading pane, reply to mailing lists, and search cached messages in the current folder. Mark messages as read or unread, move them, or archive them offline. Mailvell syncs those changes when you reconnect.
- Compose, reply, and forward with attachments. Unsent drafts are saved locally and reopen on startup.
- Read styled HTML and embedded CID images. Allow remote images for one cached message or by sender within an account. Message permissions survive restarts until the cached body is removed or replaced. No account reconfiguration is needed for this change. Earlier direct, SOCKS and HTTPS proxy settings need to be replaced with system settings or an HTTP proxy specified by IP and port.

## Run from source

Windows (x64) has been tested. Other platforms are unverified. There is no release installer yet.

Reading mail, including cached and plain-text messages, requires the system WebView. On Windows, install or repair the [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) if it is unavailable. On macOS, keep the system WebKit up to date through Software Update. Mailvell tries to restart a failed reader once and offers a manual retry. Individual HTML messages can still fall back to plain text inside the reader.

Install Go 1.27.3 or later. The project pins MyGo in `go.mod`. Open PowerShell in the repository root and start Mailvell with the following commands.

```powershell
$env:CGO_ENABLED = '0'
go run .
```

The following command builds `build/windows-amd64/Mailvell.exe`.

```powershell
go tool mygo build -skip-installer .
```

On first launch, select **添加邮箱** (Add mailbox). For password accounts, your provider must allow IMAP and SMTP access. Use an app password or authorization code if required. Gmail, Outlook.com and Microsoft 365 support browser sign-in after [OAuth client configuration](docs/oauth.md). Enter your email address and select the provider. Under **Google 连接方式**, select Gmail API (enable it in Google Cloud) or IMAP + SMTP (requires full mail access). Existing Google accounts can switch with **重新授权并保存**. Standard Gmail app-password accounts can choose **改用 Google 登录**. Finish pending operations and sent-copy uploads first. Successful verification saves all edits to that mailbox. **重新授权** alone updates credentials and leaves pending edits in the form. Each protocol keeps a separate local index, which can be reused when switching back. Independent SMTP identities remain available.

**Local privacy.** Mailvell stores credentials in the system keyring. It does not encrypt cached mail or local drafts. Drafts are saved only on this device, so back them up before clearing local data.

## Documentation (in Chinese)

[Development and testing](docs/development.md) · [Interaction design](docs/interaction.md) · [Storage and offline reading](docs/storage.md) · [Roadmap](docs/roadmap.md)

## License

[MIT](LICENSE)
