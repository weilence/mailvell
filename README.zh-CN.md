# Mailvell

[English](README.md) · 简体中文

Mailvell 是一款使用 Go 和 MyGo 构建的原生桌面邮件客户端。你可以管理多个邮箱，选择发件地址，离线阅读已缓存的邮件。界面目前使用简体中文。

**项目还处于早期 MVP 阶段，尚不适合生产使用。** 不同版本的本地数据格式可能变化，更新后可能需要重新添加邮箱或重建缓存。

## 当前功能

- 默认从本地缓存继续上次阅读，也可以选择启动时打开收件箱，或只恢复上次文件夹。启动偏好和阅读位置分别保存在账户配置旁的 `layout.json` 和 `session.json`，无需重新配置邮箱。
- 通过 IMAP 同步邮件，通过 SMTP 发信。每个邮箱可添加多个独立发件身份，各自使用独立的 SMTP 设置和凭证，共用同一个收件箱。
- 根据标准邮件头将同一文件夹内的回复归入邮件线程，连续阅读整组邮件，回复邮件列表，并搜索已缓存的邮件。离线时可以标记已读或未读、移动或归档邮件，恢复联网后自动同步这些操作。
- 写信、回复和转发时可以添加附件。未发送的草稿自动保存在本机，下次启动时会重新打开。
- 阅读带样式的 HTML 邮件和内嵌 CID 图片。可为单封邮件或当前账户下的特定发件人允许远程图片。旧版直连、SOCKS 和 HTTPS 代理配置需要重新选择系统代理，或填写带 IP 和端口的 HTTP 代理。

## 从源码运行

目前已在 Windows（x64）上测试，其他平台尚未验证。暂未提供发布版安装包。

安装 Go 1.27.3 或更高版本。项目已在 `go.mod` 中固定 MyGo 版本。在仓库根目录打开 PowerShell，运行以下命令。

```powershell
$env:CGO_ENABLED = '0'
go run .
```

如需构建 Windows 可执行文件 `build/windows-amd64/Mailvell.exe`，请运行以下命令。

```powershell
go tool mygo build -skip-installer .
```

首次启动时点击「添加邮箱」。请确认邮箱服务商允许通过 IMAP 和 SMTP 收发邮件，并按要求使用应用专用密码或客户端授权码。Gmail、Outlook.com 和 Microsoft 365 支持浏览器登录。完成 [OAuth 应用配置](docs/oauth.md) 后，填写邮件地址并选择服务商。原有密码账户和独立 SMTP 身份可继续使用。

**本地隐私**　Mailvell 使用系统钥匙串保存凭证，不加密本地缓存的邮件和草稿。草稿只保存在这台设备上，清理本地数据前请先备份。

## 中文文档

[开发与测试](docs/development.md) · [交互设计](docs/interaction.md) · [本地存储与离线阅读](docs/storage.md) · [路线图](docs/roadmap.md)

## 许可证

[MIT](LICENSE)
