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

## 离线跟踪规则

MyGo 构建会复制 `resources/tracking`，macOS 位于应用包的 `Contents/Resources/tracking`，Windows 和 Linux 位于可执行文件旁的 `tracking`。从仓库根目录用 `go run` 启动可直接读取资源。单独使用 `go build` 时需手动复制整个目录，包含许可文件。常规构建和测试无需下载规则。

维护者更新规则时按以下步骤操作。

1. 审查上游变更、[EasyList 授权选项](https://easylist.to/pages/licence.html)、[Trocker 许可](https://github.com/trockerapp/trocker/blob/master/LICENSE)以及新增的版权与 NOTICE 声明。保留 EasyPrivacy 改编数据的 CC BY-SA 3.0 署名、修改说明和许可链接，Trocker 单独保留 Apache 2.0 全文和修改说明。
2. 在 `tools/updaterules/main.go` 固定审核过的提交及原始文件 SHA-256。从仓库根目录执行 `go run ./tools/updaterules`。工具联网获取指定文件，校验后提取规则，不执行上游脚本。源文件摘要不符或筛选结果为空时停止。
3. 检查两个规则包的差异和文件头。跳过整域封锁、通用通配、依赖网页上下文的过滤器和 Trocker 点击列表。检查新增路径是否会误拦正常图片，必要时收紧转换条件并补充合成样例。运行 `go test ./tools/updaterules ./internal/mail/html`，重新生成确认结果一致。将工具、规则及许可变动一起提交，发布前核对安装包内文件。

### 跟踪图片用途说明

独立维护 [purposes.json](../../resources/tracking/purposes.json)，第三方过滤规则转换工具不会覆盖它。新增说明时核对服务商官方文档，递增内容修订号 `revision`，保持格式版本 `version` 为 1。每条规则填写单一发件地址 `sender`、精确小写图片主机 `host`、以斜线开始和结束的路径前缀 `pathPrefix`、中文纯文本 `description` 和固定 HTTPS 官方链接 `documentation`。按文件顺序取第一条匹配项，具体路径放在通用路径之前。禁止添加自动放行字段或邮件标识符。

运行 `go test ./internal/mail/html -run Purpose` 核对。文件上限 256 KiB，按进程首次命中时加载。当前随包分发，客户端不检查在线更新。将来接入在线分发时，应先验证发布者签名、格式和修订号，拒绝回退，原子替换并保留可用的本地副本。用户例外始终单独保存在本机。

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
