# Mailvell

English · [简体中文](README.zh-CN.md)

Mailvell is a native desktop email client built with Go and MyGo for Windows and macOS. It lets you manage multiple mailboxes, choose which address to send from, and read cached mail offline. The interface is currently in Simplified Chinese.

**Early MVP.** Mailvell is not ready for production use. Local data formats may change between versions. You may need to add your accounts again or rebuild the cache.

## Features

- Remove a mailbox and its cached mail from this device while keeping drafts and server mail.
- Manage multiple accounts with independent SMTP sender identities. Google sign-in defaults to the Gmail API. New Outlook.com and Microsoft 365 accounts default to Microsoft Graph. IMAP and SMTP remain available. Graph syncs changes per folder and keeps one local copy per message across moves. Existing IMAP accounts can switch in account settings after signing in again.
- Pin folders, filter the current folder’s cache, and mark several messages read or unread at once. Move or archive individual messages offline. Changes sync when you reconnect.
- Reply or forward in the reading pane, or compose in a separate window with attachments. Find local drafts in each account’s **草稿箱** (Drafts) or resume a reply from the original message. Save multiple attachments to a folder or export them as a ZIP file. Remote images are blocked by default. Choose strict, smart or unrestricted tracker handling per account under **设置 → 邮件隐私**. External stylesheets and remote fonts each require separate opt-in. The local database caches eligible images across restarts. Clear them per account under **设置 → 存储与缓存**. No account reset is needed.
- Allow specific accounts under **设置 → 邮件隐私** to search and read cached mail from the standalone CLI. Run `go run ./cmd/mailvell --help` for commands.

## Run from source

Windows x64 has been tested. Other platforms are unverified. There is no installer yet. Install Go 1.27.3 or later and [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) for reading mail, including plain text and cached messages. From the repository root in PowerShell, run

```powershell
$env:CGO_ENABLED = '0'
go run ./cmd/mailvell-desktop
```

Select **添加邮箱** (Add mailbox). Browser sign-in requires [OAuth configuration](docs/guide/oauth.md). See [Getting started](docs/guide/getting-started.md) for build and recovery steps.

[Add saved mailboxes or transfer encrypted account settings](docs/guide/accounts.md#add-mailboxes-on-another-device) in **账号管理**. New mailbox credentials may sync through the OS. Existing local-only entries are not automatically shared.

**Privacy.** Local mail, drafts and settings are encrypted by default. The system keyring protects the master key and login credentials in encrypted mode. Plaintext mode runs without a keyring and stores credentials in `plain-v1/credentials.json`. Passwords can reference environment variables. Change encryption under **设置 → 存储与缓存**. Mailvell restarts and migrates the current profile. [Storage modes and backup](docs/guide/offline.md).

## Documentation

[Documentation index](docs/README.md) · [Accounts](docs/guide/accounts.md) · [Contributing (Chinese)](docs/development/contributing.md) · [Roadmap (Chinese)](docs/roadmap.md)

## License

Mailvell code is licensed under [MIT](LICENSE). The bundled filters have separate licenses. [EasyPrivacy rules](resources/tracking/easyprivacy/rules.txt) adapted from The EasyList authors are distributed under [CC BY-SA 3.0](https://creativecommons.org/licenses/by-sa/3.0/). [Trocker rules](resources/tracking/trocker/rules.txt) use [Apache 2.0](resources/tracking/trocker/LICENSE.txt).
