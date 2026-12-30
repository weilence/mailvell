# Getting started

English · [简体中文](getting-started.zh-CN.md) · [Documentation](../README.md)

## Run on Windows x64

Use Go 1.27.3 or later. The project pins MyGo in `go.mod`. There is no installer yet. Other platforms are unverified. Run from the repository root in PowerShell.

```powershell
$env:CGO_ENABLED = '0'
go run .
```

To build `build/windows-amd64/Mailvell.exe`, run

```powershell
go tool mygo build -skip-installer .
```

## First launch

By default Mailvell creates an encryption key in the system keyring. If creation fails on a fresh installation, retry or explicitly choose plaintext storage. Existing encrypted profiles require the original key. See [storage modes and backup](offline.md).

Select **添加邮箱** (Add mailbox) and follow [account setup](accounts.md). The first sync needs network access. Open a message to cache it before going [offline](offline.md). On restart, the default is to resume reading. Change this under **设置 → 阅读与外观 → 启动时**.

## Reading in dark mode

In dark mode, Mailvell adjusts backgrounds, text and borders in HTML messages. If a picture or text looks wrong, open **详情** and select **查看原始配色** to see the sender’s colors. Select **使用深色配色** to resume automatic adjustments. This temporary choice affects only that message. Very long or complex messages may retain their original colors.

## If the reader fails

Reading mail, including cached and plain-text messages, requires the system WebView. On Windows, install or repair the [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) if it is unavailable. On macOS, keep the system WebKit up to date through Software Update. Mailvell tries to restart a failed reader once and offers a manual retry. Individual HTML messages can still fall back to plain text inside the reader.
