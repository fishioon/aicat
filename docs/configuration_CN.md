# AICat 接入与配置

[返回首页](../README_CN.md) · [English](configuration.md)

## 接入

让客户端使用 aicat 作为 HTTP 代理：

```sh
curl --proxy http://127.0.0.1:9981 http://example.com
```

- **系统代理**：在「设置 → 代理」开启，默认关闭；退出时恢复原设置。
- **HTTPS 解密**：在「设置 → 代理」安装证书，再到「扩展 → 流量」添加要解密的域名（支持 `*.example.com`）；也可在流量详情里对某个 CONNECT 记录直接启用。未列入的域名保持直通。
- **模型供应商**：在主页点击「供应商」旁的 +，添加供应商并保存密钥，然后让 Agent 指向 aicat（`ANTHROPIC_BASE_URL=http://127.0.0.1:9981` 或 `OPENAI_BASE_URL=http://127.0.0.1:9981/v1`），在「主页 → 接入指南 → 模型 API」选择并复制 `供应商ID/模型ID`。本机调用无需密钥，客户端强制要求填写时可用 `aicat` 占位。
- **订阅账号** 在「扩展 → Codex」登录 ChatGPT，或在 WorkBuddy 扩展登录国内账号，默认仅供该 Agent 使用。选择「加入供应商」，或从「主页 → 供应商 → +」登录并加入，其他 Agent 和本机应用就能通过本机网关调用已启用的模型，消耗该账号额度。使用完整模型 ID（如 `@chatgpt/gpt-6.3-astra`）。移出供应商会停止共享，保留登录与会话选择。退出或卸载也会停止共享。
- **Agent** AICat 在「扩展」中独立安装和更新 Agent，不需要预装命令行。第一个主动安装的 Agent 自动成为默认，从「供应商」接入账号不会设置默认 Agent。可在扩展详情中点击「设为默认」。Claude Code 和 Antigravity CLI 使用网关模型。
- **默认模型** 每个 Agent 首次获得可用模型时保存第一个兼容模型。之后可在扩展详情中修改。登录、同步或停用模型都不会替换已有选择。模型失效时，需要手动重新选择。
- **模型启用范围** 加入供应商后，所有 Agent 都遵循该供应商的勾选设置。新增模型自动启用。移出后，原 Agent 可再次使用账号提供的全部兼容模型。ChatGPT 支持 Responses、Chat Completions 和 Messages，WorkBuddy 账号支持 Chat Completions。
- **Room** 默认跟随全局 Agent 和该 Agent 的默认模型。可在会话设置中单独选择 Agent 和模型，也可在对话中请 Agent 列出模型、切换模型或恢复默认。切换只影响当前 Room，从下一轮生效。
- **MCP**：地址为 `http://127.0.0.1:9981/mcp`（Streamable HTTP），`Authorization: Bearer <token>`，token 在数据目录的 `mcp-token`。在「主页 → 接入指南 → MCP 服务」复制地址和令牌。只将令牌交给可信应用。

MCP 随 aicat 启动。要接入外部工具，打开「设置 → 外部 MCP 服务」，添加 HTTP 或 stdio 服务并选择要共享的工具。每个服务都可以单独停用，内置工具仍然可用。

供应商页面同步完整模型列表，模型 API 和 Room 的会话模型选择器只列出已启用的对话模型。升级后，在「主页 → 供应商 → netcat」点击「重新同步」。如果之前手动禁用了图片模型，可重新勾选 `gpt-image-2.6-sunburst` 和 `gpt-image-2.6-flare`。

所有 Room Agent 都可以用 `images_models_list` 查看该供应商已启用的 GPT Image 模型，首项是默认值。`images_generate` 使用 `prompt` 绘图，默认优先选 Sunburst，快速出图可指定 `model` 为 `gpt-image-2.6-flare`。工具返回请求的模型 ID 和当前 Room 内的 PNG 路径。支持文件发送的渠道可用 `messages_send` 的 `file.path` 发回图片。

`rooms_list` 搜索会话摘要，`rooms_get` 返回会话基本信息及已知成员的姓名、账号名和头像链接。成员以消息中的 `from` 为键；资料来自渠道缓存，不保证覆盖全部成员，也不代表个人账号授权。

API、MCP 与模型转发只接受本机访问。查询流量：

```sh
curl http://127.0.0.1:9981/api/traffic
```

| 路径 | 内容 |
| --- | --- |
| `GET /api/traffic` | 请求摘要；支持 `limit`、`before`、`host`、`method`、`state`、`q` |
| `GET /api/traffic/{id}` | 单个请求在四个观测位置的 headers 与 body 引用 |
| `GET /api/bodies/{id}` | 已保留的 body 字节；`X-Aicat-Body-State` 表示采集状态 |

## 配置

在「设置 → 代理」修改监听地址或端口后，点击「保存」。代理、API 和 MCP 继续使用当前地址，点击「重启生效」或下次启动时一起切换。重启会中断正在执行的任务。自行配置的外部客户端也需要更新地址。

首次运行会在数据目录生成 `aicat.yaml`。顶层 `prompts` 可按项替换内置提示词，删除或留空即恢复默认。只填写可信内容，不要写入密钥。

- `reply`、`tasks`、`proactive` 分别控制回复与交付、任务处理和群聊主动参与。单个 Room 的提示词仍追加在最后。生效的提示词变化后，下一轮会开启新模型线程，保留 Room 消息记录和上下文。
- `mcp` 和 `tools` 分别配置内置 MCP 指引和按工具名指定的说明。修改后重启 aicat，工具权限不变。

可选的 `gateway.public.directory` 是所有 Codex Room 都能写入的共享绝对路径，只用于公开成品。已有服务对外提供该目录时，可将对应的 HTTP(S) 网址前缀填入 `gateway.public.baseUrl`。重启后，Codex 可主动将非敏感内容发布为网页。公开链接不限制访问者的会话身份，隐私和内部资料须先获明确授权。配置前缀不会自动开通公网访问。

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

流量记录保存在有界内存中，超出上限会淘汰或截断，退出即清空；这些上限不影响实际转发。供应商密钥单独存放在数据目录的 `providers.json`（权限 0600），不写入 `aicat.yaml`。

在「扩展 → 官方推荐」中选择[企业微信](https://github.com/fishioon/aicat-wecom-local)或 [XChat](https://github.com/fishioon/aicat-xchat#配置项)，点击「安装」。两者都从公开 GitHub 仓库的默认分支安装，无需登录 GitHub。启用 XChat 前，请按扩展说明准备 X 应用和账号凭据及 XChat 私钥。

使用 [Linux 微信](https://github.com/fishioon/aicat-wechat-linux) 时，启动容器并安装配套托管插件，在渠道设置中配置消息同步。直接接入 [HTTP 消息源](message-api.html) 时只应用服务端规则。

也可以在「扩展 → 添加」里输入可信的 npm 包名、Git 仓库地址、安装包链接或本地路径。需要指定版本时，把版本写在同一个输入框中，例如 `@publisher/channel@^1.0.0` 或 `https://github.com/owner/repo#main`。停用扩展后点「检查更新」，内置 Bun 会根据已保存的依赖更新。安装时不执行生命周期脚本，仓库应包含可直接加载的插件入口。

卸载会清除安装包和自定义来源，保留配置、凭据和消息数据。重新安装推荐扩展时默认使用官方仓库，其他扩展需重新添加来源。

在 macOS 27 上首次启用时，若提示需要文件访问权限，点「打开文件与文件夹」，展开云朵图标的 aicat，打开「企业微信」（WeCom），再切回 AICat。扩展会自动重试一次。启用成功后，重新打开 AICat 会自动连接。

如果升级后 WeCom 开关一启用就关闭，旧授权可能仍绑定以前的签名。选中「文件与文件夹」里 aicat 下的 WeCom 子项，点减号移除该条记录，再回到扩展页重试。等 WeCom 子项重新出现后再授权。仅需授权 WeCom。

## 私聊设备访问

在 macOS 上测试 HTTPS MCP 服务，核对控制服务器和域名，勾选「允许私聊通过此 Tailnet 连接 SSH」并保存。只启用可信服务，控制服务器会提供设备的 SSH 主机公钥。停用或移除服务即可撤销路由。

Codex 私聊中使用 `ssh user@device.example.org 'hostname'`，填写匹配域名的完整主机名。仅支持 22 端口。验证失败时连接中止，其他工具保留原有联网能力。

服务通过 MCP 的 `capabilities.extensions["ai.netcat/tailnet"]` 声明 `{"controlURL":"https://control.example.org","domains":["*.example.org"]}`。Gateway 核验 Room Token，按服务和调用者隔离本地身份。首次 SSH 连接才启动 tsnet，只有缺少身份或确认需要重新登录时，宿主才带已验证的调用者信息请求 `ai.netcat/tailnet/enroll`。该方法无业务参数，返回 `{owner, hostname, authKey}`，一次性密钥不交给模型。最后一条连接关闭 10 分钟后停止实例，保留本地身份以便下次复用。
