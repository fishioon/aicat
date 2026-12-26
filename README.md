# AICat

[简体中文](README_CN.md)

AICat connects agents to models, MCP tools, and messaging channels on your machine. Use the desktop app to configure providers and inspect HTTP traffic, or let Codex or an ACP agent handle messages in a Room.

## Quick start

Follow the [build prerequisites](docs/development.md), then run the desktop app on macOS with an isolated data directory.

```sh
make build
bin/aicat --home "$PWD/build/preview/.aicat"
```

The default data directory is `~/.aicat/`. Closing the window leaves the app running in the tray. For headless use, run `make cli && bin/aicat-cli serve`. See the [Windows build notes](docs/development.md#windows-主程序) for Windows support.

## Connect

- **Models** — Add a provider, then copy the base URL and model ID from Home → Setup guide → Model API.
- **Traffic** — Point your client’s HTTP proxy at `127.0.0.1:9981`. HTTPS passes through unless you enable decryption for a domain.
- **Tools** — Copy the URL and token from Home → Setup guide → MCP server or [share external tools](docs/development.md#room-接入外部-mcp) with Rooms.
- **Messages** — Connect [WeCom](https://github.com/fishioon/aicat-wecom-local), [XChat](https://github.com/fishioon/aicat-xchat), [WeChat for Linux](https://github.com/fishioon/aicat-wechat-linux#使用), or an [HTTP message source](docs/message-api.html). Each Room has its own triggers. Agents send replies through explicit MCP calls.

[Setup and configuration](docs/configuration.md) · [ACP agents](docs/development.md#room-接入-acp-agent) · [Channel migration](docs/development.md#渠道账号迁移)
