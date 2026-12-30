# 构建与隔离启动

[文档导航](../README.zh-CN.md)

开发环境及 WebView 依赖见[快速开始](../guide/getting-started.zh-CN.md)。项目使用 go.mod 固定工具版本。Windows x64 已验证，其他平台需要单独验证。

## Windows 构建

```powershell
$env:CGO_ENABLED = '0'
go tool mygo build -skip-installer .
```

## 隔离启动

以下命令仅改变子进程的环境。在已有真实配置的电脑上验证发布入口时，避免普通启动自动登录已有账户。关闭测试窗口后可用同一目录重新启动检查持久化。该方法不隔离 Windows 凭据管理器，首次启动会在其中创建本地加密密钥。自动化测试使用内存钥匙串，真实凭证测试需另外授权。

```powershell
$dir = New-Item -ItemType Directory -Path ("build/session-" + [guid]::NewGuid().ToString("N"))
Start-Process -FilePath (Resolve-Path build/windows-amd64/Mailvell.exe) -Environment @{
    APPDATA = $dir.FullName
    LOCALAPPDATA = $dir.FullName
}
```

发布前运行[验证命令](testing.md)。
