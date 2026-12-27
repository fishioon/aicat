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
- **Subscriptions** Sign in to ChatGPT under Extensions → Codex or to a mainland China account under WorkBuddy. By default only that Agent uses the account. Choose Add to Providers or sign in and add via Home → Providers → + to let other agents and local apps use enabled models through the local gateway. Calls use your account allowance and require a qualified ID such as `@chatgpt/gpt-6.3-astra`. Removing the provider stops sharing and preserves the login and Room choices. Signing out or uninstalling also stops sharing.
- **Agents** AICat installs and updates Agents under Extensions without requiring a local CLI. The first Agent installed directly becomes the default. Connecting an account from Providers leaves the global choice alone. Use Set as default in the extension to change it. Claude Code and Antigravity CLI use gateway models.
- **Default model** Each Agent saves the first compatible model when one becomes available. Change it in the extension. Signing in, syncing and disabling models preserve existing choices. If a model becomes unavailable, select another one manually.
- **Enabled models** While shared, provider selections apply to every Agent. New models are enabled automatically. Removing a provider restores the full compatible catalog for the original Agent. ChatGPT supports Responses, Chat Completions and Messages. WorkBuddy accounts support Chat Completions.
- **Rooms** Each Room follows the global Agent and its default model unless you select a different Agent or model in Room settings. You can also ask the Agent to list models, switch models or restore its default. Changes apply only to that Room, starting with the next turn.
- **MCP:** Use `http://127.0.0.1:9981/mcp` with Streamable HTTP and `Authorization: Bearer <token>`. The token is stored in `mcp-token` under the data directory. Copy the URL and token from Home → Setup guide → MCP server. Share the token only with trusted apps.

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

Traffic records are held in bounded memory. Records may be evicted or truncated when limits are reached and are cleared on exit. These limits do not affect forwarding. Provider keys are stored separately in `providers.json` under the data directory with permissions `0600`, rather than in `aicat.yaml`.

In **Extensions**, choose [WeCom](https://github.com/fishioon/aicat-wecom-local) or [XChat](https://github.com/fishioon/aicat-xchat#配置项) and select **Install**. Both install from the default branch of a public GitHub repository without a GitHub sign-in. Before enabling XChat, follow the extension’s setup guide to prepare your X app credentials, user credentials, and XChat private key.

For [WeChat for Linux](https://github.com/fishioon/aicat-wechat-linux), start the container and install its managed plugin to configure message filters in AICat. Direct [HTTP connections](message-api.html) apply only server-side rules.

For other sources, go to **Extensions → Add** and enter a trusted npm package, Git repository, archive URL, or local path. Include a version or branch in the same field, for example `@publisher/channel@^1.0.0` or `https://github.com/owner/repo#main`. Disable the extension and select **Check for updates** to have the bundled Bun update the saved dependency. Installation skips lifecycle scripts, so the repository must include a ready-to-load plugin entry point.

Uninstalling removes the package and its custom source while preserving settings, credentials, and messages. Reinstall recommended extensions from the directory. For other extensions, add the source again.

On macOS 27, if the extension needs file access, select **Open Files & Folders**, expand **aicat** with the cloud icon, and turn on **WeCom**. Return to AICat to retry once. After activation, the extension reconnects when AICat starts.

If the switch turns off when you enable the extension after an upgrade, macOS may still associate the permission with an older signing identity. In **Files & Folders**, select **WeCom** under **aicat** and click the minus button to remove that entry. Retry in AICat to recreate the entry, then turn on WeCom again. Only WeCom access is needed.

## Device access in direct chats

On macOS, test the HTTPS MCP service, review its control server and domains, then select **Allow direct chats to use this Tailnet for SSH** and save. Only approve trusted services because the control server supplies SSH host keys. Disabling or removing the service withdraws the route.

Use `ssh user@device.example.org 'hostname'` in a Codex direct chat with a matching fully qualified name on port 22. Verification failures stop the connection. Other tools retain network access. AICat starts tsnet on demand and stops it after 10 idle minutes, retaining the local identity for reuse. See the [extension contract](configuration_CN.md#私聊设备访问).
