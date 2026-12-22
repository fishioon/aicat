# AICat

[English](README.md)

AICat 在本机连接 Agent、模型、MCP 工具和消息渠道。你可以在桌面窗口配置供应商、检查 HTTP 流量，也可以让 Codex 或 ACP Agent 在 Room 中处理消息。

## 快速开始

按[开发说明](docs/development.md)准备构建环境。在 macOS 上运行以下命令，使用独立数据目录体验桌面版。

```sh
make build
bin/aicat --home "$PWD/build/preview/.aicat"
```

省略 `--home` 时使用 `~/.aicat/`。关闭窗口后应用留在托盘。无界面运行可用 `make cli && bin/aicat-cli serve`。[Windows 构建说明](docs/development.md#windows-主程序)

## 接入

- **模型**　在主页添加供应商，使用 `供应商ID/模型ID` 选择模型。OpenAI 兼容地址默认为 `http://127.0.0.1:9981/v1`。
- **流量**　将客户端代理设为 `127.0.0.1:9981`。HTTPS 默认直通，可按域名启用解密。
- **工具**　在「接入 Agent」复制 MCP 配置，或给 Room [添加外部工具](docs/development.md#room-接入外部-mcp)。
- **消息**　接入[企业微信客户端](https://github.com/fishioon/aicat-wecom-local)、[Linux 微信](https://github.com/fishioon/aicat-wechat-linux#使用)或 [HTTP 消息源](docs/message-api.html)。每个 Room 独立设置触发规则，Agent 通过 MCP 明确发送回复。

[接入与配置](docs/configuration_CN.md) · [ACP Agent](docs/development.md#room-接入-acp-agent) · [渠道账号迁移](docs/development.md#渠道账号迁移)
