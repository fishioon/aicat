# AICat

[简体中文](README_CN.md)

AICat connects agents to models, MCP tools, and messaging channels on your machine. Use the desktop app to configure providers and inspect HTTP traffic, or let Codex or an ACP agent handle messages in a Room.

## Quick start

**[Download AICat v0.1.1 for macOS (Apple Silicon)](https://github.com/fishioon/aicat/releases/download/v0.1.1/AICat-0.1.1.dmg)** · macOS 13 or later · [Release notes and SHA-256](https://github.com/fishioon/aicat/releases/tag/v0.1.1)

**Upgrading from v0.1.0?** Before launching v0.1.1, quit AICat from the menu bar, back up your data and follow the [data directory migration guide](docs/development.md#数据目录迁移).

Open the DMG, drag `aicat.app` to Applications, then launch it from there. AICat stores data in `~/.aicat/` by default. Closing the window leaves AICat running in the menu bar.

## Connect

- **Models** — Add a provider, then copy the base URL and model ID from Home → Setup guide → Model API.
- **Traffic** — Point your client’s HTTP proxy at `127.0.0.1:9981`. HTTPS passes through unless you enable decryption for a domain.
- **Tools** — Copy the URL and token from Home → Setup guide → MCP server or [share external tools](docs/development.md#room-接入外部-mcp) with Rooms.
- **Messages** — Connect [WeCom](https://github.com/fishioon/aicat-wecom-local), [XChat](https://github.com/fishioon/aicat-xchat), [WeChat for Linux](https://github.com/fishioon/aicat-wechat-linux#使用), or an [HTTP message source](docs/message-api.html). Each Room has its own triggers. Agents send replies through explicit MCP calls.

[Setup and configuration](docs/configuration.md) · [ACP agents](docs/development.md#room-接入-acp-agent) · [Channel migration](docs/development.md#渠道账号迁移)

## Build from source

Follow the [build prerequisites](docs/development.md), then run the desktop app on macOS with an isolated data directory.

```sh
make build
bin/aicat --home "$PWD/build/preview/.aicat"
```

For headless use, run `make cli && bin/aicat-cli serve`. See the [Windows build notes](docs/development.md#windows-主程序) for Windows support.
