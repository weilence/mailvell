# Mailvell documentation

English · [简体中文](README.zh-CN.md) · [Project home](../README.md)

## User guides

[Getting started](guide/getting-started.md) · [Accounts and senders](guide/accounts.md) · [OAuth sign-in](guide/oauth.md) · [Offline reading and backup](guide/offline.md)

## Project reference in Chinese

Start with domain rules and interaction scenarios. Architecture covers implementation constraints. See the [roadmap](roadmap.md) for planned work.

### Common tasks

| Task | Behavior | Technical constraints |
| --- | --- | --- |
| Investigate unexpected read flags | [Automatic read flags](design/reader.md#自动已读) | [Scrolling](architecture/reader.md#滚动已读) |
| Verify offline moves after reconnecting | [Sync feedback](design/synchronization.md) | [Offline queue](architecture/sync.md#离线队列) |
| Recover a missing sent copy | [Delivery outcomes](concepts/delivery.md) | [Submission and archiving](architecture/sending.md#提交与归档) |

### Domain concepts

- [Accounts and senders](concepts/accounts.md)
- [Delivery and archiving](concepts/delivery.md)
- [Messages and threads](concepts/messages.md)
- [Storage](concepts/storage.md)
- [Synchronization](concepts/synchronization.md)

### Product design

The [stage 1 UI baseline](design/roadmap.md) records approved designs and remaining work. Download the [interactive prototype](design/prototypes/stage-1/index.html) and open it locally. It uses sample messages. See [visual specifications](design/visual.md) and [interaction and motion](design/interaction.md) for implementation and review. The prototype includes features that have not shipped.

- [Accounts and senders](design/accounts.md)
- [Composer](design/composer.md)
- [CLI and AI skills](design/cli.md)
- [Layout and session restore](design/layout.md)
- [Message list](design/message-list.md)
- [Folder navigation](design/navigation.md)
- [Interaction principles](design/principles.md)
- [Reader](design/reader.md)
- [Search](design/search.md)
- [Settings](design/settings.md)
- [Synchronization](design/synchronization.md)

### Architecture

- [Mail backends](architecture/backends.md)
- [CLI and desktop data sharing](architecture/cli.md)
- [Overview](architecture/overview.md)
- [Reader](architecture/reader.md)
- [Remote resources and image caching](architecture/remote-resources.md)
- [Security](architecture/security.md)
- [Sending and drafts](architecture/sending.md)
- [Storage](architecture/storage.md)
- [Sync and offline queue](architecture/sync.md)

### Development and testing

- [Build and isolation](development/building.md)
- [Package map](development/code-map.md)
- [Go package boundaries and refactoring plan](development/package-plan.md)
- [Contributing](development/contributing.md)
- [Testing](development/testing.md)
