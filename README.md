# aicat

[简体中文](README_CN.md)

**Your General-Purpose AI Connector**

Modular by design. Extensible and composable.

Inspired by netcat.

aicat connects agents, models, tools, and messaging channels on your own machine, with traffic inspection built in. Work in the agent of your choice while aicat runs in the background. Use the desktop window for setup, configuration, authorization, and troubleshooting.

Currently available for macOS, with a separate Windows build entry point; see [Development](docs/development.md#windows-主程序) for native acceptance status. The Go process runs the gateway, and messaging extensions start the bundled Bun host as needed. All services share one endpoint, defaulting to `127.0.0.1:9981`.

## Features

| Capability | Description |
| --- | --- |
| HTTP/HTTPS proxy | Use an explicit proxy or take over the system proxy. HTTPS passes through by default, with decryption enabled per domain. |
| Traffic inspection | Browse live requests, filter by domain or app and search URLs, inspect requests and responses, copy cURL commands, and export JSON. |
| Model providers | Add a provider with a name, endpoint, and API key. Keep its model list and transparently forward requests, returning upstream errors directly. |
| Codex extension | Use provider models in Codex's model list while keeping ChatGPT sign-in. |
| WeCom desktop client | Checks sign-in and prepares database access and keys when enabled. Reads the local database and WAL with stock SQLite3MC, saves incremental messages to Rooms, resumes after restart, triggers agents per conversation, and requests text sends through MCP. |
| WeCom BOT | Install the official plugin from the recommended extensions, configure it, verify Bot authentication, and enable it. Receive direct messages, persist Room history, configure each Room's model and automatic processing in Messages, and send replies explicitly through MCP. |
| Agent interfaces | Query requests that actually passed through the gateway using HTTP API and MCP. |
| Unified messaging | Route WeCom channel conversations into Rooms. Choose Codex or a [configured ACP agent](docs/development.md#room-接入-acp-agent), set models and triggers per Room, and send replies explicitly through MCP. |


## Build and run

Build requirements and local installation steps are in [Development](docs/development.md). The app bundles Bun and the channel host; users do not need to install Bun. Set `AICAT_BUILD_BUN` to choose the build-time binary.

```sh
make build
bin/aicat --home "$PWD/build/preview/.aicat"
```

Use `--home` to isolate application data. The default is `~/.aicat/`. Other entry points:

| Command | Output |
| --- | --- |
| `make app` | Unsigned `build/desktop/aicat.app` |
| `make cli` | Headless entry point `bin/aicat-cli`; run the same services with `bin/aicat-cli serve` |
| `make run` | Build the frontend and run the desktop entry point |

Closing the main window leaves aicat running in the system tray. Reopen it from the tray or Dock, and quit from the tray menu.

## Connect

Configure a client to use aicat as its HTTP proxy:

```sh
curl --proxy http://127.0.0.1:9981 http://example.com
```

- **System proxy:** Enable it in Settings → Proxy. It is off by default, and the original settings are restored when aicat quits.
- **HTTPS decryption:** Install the certificate in Settings → Proxy, then add domains in Extensions → Traffic, including patterns such as `*.example.com`. You can also enable decryption for a domain from its CONNECT details. Other domains remain in passthrough mode.
- **Model providers:** Add a provider and save its key in Home → Connect provider, then point your agent at aicat with `ANTHROPIC_BASE_URL=http://127.0.0.1:9981` or `OPENAI_BASE_URL=http://127.0.0.1:9981/v1`. Use model names in the form `provider-id/model`.
- **Codex runtime.** Open Settings → General to see the source, version, and path. If Codex is missing, choose Install Codex. The bundled Bun installs `@openai/codex` from npm for the current data directory. Use Check and update for this copy. Update external installations through their original installer. Enable “Prefer the mirror in China” to try npmmirror first and fall back to the official npm registry.
- **Codex in Rooms:** Codex launched by aicat automatically uses its local model API. Set `roomDefaults.model` under **Settings → General → Default chat model** or choose `provider-id/model` in a Room. aicat supplies the provider key, so Codex sign-in is not required. The upstream must support the Responses API.
- **MCP:** Use `http://127.0.0.1:9981/mcp` with Streamable HTTP and `Authorization: Bearer <token>`. The token is stored in `mcp-token` under the data directory. Client configuration snippets are available in Home → Connect Agent.

MCP starts with aicat. To share external tools, open Settings → External MCP servers, add an HTTP or stdio server and select its tools. You can disable each server individually while keeping the built-in tools available.

The provider page syncs the full model list. Codex and Room conversation pickers show only enabled chat models. After upgrading, resync the provider with ID `netcat` on the Home page. If you previously selected models manually, enable `gpt-image-2.6-sunburst` and `gpt-image-2.6-flare`.

Room agents can call `images_models_list` to see enabled GPT Image models, with the default listed first. Pass a `prompt` to `images_generate` for the default, preferably Sunburst, or set `model` to `gpt-image-2.6-flare` for speed. The tool returns the requested model ID and a PNG path in the current Room. On channels that support file sharing, the agent can send the PNG with `messages_send` using the returned path as `file.path`.

`rooms_list` searches Room summaries; `rooms_get` returns basic Room details and known members' names, usernames and avatar URLs. Members are keyed by the `from` ID in messages. Profiles come from the channel cache, may not cover every member, and do not grant personal account authorization.

The API, MCP, and model forwarding endpoints accept local requests only. Query traffic with:

```sh
curl http://127.0.0.1:9981/api/traffic
```

| Path | Content |
| --- | --- |
| `GET /api/traffic` | Request summaries; supports `limit`, `before`, `host`, `method`, `state`, and `q` |
| `GET /api/traffic/{id}` | Headers and body references at all four observation points |
| `GET /api/bodies/{id}` | Retained body bytes; `X-Aicat-Body-State` indicates capture state |

## Configuration

After editing the listen address or port in Settings → Proxy, click Save. The proxy, API and MCP keep using the current address until you click Restart to apply or launch aicat again. Restarting interrupts running tasks. Update any external clients you configured manually.

Behavior is configured in `aicat.yaml` under the data directory, created on first run. Node settings are saved here; each Room keeps its settings in its own room.json:

```yaml
ui:
  language: system   # system / zh-Hans / en
  theme: system      # system / light / dark
systemProxy:
  enabled: false
extensions:
  traffic:
    enabled: true
  codex:
    enabled: false
gateway:
  addr: 127.0.0.1:9981
  interceptHosts: []
  bufferedBodyLimit: 1048576
traffic:
  maxRecords: 2000
  maxBodyBytes: 262144
  maxTotalBodyBytes: 67108864
```

Traffic records are held in bounded memory. Records may be evicted or truncated when limits are reached and are cleared on exit. These limits do not affect forwarding. Provider keys are stored separately in `providers.json` under the data directory with permissions `0600`, rather than in `aicat.yaml`.

In **Extensions**, select **Install** for the WeCom desktop or XChat extension. Each installs from the default branch of its GitHub repository. Your local Git setup needs read access to the private repository.

For [WeChat for Linux](https://github.com/fishioon/aicat-wechat-linux), start the container and install its managed plugin to configure message filters in AICat. Direct [HTTP connections](docs/message-api.html) apply only server-side rules.

For other sources, go to **Extensions → Add** and enter a trusted npm package, Git repository, archive URL, or local path. Include a version or branch in the same field, for example `@publisher/channel@^1.0.0` or `https://github.com/owner/repo#main`. Disable the extension and select **Check for updates** to have the bundled Bun update the saved dependency. Installation skips lifecycle scripts, so the repository must include a ready-to-load plugin entry point.

On macOS 27, if the extension needs file access, select **Open Files & Folders**, expand **aicat** with the cloud icon, and turn on **WeCom**. Return to AiCat to retry once. After activation, the extension reconnects when AiCat starts.

If the switch turns off when you enable the extension after an upgrade, macOS may still associate the permission with an older signing identity. In **Files & Folders**, select **WeCom** under **aicat** and click the minus button to remove that entry. Retry in AiCat to recreate the entry, then turn on WeCom again. Only WeCom access is needed.
