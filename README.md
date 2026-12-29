# Mailvell

English · [简体中文](README.zh-CN.md)

Mailvell is a native desktop email client built with Go and MyGo. It lets you manage multiple mailboxes, choose which address to send from, and read cached mail offline. The interface is currently in Simplified Chinese.

**Early MVP.** Mailvell is not ready for production use. Local data formats may change between versions. You may need to add your accounts again or rebuild the cache.

## What works today

- Resume reading from the local cache after a restart. You can also start in the inbox or reopen the last folder without displaying a message. Startup preferences live in `layout.json` and reading positions in `session.json` next to the account configuration. Existing accounts need no changes.
- Sync mail over IMAP and send via SMTP. Each account can have extra sender identities with their own SMTP settings and credentials, all sharing one inbox.
- Group replies into email threads using standard headers, read each thread continuously in the reading pane, reply to mailing lists, and search cached messages in the current folder. Mark messages as read or unread, move them, or archive them offline. Mailvell syncs those changes when you reconnect.
- Compose, reply, and forward with attachments. Unsent drafts are saved locally and reopen on startup.
- Read styled HTML and embedded CID images. Allow remote images for one cached message or by sender within an account. Message permissions survive restarts until the cached body is removed or replaced. No account reconfiguration is needed for this change. Earlier direct, SOCKS and HTTPS proxy settings need to be replaced with system settings or an HTTP proxy specified by IP and port.

## Run from source

Windows (x64) has been tested. Other platforms are unverified. There is no release installer yet.

Install Go 1.27.3 or later. The project pins MyGo in `go.mod`. Open PowerShell in the repository root and start Mailvell with the following commands.

```powershell
$env:CGO_ENABLED = '0'
go run .
```

The following command builds `build/windows-amd64/Mailvell.exe`.

```powershell
go tool mygo build -skip-installer .
```

On first launch, select **添加邮箱** (Add mailbox). Your provider must allow IMAP and SMTP access. Use an app password or authorization code if required. Gmail, Outlook.com and Microsoft 365 support browser sign-in after [OAuth client configuration](docs/oauth.md). Enter your email address and select the provider. Existing password accounts and independent SMTP identities continue to work.

**Local privacy.** Mailvell stores credentials in the system keyring. It does not encrypt cached mail or local drafts. Drafts are saved only on this device, so back them up before clearing local data.

## Documentation (in Chinese)

[Development and testing](docs/development.md) · [Interaction design](docs/interaction.md) · [Storage and offline reading](docs/storage.md) · [Roadmap](docs/roadmap.md)

## License

[MIT](LICENSE)
