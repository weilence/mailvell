# 构建与隔离启动

[文档导航](../README.zh-CN.md)

开发环境及 WebView 依赖见[快速开始](../guide/getting-started.zh-CN.md)。项目使用 go.mod 固定工具版本。Windows x64 已验证，其他平台需要单独验证。

## Windows 构建

```powershell
$env:CGO_ENABLED = '0'
go tool mygo build -skip-installer .
if ($LASTEXITCODE -ne 0) { throw "Desktop build failed" }
Move-Item build/windows-amd64/Mailvell.exe build/windows-amd64/mailvell-desktop.exe -Force
go build -o build/windows-amd64/mailvell.exe ./cmd/mailvell
```

MyGo 根据应用展示名生成 `Mailvell.exe`，在不区分大小写的文件系统上必须先重命名桌面产物，避免覆盖。重建后再加入 CLI。

## macOS 签名与钥匙串同步（待验证）

跟踪项见[路线图 P2-5](../roadmap.md#第三优先级p2多设备可维护性与成熟度)。日常开发可使用 `go tool mygo dev`。未找到可用的 Apple Development 签名身份时，MyGo 默认使用临时签名（Ad Hoc）。当前临时签名开发版缺少可同步钥匙串所需的授权。即使能查询条目，写入时仍可能收到 `errSecMissingEntitlement`（-34018）。新添加或导入的邮箱遇到此错误时，Mailvell 在成功回滚后改用本机钥匙串，保留本地加密。已共享的账户不会自动改为本机凭证。

打包和发布前完成以下验证：

- 为开发版和发布版分别核对 App ID、签名身份、描述文件及[钥匙串访问组](https://developer.apple.com/forums/thread/114456)。检查最终应用的签名授权，并实际验证可同步条目的写入和读取。
- 使用两台已开启 iCloud 钥匙串、登录同一 Apple 测试账户的 Mac，安装具有相同钥匙串访问组的构建。用合成邮箱验证首次发现、跳过后手动添加及修改密码后重新认证。
- 验证「仅从本机移除」保留另一台设备的登录能力，「同时删除同步凭证」在同步后移除共享条目。确认数据库主密钥和 OAuth 令牌始终留在本机。

## 隔离启动

以下命令仅改变子进程的环境。在已有真实配置的电脑上验证发布入口时，避免普通启动自动登录已有账户。关闭测试窗口后可用同一目录重新启动检查持久化。该方法不隔离 Windows 凭据管理器，首次启动会在其中创建本地加密密钥。自动化测试使用内存钥匙串，真实凭证测试需另外授权。

```powershell
$dir = New-Item -ItemType Directory -Path ("build/session-" + [guid]::NewGuid().ToString("N"))
Start-Process -FilePath (Resolve-Path build/windows-amd64/mailvell-desktop.exe) -Environment @{
    APPDATA = $dir.FullName
    LOCALAPPDATA = $dir.FullName
}
```

发布前运行[验证命令](testing.md)。
