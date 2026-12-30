# AICat

[English](README.md)

AICat 在本机连接 Agent、模型、MCP 工具和消息渠道。你可以在桌面窗口配置供应商、检查 HTTP 流量，也可以让 Codex 或 ACP Agent 在 Room 中处理消息。

## 快速开始

**[下载 AICat v0.1.1（macOS · Apple Silicon）](https://github.com/fishioon/aicat/releases/download/v0.1.1/AICat-0.1.1.dmg)** · 需要 macOS 13 或更高版本 · [发布说明与 SHA-256 校验值](https://github.com/fishioon/aicat/releases/tag/v0.1.1)

**从 v0.1.0 升级**　首次启动 v0.1.1 前，请从菜单栏退出 AICat，备份数据并按[数据目录迁移说明](docs/development.md#数据目录迁移)完成迁移。

打开 DMG，将 `aicat.app` 拖到「应用程序」文件夹，再从该文件夹启动。AICat 默认将数据保存在 `~/.aicat/`。关闭窗口后，应用会继续在菜单栏运行。

## 接入

- **模型**　添加供应商后，在「主页 → 接入指南 → 模型 API」复制接口地址和模型 ID。
- **流量**　将客户端代理设为 `127.0.0.1:9981`。HTTPS 默认直通，可按域名启用解密。
- **工具**　在「主页 → 接入指南 → MCP 服务」复制地址和令牌，或给 Room [添加外部工具](docs/development.md#room-接入外部-mcp)。
- **消息**　接入[企业微信](https://github.com/fishioon/aicat-wecom-local)、[XChat](https://github.com/fishioon/aicat-xchat)、[Linux 微信](https://github.com/fishioon/aicat-wechat-linux#使用)或 [HTTP 消息源](docs/message-api.html)。每个 Room 独立设置触发规则，Agent 通过 MCP 明确发送回复。

[接入与配置](docs/configuration_CN.md) · [ACP Agent](docs/development.md#room-接入-acp-agent) · [渠道账号迁移](docs/development.md#渠道账号迁移)

## 从源码构建

按[开发说明](docs/development.md)准备构建环境。在 macOS 上运行以下命令，使用独立数据目录体验桌面版。

```sh
make build
bin/aicat --home "$PWD/build/preview/.aicat"
```

无界面运行可用 `make cli && bin/aicat-cli serve`。[Windows 构建说明](docs/development.md#windows-主程序)
