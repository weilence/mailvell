# Mailvell 文档

[English](README.md) · 简体中文 · [项目首页](../README.zh-CN.md)

## 用户指南

[快速开始](guide/getting-started.zh-CN.md) · [邮箱与身份](guide/accounts.zh-CN.md) · [OAuth 授权](guide/oauth.zh-CN.md) · [离线阅读与备份](guide/offline.zh-CN.md)

## 项目参考

先从领域概念确认业务规则，再按功能查阅设计与验收场景。实现约束见技术架构，包依赖和验证命令见开发与验证。未来功能见[路线图](roadmap.md)。

### 按任务查阅

| 任务 | 行为与验收 | 技术约束 |
| --- | --- | --- |
| 排查滚动后误标已读 | [自动已读](design/reader.md#自动已读) | [滚动已读](architecture/reader.md#滚动已读) |
| 核对断网移动后重连 | [同步反馈](design/synchronization.md) | [离线队列](architecture/sync.md#离线队列) |
| 处理发送成功但归档失败 | [投递结果](concepts/delivery.md) | [提交与归档](architecture/sending.md#提交与归档) |

### 领域概念

- [邮箱账户与发件身份](concepts/accounts.md)
- [草稿、投递与归档](concepts/delivery.md)
- [邮件、文件夹、标签与会话](concepts/messages.md)
- [索引、缓存与本地数据](concepts/storage.md)
- [同步与离线操作](concepts/synchronization.md)

### 产品设计

从[界面设计阶段与实施计划](design/roadmap.md)区分已有能力、第一阶段定稿和后续探索。将[冻结交互稿](design/prototypes/stage-1/index.html)保存到本地并用浏览器打开。原型使用合成邮件，含尚未交付的功能。还原和验收时对照[视觉规范](design/visual.md)与[交互和动效](design/interaction.md)。

- [账户与发件身份管理](design/accounts.md)
- [写邮件、回复与转发](design/composer.md)
- [命令行与 AI 技能](design/cli.md)
- [主窗口与阅读位置](design/layout.md)
- [邮件列表](design/message-list.md)
- [邮箱导航](design/navigation.md)
- [交互原则](design/principles.md)
- [邮件阅读与会话](design/reader.md)
- [搜索与筛选](design/search.md)
- [设置与偏好](design/settings.md)
- [同步状态与异常反馈](design/synchronization.md)

### 技术架构

- [邮箱后端与认证](architecture/backends.md)
- [命令行与桌面共享数据](architecture/cli.md)
- [应用架构](architecture/overview.md)
- [阅读器与会话定位](architecture/reader.md)
- [阅读器远程资源与缓存](architecture/remote-resources.md)
- [授权与内容安全](architecture/security.md)
- [发送与草稿持久化](architecture/sending.md)
- [本地存储与缓存一致性](architecture/storage.md)
- [增量同步与离线操作](architecture/sync.md)

### 开发与验证

- [构建与隔离启动](development/building.md)
- [代码地图](development/code-map.md)
- [Go 包边界与重构顺序](development/package-plan.md)
- [开发与维护](development/contributing.md)
- [测试与验证](development/testing.md)
