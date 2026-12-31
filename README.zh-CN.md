# Mailvell

[English](README.md) · 简体中文

Mailvell 是一款面向 Windows 和 macOS、使用 Go 和 MyGo 构建的原生桌面邮件客户端。你可以管理多个邮箱，选择发件地址，离线阅读已缓存的邮件。界面目前使用简体中文。

**项目还处于早期 MVP 阶段，尚不适合生产使用。** 不同版本的本地数据格式可能变化，更新后可能需要重新添加邮箱或重建缓存。

## 当前功能

- 从本机删除邮箱及其邮件缓存，保留本地草稿和服务器邮件。
- 管理多个邮箱及独立 SMTP 发件身份。Google 登录默认使用 Gmail API，新添加的 Outlook.com 和 Microsoft 365 账号默认使用 Microsoft Graph，也可选 IMAP 和 SMTP。Graph 分目录增量同步，同一封邮件移动后复用本地缓存。已有 IMAP 账号可在账号管理中切换并重新授权。
- 固定常用文件夹，组合筛选当前目录的缓存邮件。可批量标记已读或未读，离线移动或归档单封邮件，联网后自动同步。
- 可在阅读区内回复和转发，也可在独立窗口写信并添加附件。本机保存的草稿列在对应账户的「草稿箱」，重启后也可以从原邮件继续回复。多附件可直接保存到文件夹，也可打包为 ZIP。远程图片默认阻止。可在「设置 → 邮件隐私」按邮箱选择严格保护、智能加载或全部加载。 外部样式表和远程字体分别授权，默认关闭。符合条件的图片存入本地数据库，重启后仍可使用。可在「设置 → 存储与缓存」按邮箱清除，无需重新配置账户。
- 在「设置 → 邮件隐私」按账户授权后，可用独立命令行离线搜索并阅读缓存邮件。用 `go run ./cmd/mailvell --help` 查看命令。

## 从源码运行

已测试 Windows x64，其他平台尚未验证。暂未提供安装包。请安装 Go 1.27.3 或更高版本及 [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)。阅读纯文本和缓存邮件也需要此组件。在仓库根目录用 PowerShell 运行以下命令。

```powershell
$env:CGO_ENABLED = '0'
go run ./cmd/mailvell-desktop
```

点击「添加邮箱」。浏览器登录需要[配置 OAuth](docs/guide/oauth.zh-CN.md)。构建和阅读器修复见[快速开始](docs/guide/getting-started.zh-CN.md)。

「账号管理」支持[添加已保存的邮箱和迁移加密配置](docs/guide/accounts.zh-CN.md#在另一台设备添加邮箱)。新保存的邮箱凭证可随系统同步，已有本机凭证不会自动共享。

**隐私**　邮件、草稿和配置默认加密。加密模式由系统钥匙串保管主密钥和登录凭证。明文模式无需钥匙串，凭证保存在 `plain-v1/credentials.json`，密码可引用环境变量。在「设置 → 存储与缓存」切换加密后，应用会自动重启并迁移当前数据。详见[存储模式与备份](docs/guide/offline.zh-CN.md)。

## 文档

[文档导航](docs/README.zh-CN.md) · [账户配置](docs/guide/accounts.zh-CN.md) · [参与开发](docs/development/contributing.md) · [路线图](docs/roadmap.md)

## 许可证

Mailvell 代码采用 [MIT](LICENSE) 许可。随应用分发的规则单独授权。改编自 The EasyList authors 的 [EasyPrivacy 规则](resources/tracking/easyprivacy/rules.txt)采用 [CC BY-SA 3.0](https://creativecommons.org/licenses/by-sa/3.0/)，[Trocker 规则](resources/tracking/trocker/rules.txt)采用 [Apache 2.0](resources/tracking/trocker/LICENSE.txt)。
