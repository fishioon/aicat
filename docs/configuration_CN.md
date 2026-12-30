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
- **Codex 账号** 在「扩展 → Codex」登录 ChatGPT、刷新状态或退出。账号模型仅供 Codex 自己使用，不出现在网关的模型列表中。
- **npm 下载源** 在「设置 → 通用」选择 npm 官方源（默认）或国内镜像 npmmirror，也可在扩展标题栏切换「npm 国内镜像」。下次安装或更新扩展时生效。镜像同步可能有延迟，找不到新版本时可手动切回官方源。Git、压缩包直链和 ACP 目录地址保持不变。
- **Agent** 在「扩展」中按需安装和更新 Agent，无需预装命令行工具。第一个主动安装的 Agent 自动成为默认，也可在扩展详情中点击「设为默认」。Claude 和 CodeBuddy 直接从 ACP Registry 安装，默认使用各自的账号。Antigravity CLI 见[官方安装适配](https://github.com/fishioon/aicat-plugins/tree/main/plugins/agy)。
- **内部 Agent 的用量** AICat 启动 Agent 时注入当前代理地址（默认 `127.0.0.1:9981`）和公开 CA 路径，无需修改系统代理或系统信任。原生登录由 Agent 处理。代理根据连接携带的临时标识区分 Agent，标识不转发给上游。缺少有效标识的连接按普通代理规则处理，不猜测来源。识别成功后，除「流量」中的解密列表外，代理还会解密 ChatGPT、OpenAI、Anthropic、CodeBuddy 和 DeepSeek 的指定模型域名，包括同一域名的其他请求。仅对识别出的模型调用计量，开启录制时只保存这些原生调用的摘要。WebSocket 按每次模型请求计数，包含预热。绕过代理或未携带标识时可能漏记，缺失的 Token 用量不估算。
- **DeepSeek Harness** 在「供应商」配置支持 Responses API 的模型，然后在「扩展」安装 DeepSeek Harness。它使用内置 Bun 和 AICat 模型网关，无需安装 Node.js、登录 DeepSeek 或重复填写密钥。可在扩展详情切换模型。ACP 支持直接调用工具，暂不支持 PTC 的 `run_code` 程序化工具调用。
- **ACP Registry** 在「扩展 → 添加 → 从 ACP Registry 安装」搜索提供 npm 包的稳定版 Agent。安装和更新会以当前用户身份启动程序，检测 ACP、HTTP MCP 和会话恢复，请只选择可信的包。
- **ACP 模型来源** 在扩展详情选择「Agent 自有账号」或「AiCat 模型网关」。前者通过 ACP 登录，账号仅供该 Agent 使用。点击「刷新状态」重新检查，支持退出时可在此退出。若 Agent 只支持终端登录或未提供登录方式，请按其说明在扩展页显示的独立主目录中手动配置，再点「刷新状态」或「读取模型列表」。网关模式要求 Agent 支持 OpenAI Chat Completions、`OPENAI_BASE_URL` 和 `OPENAI_MODEL`。两个来源分别保存配置和默认模型。切换来源或登录账号后，下次对话会创建新会话。Room 回复需要允许 `aicat` 服务的 `messages_send` 工具。
- **默认模型** 每个 Agent 首次获得可用模型时保存第一个兼容模型。之后可在扩展详情中修改。登录、同步或停用模型都不会替换已有选择。模型失效时，需要手动重新选择。
- **Room** 可以在对话中请 Agent 列出模型、切换模型或恢复默认。切换只影响当前 Room，从下一轮生效。
- **MCP**：地址为 `http://127.0.0.1:9981/mcp`（Streamable HTTP），`Authorization: Bearer <token>`，token 在数据目录的 `credentials/mcp-token`。在「主页 → 接入指南 → MCP 服务」复制地址和令牌。只将令牌交给可信应用。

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

## 预估费用

主页按当前生效的美元单价逐次回算所选时段的 Token 费用。使用订阅账号时，金额表示等量 API 用量的估值。未计价的请求不计入金额。历史记录缺少缓存写入时长时，按短时写入计算。

价格依次取自自定义单价、供应商同步的模型列表、[models.dev](https://models.dev) 的供应商价和原厂价。首次查看有记录的用量时，AICat 在后台更新公共价目表，每天刷新，离线时使用缓存和内置快照。更新只下载公开目录，不上传调用记录。已有供应商可点击「重新同步」读取其报价。

可在 `aicat.yaml` 的 `pricing` 下按供应商 ID（原生调用用主机名）设置倍率和模型单价，重启生效。下例中 `relay` 的目录价和同步价按八折计算，`custom-chat` 直接使用指定的每百万 Token 美元单价。可用 `cache_write_1h` 指定一小时缓存写入价，用 `tiers` 列表的 `above` 设置含缓存的输入 Token 阈值。

```yaml
pricing:
  relay:
    rate: 0.8
    models:
      custom-chat: {input: 2, output: 8, cache_read: 0.2, cache_write: 2.5}
```

## 数据目录

默认数据目录是 `~/.aicat`，可用 `--home` 指定独立目录。首次升级旧目录时，请在启动新版前执行[一次性迁移](development.md#数据目录迁移)。

| 路径 | 用途与维护 |
| --- | --- |
| `aicat.yaml` | 主配置，含用户设置、扩展、供应商、MCP 与定时任务 |
| `credentials/` | 宿主管理的密钥、账号凭据和证书私钥。更新外部证书路径时只使用公开证书 `credentials/ca/mitmproxy-ca-cert.pem` |
| `state/` | Room 数据库、渠道状态、用量记录、已同步的模型目录、插件来源和代理恢复信息，须保留 |
| `rooms/` | 每个 Room 的消息历史、附件和工作文件，随数据库一起备份 |
| `agents/` | 各 Agent 独立的 `account/` 和 `gateway/` 主目录，可能包含原生登录信息和会话 |
| `plugins/` | 安装包及依赖，通过扩展页管理 |
| `cache/` | 可重建的缓存，停机后可清理 |
| `logs/` | 诊断日志，停机后可清理 |

备份前正常退出应用并停止所有使用该目录的服务。整份备份按敏感数据保管。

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

流量记录保存在有界内存中，超出上限会淘汰或截断，退出即清空；这些上限不影响实际转发。供应商名称、接口地址、凭据引用和禁用的模型保存在 `aicat.yaml` 的 `providers` 中。密钥存放在 `credentials/providers.json`（权限 0600），只对保存时的接口地址有效。请在供应商页面更改地址并重新输入密钥。

在「扩展 → 官方推荐」中选择[企业微信](https://github.com/fishioon/aicat-wecom-local)或 [XChat](https://github.com/fishioon/aicat-xchat#配置项)，点击「安装」。两者都从公开 GitHub 仓库的默认分支安装，无需登录 GitHub。启用 XChat 前，请按扩展说明准备 X 应用和账号凭据及 XChat 私钥。

接入企业微信时，先在本机登录目标企业，点「添加账号」，核对账号后打开同一行的开关。首次连接只同步新消息。切换企业和群聊发送的选项在账号的「高级设置」里，详见[企业微信接入说明](https://github.com/fishioon/aicat-wecom-local#使用)。

使用 [Linux 微信](https://github.com/fishioon/aicat-wechat-linux) 时，可启动容器并安装配套托管插件，也可以直接接入 [HTTP 消息源](message-api.html)。

在扩展详情中选中账号，在「会话默认设置」里分别配置私聊和群聊。新账号默认关闭 Agent，连接后仍接收和保存消息。开启后可设置触发规则、Agent、模型、Prompt 和上下文，不会补跑之前收到的消息。

Room 只覆盖单独设置过的字段，定时任务只在 Room 中管理。Agent 和模型可在下拉框中恢复跟随，未指定 Agent 时使用全局 Agent。换用其他 Agent 后，模型跟随新 Agent 的默认值。上下文作为一个完整的 JSON 对象覆盖。

也可以在「扩展 → 添加」里输入可信的 npm 包名、Git 仓库地址、安装包链接或本地路径。需要指定版本时，把版本写在同一个输入框中，例如 `@publisher/channel@^1.0.0` 或 `https://github.com/owner/repo#main`。停用扩展后点「检查并更新」，内置 Bun 会根据已保存的依赖更新。

安装或更新时，仅从 npm 官方仓库按 `@aicat/包名` 直接安装的扩展可以执行自身的生命周期脚本。只填包名时跟随 `latest`，也可指定版本、标签或 `^1.0.0` 这样的范围。其他来源（包括同名 Git 仓库、本地包和下载链接）一律跳过安装脚本，需自带可运行的入口。扩展启动后仍以当前用户身份执行，请核实来源。

卸载会清除安装包和自定义来源，保留配置、凭据和消息数据。重新安装推荐扩展时默认使用官方仓库，其他扩展需重新添加来源。

在 macOS 上，仅同步企业微信消息无需模拟按键。为私聊、群聊或单个会话开启 Agent 时，AICat 会请求发送回复所需的权限。授权后切回原页面即可继续。切换账号或会话会取消本次自动启用。

在 macOS 27 上添加或启用账号时，若提示需要文件访问权限，点「打开文件与文件夹」，展开云朵图标的 aicat，打开「企业微信」（WeCom），再切回 AICat。扩展会自动重试一次。启用成功后，重新打开 AICat 会自动连接。

如果升级后 WeCom 开关一启用就关闭，旧授权可能仍绑定以前的签名。选中「文件与文件夹」里 aicat 下的 WeCom 子项，点减号移除该条记录，再回到扩展页重试。等 WeCom 子项重新出现后再授权。文件访问只需授权 WeCom。

## 私聊设备访问

在 macOS 上测试 HTTPS MCP 服务，核对控制服务器和域名，勾选「允许私聊通过此 Tailnet 连接 SSH」并保存。只启用可信服务，控制服务器会提供设备的 SSH 主机公钥。停用或移除服务即可撤销路由。

Codex 私聊中使用 `ssh user@device.example.org 'hostname'`，填写匹配域名的完整主机名。仅支持 22 端口。验证失败时连接中止，其他工具保留原有联网能力。

服务通过 MCP 的 `capabilities.extensions["ai.netcat/tailnet"]` 声明 `{"controlURL":"https://control.example.org","domains":["*.example.org"]}`。Gateway 核验 Room Token，按服务和调用者隔离本地身份。首次 SSH 连接才启动 tsnet，只有缺少身份或确认需要重新登录时，宿主才带已验证的调用者信息请求 `ai.netcat/tailnet/enroll`。该方法无业务参数，返回 `{owner, hostname, authKey}`，一次性密钥不交给模型。最后一条连接关闭 10 分钟后停止实例，保留本地身份以便下次复用。
