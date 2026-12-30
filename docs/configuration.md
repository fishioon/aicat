# AICat setup and configuration

[Overview](../README.md) · [简体中文](configuration_CN.md)

## Connect

Configure a client to use aicat as its HTTP proxy:

```sh
curl --proxy http://127.0.0.1:9981 http://example.com
```

- **System proxy:** Enable it in Settings → Proxy. It is off by default, and the original settings are restored when aicat quits.
- **HTTPS decryption:** Install the certificate in Settings → Proxy, then add domains in Extensions → Traffic, including patterns such as `*.example.com`. You can also enable decryption for a domain from its CONNECT details. Other domains remain in passthrough mode.
- **Model providers:** On Home, click + next to Providers to add a provider and save its key, then point your agent at aicat with `ANTHROPIC_BASE_URL=http://127.0.0.1:9981` or `OPENAI_BASE_URL=http://127.0.0.1:9981/v1`. Copy the `provider-id/model` identifier from Home → Setup guide → Model API. Local requests need no key. Enter `aicat` if the client requires one.
- **Codex sign-in** Sign in to ChatGPT, refresh the account or sign out under Extensions → Codex. Only Codex can use its account models. They stay out of the gateway catalog.
- **npm registry** Choose the official npm registry (default) or npmmirror (China) under Settings → General or use the npm China mirror switch in the Extensions title bar. Your choice applies to the next extension install or update. If the mirror is missing a new version, switch back to npm manually. Git URLs, archive links and the ACP Registry address stay unchanged.
- **Agents** Install and update Agents in Extensions without preinstalling a CLI. The first Agent you install directly becomes the default. To change it, choose Set as default in the extension details. Install Claude and CodeBuddy directly from the ACP Registry. They default to their own accounts. See the [Antigravity CLI installer](https://github.com/fishioon/aicat-plugins/tree/main/plugins/agy) for its setup.
- **Usage for managed Agents** AICat passes the configured proxy address (default `127.0.0.1:9981`) and public CA path to child processes without changing system trust or proxy settings. Agents handle their own sign-in. A temporary proxy label identifies each agent and stays local. Unrecognized connections follow the ordinary proxy rules. For identified agents the proxy decrypts selected ChatGPT, OpenAI, Anthropic, CodeBuddy and DeepSeek hosts in addition to the Traffic list. This includes other requests on those hosts. AICat meters recognized model calls and records only summaries of those native calls when recording is enabled. Each WebSocket model request counts separately, including warm-ups. Clients that bypass the proxy or omit the label may be missing from usage. AICat does not estimate missing token counts.
- **DeepSeek Harness** Configure a model that supports the Responses API in Providers and install DeepSeek Harness in Extensions. It uses the bundled Bun runtime and AICat gateway without a separate Node.js installation, DeepSeek login or API key entry. Change the model in the extension. ACP supports native tool calls. Programmatic tool calling via PTC `run_code` is currently unavailable.
- **ACP Registry** Open **Extensions → Add → Install from ACP Registry** to search stable releases with npm packages. Installation and updates run the agent as your user to check ACP, HTTP MCP and session restoration. Only choose packages you trust.
- **ACP model source** Choose **Agent account** or **AiCat model gateway** in the extension details. ACP sign-in keeps the account private to that agent. Use **Refresh status** or **Sign out** when supported. For terminal-only agents or agents without an ACP sign-in method, follow the agent’s instructions using the isolated home shown in the extension. Then select **Refresh status** or **Load models**. Gateway mode requires support for OpenAI Chat Completions, `OPENAI_BASE_URL` and `OPENAI_MODEL`. Each source keeps its own settings and default model. Switching sources or signing in starts a new session on the next turn. Room replies require access to the `messages_send` tool on the `aicat` server.
- **Default model** Each Agent saves the first compatible model when one becomes available. Change it in the extension. Signing in, syncing and disabling models preserve existing choices. If a model becomes unavailable, select another one manually.
- **Rooms** Ask the Agent to list available models, switch models or restore the default. A change applies only to that Room, starting with the next turn.
- **MCP:** Use `http://127.0.0.1:9981/mcp` with Streamable HTTP and `Authorization: Bearer <token>`. The token is stored in `credentials/mcp-token` under the data directory. Copy the URL and token from Home → Setup guide → MCP server. Share the token only with trusted apps.

MCP starts with aicat. To share external tools, open Settings → External MCP servers, add an HTTP or stdio server and select its tools. You can disable each server individually while keeping the built-in tools available.

The provider page syncs the full model list. The model API and Room conversation pickers show only enabled chat models. After upgrading, resync the provider with ID `netcat` on the Home page. If you previously disabled image models, you can enable `gpt-image-2.6-sunburst` and `gpt-image-2.6-flare`.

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

## Estimated cost

Home reprices individual calls in the selected period using current USD rates. For subscriptions this is the estimated API equivalent. Unpriced calls are excluded from the amount. Older records without a cache lifetime use the short write rate.

AICat checks manual prices, synced provider quotes, then provider and maker prices from [models.dev](https://models.dev). Viewing recorded usage starts a daily background download of the public catalog. No call records are sent. Cached and bundled prices work offline. Resync existing providers to pick up their quotes.

Set `pricing` in `aicat.yaml` by provider ID (hostname for native calls) and restart. Here `relay` applies an 80% multiplier to synced and catalog prices. The explicit `custom-chat` prices in USD per million tokens bypass the multiplier. Use `cache_write_1h` for one-hour writes and `above` in each `tiers` entry for the input threshold including cached tokens.

```yaml
pricing:
  relay:
    rate: 0.8
    models:
      custom-chat: {input: 2, output: 8, cache_read: 0.2, cache_write: 2.5}
```

## Data directory

The default home is `~/.aicat`. Use `--home` to select a separate directory. Before starting the new version on an existing installation, [migrate the stopped home once](development.md#数据目录迁移).

| Path | Purpose |
| --- | --- |
| `aicat.yaml` | Main settings, extensions, providers, MCP and schedules |
| `credentials/` | Host-managed keys, accounts and certificates. External clients should use only the public certificate at `credentials/ca/mitmproxy-ca-cert.pem` |
| `state/` | Room database, channel state, usage, synced models, plugin sources and proxy recovery data |
| `rooms/` | Room history, attachments and workspace files. Back up with the database |
| `agents/` | Separate `account/` and `gateway/` profiles for each Agent. These can contain private sessions and login data |
| `plugins/` | Installed packages and dependencies managed through Extensions |
| `cache/` | Rebuildable files. Safe to clear when stopped |
| `logs/` | Diagnostic logs. Safe to clear when stopped |

Quit the app and stop services using this directory before taking a backup. Protect the entire backup as sensitive data.

## Configuration

After editing the listen address or port in Settings → Proxy, click Save. The proxy, API and MCP keep using the current address until you click Restart to apply or launch aicat again. Restarting interrupts running tasks. Update any external clients you configured manually.

On first launch, aicat creates `aicat.yaml` in the data directory. Override individual defaults under the top-level `prompts` key. Remove a value or leave it blank to restore its default. Use trusted text and keep secrets out of prompts.

- `reply`, `tasks` and `proactive` control replies and files, task handling and proactive group replies. Each Room’s own prompt comes last. When the effective instructions change, the next turn starts a new model thread with the Room’s history and context preserved.
- `mcp` and `tools` set built-in MCP instructions and descriptions keyed by tool name. Restart aicat to apply changes. Tool permissions stay unchanged.

The optional `gateway.public.directory` is an absolute path writable by all Codex Rooms. Keep only public deliverables there. If a service already hosts this directory, set `gateway.public.baseUrl` to its HTTP(S) URL prefix. After a restart, Codex may publish non-sensitive content as a webpage without asking first. Public links have no Room membership check. Private or internal material requires explicit permission to publish. Setting the prefix does not make the directory reachable from the internet.

```yaml
ui:
  language: system   # system / zh-Hans / en
  theme: system      # system / light / dark
systemProxy:
  enabled: false
extensions:
  traffic:
    enabled: true
gateway:
  addr: 127.0.0.1:9981
  interceptHosts: []
  bufferedBodyLimit: 1048576
traffic:
  maxRecords: 2000
  maxBodyBytes: 262144
  maxTotalBodyBytes: 67108864
```

Traffic records are held in bounded memory. Records may be evicted or truncated when limits are reached and are cleared on exit. These limits do not affect forwarding. The `providers` section in `aicat.yaml` stores names, endpoints, credential references and disabled models. Keys in `credentials/providers.json` (mode `0600`) are bound to their saved endpoint. Change the endpoint in the provider editor and re-enter the key there.

In **Extensions**, choose [WeCom](https://github.com/fishioon/aicat-wecom-local) or [XChat](https://github.com/fishioon/aicat-xchat#配置项) and select **Install**. Both install from the default branch of a public GitHub repository without a GitHub sign-in. Before enabling XChat, follow the extension’s setup guide to prepare your X app credentials, user credentials, and XChat private key.

For WeCom, sign in to the desired company on this computer. Select **Add account**, check the account and turn on its switch. Only new messages sync on first connection. See the [WeCom guide](https://github.com/fishioon/aicat-wecom-local#使用) for company switching and group sending under **Advanced settings**.

For [WeChat for Linux](https://github.com/fishioon/aicat-wechat-linux), start the container and install its managed plugin or use a direct [HTTP connection](message-api.html).

Select an account in Extensions and open **Conversation defaults**. New accounts store messages with the Agent off. Turn it on separately for direct or group chats to configure triggers, Agent, model, prompt and context. Earlier messages are not replayed.

Each Room can override individual fields. Use the Agent and model menus to resume following defaults. The global Agent applies when neither the account nor the Room selects one. Switching to a different Agent uses that Agent’s default model. A context override replaces the entire JSON object. Schedules belong only to individual Rooms.

For other sources, go to **Extensions → Add** and enter a trusted npm package, Git repository, archive URL, or local path. Include a version or branch in the same field, for example `@publisher/channel@^1.0.0` or `https://github.com/owner/repo#main`. Disable the extension and select **Check and update** to have the bundled Bun update the saved dependency.

Only an extension installed directly by its `@aicat/name` package name from the public npm registry can run its own lifecycle scripts during installation and updates. A bare name follows `latest`. You can also specify a version, tag, or range such as `^1.0.0`. Other sources, including Git repositories, local packages and tarball URLs with the same name, must ship a ready-to-run entry point. Verify the source before installing. Extensions run as your user when launched.

Uninstalling removes the package and its custom source while preserving settings, credentials, and messages. Reinstall recommended extensions from the directory. For other extensions, add the source again.

On macOS, syncing WeCom messages does not require keystrokes. AICat requests permission to simulate keystrokes when you enable the agent for direct chats, groups, or a single conversation. After granting access, return to the same page to continue. Switching accounts or conversations cancels automatic activation.

On macOS 27, if the extension needs file access, select **Open Files & Folders**, expand **aicat** with the cloud icon, and turn on **WeCom**. Return to AICat to retry once. After activation, the extension reconnects when AICat starts.

If the switch turns off when you enable the extension after an upgrade, macOS may still associate the permission with an older signing identity. In **Files & Folders**, select **WeCom** under **aicat** and click the minus button to remove that entry. Retry in AICat to recreate the entry, then turn on WeCom again. Only WeCom needs to be selected under **Files & Folders**.

## Device access in direct chats

On macOS, test the HTTPS MCP service, review its control server and domains, then select **Allow direct chats to use this Tailnet for SSH** and save. Only approve trusted services because the control server supplies SSH host keys. Disabling or removing the service withdraws the route.

Use `ssh user@device.example.org 'hostname'` in a Codex direct chat with a matching fully qualified name on port 22. Verification failures stop the connection. Other tools retain network access. AICat starts tsnet on demand and stops it after 10 idle minutes, retaining the local identity for reuse. See the [extension contract](configuration_CN.md#私聊设备访问).
