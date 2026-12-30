# 快速开始

[English](getting-started.md) · 简体中文 · [文档导航](../README.zh-CN.md)

## 在 Windows x64 上运行

安装 Go 1.27.3 或更高版本。MyGo 版本由 `go.mod` 固定。暂无安装包，其他平台尚未验证。在仓库根目录打开 PowerShell。

```powershell
$env:CGO_ENABLED = '0'
go run ./cmd/mailvell-desktop
```

构建 `build/windows-amd64/mailvell-desktop.exe` 时运行以下命令。

```powershell
go tool mygo build -skip-installer .
if ($LASTEXITCODE -ne 0) { throw "Desktop build failed" }
Move-Item build/windows-amd64/Mailvell.exe build/windows-amd64/mailvell-desktop.exe -Force
go build -o build/windows-amd64/mailvell.exe ./cmd/mailvell
```

## 首次启动

首次启动时，Mailvell 默认在系统钥匙串中创建加密密钥。新安装创建失败时可以重试，也可以确认使用明文存储。已有加密数据必须先用原密钥解锁。详见[存储模式与备份](offline.zh-CN.md)。

点击「添加邮箱」，按[账户配置](accounts.zh-CN.md)完成验证。首次同步需要联网。准备[离线使用](offline.zh-CN.md)前打开需要缓存的邮件。重启后默认继续阅读，可在「设置 → 阅读与外观 → 启动时」修改。

## 本地命令行

在「设置 → 邮件隐私」启用命令行访问，再为目标邮箱点击「允许查询」。停用总开关会保留选择。撤销某个邮箱的查询权限后，该邮箱的旧邮件 ID 也无法使用。查询时可关闭桌面应用，加密模式仍需要系统钥匙串解锁。

```powershell
go run ./cmd/mailvell account list --json
go run ./cmd/mailvell mail search "invoice" --limit 5 --json
go run ./cmd/mailvell skills get search
```

将搜索结果的 ID 传给 `mail read <ID> --json`。查询只覆盖本地索引，正文未缓存时请先在桌面端打开邮件。把 CLI 加入 PATH 后，可用 `mailvell install-skills --target codex` 或 `--target claude` 安装用户级入口，追加 `--project` 则安装到当前项目。所有调用者共享授权，外部 AI 服务可能接收命令输出。不要向不可信程序授予本机文件或钥匙串访问权限。

## 深色阅读

深色主题下，Mailvell 会调整 HTML 邮件的背景、文字和边框。若图片或文字显示不合适，展开该封邮件的「详情」，点击「查看原始配色」。点击「使用深色配色」可恢复自动调整。切换只对当前邮件临时生效。特别长或复杂的邮件可能保留原配色。

## 阅读器故障

所有正文，包括纯文本和已缓存邮件，都需要系统 WebView。阅读器失败时自动重建一次，之后可点击「重试阅读器」。Windows 请安装或修复 [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)，macOS 请通过系统更新升级 WebKit。单封 HTML 邮件可以在阅读器内回退到纯文本。
