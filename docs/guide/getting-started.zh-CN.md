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

## 浏览、筛选和回复

- 点击列表标题旁的图钉，把当前文件夹加入「常用」。折叠侧栏后，点击账户头像仍能选择目录。可拖动分隔线调整栏宽，列表默认使用「标准」密度，可在「设置 → 阅读与外观」切换为「舒适」或「紧凑」。
- 按 Ctrl+K（macOS 使用 ⌘K）搜索当前文件夹的缓存。打开「筛选邮件」可组合发件人、收件人、主题、未读、有附件和今天。清除关键词和条件可返回原列表。
- 未读邮件左侧有短蓝线。点击「选择」可勾选已加载的邮件或整个会话，批量标为已读或未读。选择数量按邮件计。离线时操作先保存在本机。
- 点击「收发信息」展开地址和完整时间，点击地址即可复制。点击正文上方的附件数量可跳到附件区。多选保存时选一个目录，重名文件自动改名。需要压缩包时，点击「更多 → 打包保存为 ZIP」。默认打包本封的全部可见附件。进入选择模式后，勾选至少两个附件即可只打包所选项。
- 阅读区底部可直接回复、全部回复或转发。查看同一会话的其他邮件时，正在写的回复仍指向原邮件。要回复另一封，选中它并点击顶部的「回复」。之前的修改会自动保存。离开会话后，回到原邮件点「继续回复」，或在会话中点「继续草稿」找回其他邮件的草稿。
- 在账户的「草稿箱」中，点击「仅在本机」下的草稿继续编辑。已打开的写信窗口会回到前台。服务器草稿单独列出。若服务器未提供草稿箱，有本机草稿时可从账户下的「草稿箱」菜单打开。本机草稿不会上传或自动发送。发送成功后，对应草稿会移除，已归档的邮件可在「已发送」中查看。

## 本地命令行

在「设置 → 邮件隐私」启用命令行访问，再为目标邮箱点击「允许查询」。停用总开关会保留选择。撤销某个邮箱的查询权限后，该邮箱的旧邮件 ID 也无法使用。查询时可关闭桌面应用，加密模式仍需要系统钥匙串解锁。

```powershell
go run ./cmd/mailvell account list --json
go run ./cmd/mailvell mail search "invoice" --limit 5 --json
go run ./cmd/mailvell skills get search
```

将搜索结果的 ID 传给 `mail read <ID> --json`。查询只覆盖本地索引，正文未缓存时请先在桌面端打开邮件。把 CLI 加入 PATH 后，可用 `mailvell install-skills --target codex` 或 `--target claude` 安装用户级入口，追加 `--project` 则安装到当前项目。所有调用者共享授权，外部 AI 服务可能接收命令输出。不要向不可信程序授予本机文件或钥匙串访问权限。

## 深色阅读

深色主题下，Mailvell 会调整 HTML 邮件的背景、文字和边框。若图片或文字显示不合适，展开该封邮件的「收发信息」，点击「查看原始配色」。点击「使用深色配色」可恢复自动调整。切换只对当前邮件临时生效。特别长或复杂的邮件可能保留原配色。

## 阅读器故障

所有正文，包括纯文本和已缓存邮件，都需要系统 WebView。阅读器失败时自动重建一次，之后可点击「重试阅读器」。Windows 请安装或修复 [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)，macOS 请通过系统更新升级 WebKit。单封 HTML 邮件可以在阅读器内回退到纯文本。
