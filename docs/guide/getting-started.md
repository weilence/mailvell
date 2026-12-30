# Getting started

English · [简体中文](getting-started.zh-CN.md) · [Documentation](../README.md)

## Run on Windows x64

Use Go 1.27.3 or later. The project pins MyGo in `go.mod`. There is no installer yet. Other platforms are unverified. Run from the repository root in PowerShell.

```powershell
$env:CGO_ENABLED = '0'
go run ./cmd/mailvell-desktop
```

To build `build/windows-amd64/mailvell-desktop.exe`, run

```powershell
go tool mygo build -skip-installer .
if ($LASTEXITCODE -ne 0) { throw "Desktop build failed" }
Move-Item build/windows-amd64/Mailvell.exe build/windows-amd64/mailvell-desktop.exe -Force
go build -o build/windows-amd64/mailvell.exe ./cmd/mailvell
```

## First launch

By default Mailvell creates an encryption key in the system keyring. If creation fails on a fresh installation, retry or explicitly choose plaintext storage. Existing encrypted profiles require the original key. See [storage modes and backup](offline.md).

Select **添加邮箱** (Add mailbox) and follow [account setup](accounts.md). The first sync needs network access. Open a message to cache it before going [offline](offline.md). On restart, the default is to resume reading. Change this under **设置 → 阅读与外观 → 启动时**.

## Local CLI

In **设置 → 邮件隐私**, select **启用命令行访问**, then **允许查询** for each mailbox. Disabling the master switch keeps your choices. Revocation also blocks old message IDs. The desktop app can be closed. Encrypted data still requires the system keyring.

```powershell
go run ./cmd/mailvell account list --json
go run ./cmd/mailvell mail search "invoice" --limit 5 --json
go run ./cmd/mailvell skills get search
```

Pass a result ID to `mail read <ID> --json`. Searches cover the local index only. Open missing bodies in the desktop app first. With the CLI on PATH, run `mailvell install-skills --target codex` or `--target claude` for your user, or add `--project` for the current project. All callers share access. External AI services may receive command output. Restrict access to local files and the system keyring.

## Reading in dark mode

In dark mode, Mailvell adjusts backgrounds, text and borders in HTML messages. If a picture or text looks wrong, open **详情** and select **查看原始配色** to see the sender’s colors. Select **使用深色配色** to resume automatic adjustments. This temporary choice affects only that message. Very long or complex messages may retain their original colors.

## If the reader fails

Reading mail, including cached and plain-text messages, requires the system WebView. On Windows, install or repair the [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) if it is unavailable. On macOS, keep the system WebKit up to date through Software Update. Mailvell tries to restart a failed reader once and offers a manual retry. Individual HTML messages can still fall back to plain text inside the reader.
