# aicat

[English](README.md)

**你的通用 AI 连接工具**

模块化设计，可扩展、可组合。

灵感源自 netcat。

aicat 在你自己的机器上连接 Agent、模型、工具与消息渠道，并提供流量检查。你在自己选用的 Agent 里工作，aicat 在后台运行；桌面窗口用于接入、配置、授权和排查问题。

当前支持 macOS；Windows 主程序提供独立构建入口，真机验收状态见 [开发说明](docs/development.md#windows-主程序)。Go 主进程承载网关，消息扩展按需启动应用内 Bun 宿主；共用一个入口（默认 `127.0.0.1:9981`）。

## 能做什么

| 能力 | 说明 |
| --- | --- |
| HTTP/HTTPS 代理 | 显式代理或接管系统代理；HTTPS 默认直通，按域名选择解密 |
| 流量检查 | 实时列表、按域名或应用筛选、搜索 URL、请求与响应详情、复制 cURL、导出 JSON |
| 供应商接入 | 填写名称、地址和 Key 接入供应商；保留模型列表，按请求接口透明转发，上游错误直接返回 |
| Codex 扩展 | 在 Codex 的模型列表里使用供应商的模型，同时保留 ChatGPT 登录 |
| 企业微信客户端 | 启用时检查登录态并自动准备数据库与密钥，使用原版 SQLite3MC 读取本地数据库与 WAL，增量保存到 Room，重启续读，按会话触发 Agent 并通过 MCP 请求客户端发送文本 |
| 企业微信 BOT | 从推荐列表安装官方插件，配置并通过 Bot 鉴权验证后启用；接收私聊、持久保存 Room 历史，在消息页面按Room配置model与自动处理，通过 MCP 显式发送回复 |
| Agent 接口 | HTTP API 与 MCP 查询实际经过网关的请求 |
| 统一消息 | 企微等渠道按会话进入 Room，支持 Codex 和[自行配置的 ACP Agent](docs/development.md#room-接入-acp-agent)。模型和触发在 Room 设置中管理，回复通过 MCP 显式发送 |
| 外部工具 | [通过 MCP 网关接入 Room](docs/development.md#room-接入外部-mcp) |


## 构建与运行

构建环境与本地安装步骤见 [开发说明](docs/development.md)。应用自带 Bun 与渠道宿主，用户无需安装 Bun；构建时可用 `AICAT_BUILD_BUN` 指定运行时二进制。

```sh
make build
bin/aicat --home "$PWD/build/preview/.aicat"
```

`--home` 指定数据目录，用于隔离体验；省略时使用 `~/.aicat/`。其他入口：

| 命令 | 产物 |
| --- | --- |
| `make app` | 未签名的 `build/desktop/aicat.app` |
| `make cli` | 无界面入口 `bin/aicat-cli`，用 `bin/aicat-cli serve` 运行同一组服务 |
| `make run` | 构建前端后直接运行桌面入口 |

关闭主窗口后 aicat 留在系统托盘继续运行，从托盘或 Dock 重新打开，从托盘菜单退出。

## 接入

让客户端使用 aicat 作为 HTTP 代理：

```sh
curl --proxy http://127.0.0.1:9981 http://example.com
```

- **系统代理**：在「设置 → 代理」开启，默认关闭；退出时恢复原设置。
- **HTTPS 解密**：在「设置 → 代理」安装证书，再到「扩展 → 流量」添加要解密的域名（支持 `*.example.com`）；也可在流量详情里对某个 CONNECT 记录直接启用。未列入的域名保持直通。
- **模型供应商**：在「主页 → 接入供应商」选择供应商并保存密钥，然后让 Agent 指向 aicat（`ANTHROPIC_BASE_URL=http://127.0.0.1:9981` 或 `OPENAI_BASE_URL=http://127.0.0.1:9981/v1`），模型名写作 `供应商 ID/模型`。
- **Codex 运行时**：在「设置 → 通用」查看来源、版本和路径。未检测到可用的 Codex 时，点击「安装 Codex」。aicat 使用内置 Bun 从 npm 安装 `@openai/codex`，只供当前数据目录使用。点击「检查并更新」可升级此副本。已有的系统安装由原渠道更新。下载较慢时可开启「优先使用国内镜像」，先尝试 npmmirror，失败后回退到 npm 官方源。
- **Room 内的 Codex**：由 aicat 启动时自动连接本机模型 API；在「设置 → 通用 → 消息默认模型」设置 `roomDefaults.model`，也可在会话设置中单独选择 `供应商ID/模型ID`，使用供应商密钥，无须 Codex 登录。上游须兼容 Responses API。
- **MCP**：地址为 `http://127.0.0.1:9981/mcp`（Streamable HTTP），`Authorization: Bearer <token>`，token 在数据目录的 `mcp-token`。各客户端的配置片段见「主页 → 接入 Agent」。

MCP 随 aicat 启动。要接入外部工具，打开「设置 → 外部 MCP 服务」，添加 HTTP 或 stdio 服务并选择要共享的工具。每个服务都可以单独停用，内置工具仍然可用。

供应商页面同步完整模型列表，Codex 和 Room 的会话模型选择器只列出已启用的对话模型。升级后，在「主页 → 供应商 → netcat」点击「重新同步」。如果之前手动选过模型，请勾选 `gpt-image-2.6-sunburst` 和 `gpt-image-2.6-flare`。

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

行为配置只有数据目录中的 `aicat.yaml`，首次运行生成。节点设置写入此文件，Room 设置单独保存在各自的 room.json：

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

流量记录保存在有界内存中，超出上限会淘汰或截断，退出即清空；这些上限不影响实际转发。供应商密钥单独存放在数据目录的 `providers.json`（权限 0600），不写入 `aicat.yaml`。

在「扩展 → 官方推荐」里点「安装」，企业微信客户端和 XChat 会从各自 GitHub 仓库的默认分支安装。本机 Git 需要有对应私有仓库的读取权限。

使用 [Linux 微信](https://github.com/fishioon/aicat-wechat-linux) 时，先启动服务，再在「扩展 → 接入 HTTP 消息源」填写服务地址和 Token。其他服务可按 [HTTP 消息接口](docs/message-api.html) 接入。

也可以在「扩展 → 添加」里输入可信的 npm 包名、Git 仓库地址、安装包链接或本地路径。需要指定版本时，把版本写在同一个输入框中，例如 `@publisher/channel@^1.0.0` 或 `https://github.com/owner/repo#main`。停用扩展后点「检查更新」，内置 Bun 会根据已保存的依赖更新。安装时不执行生命周期脚本，仓库应包含可直接加载的插件入口。

在 macOS 27 上首次启用时，若提示需要文件访问权限，点「打开文件与文件夹」，展开云朵图标的 aicat，打开「企业微信」（WeCom），再切回 AiCat。扩展会自动重试一次。启用成功后，重新打开 AiCat 会自动连接。

如果升级后 WeCom 开关一启用就关闭，旧授权可能仍绑定以前的签名。选中「文件与文件夹」里 aicat 下的 WeCom 子项，点减号移除该条记录，再回到扩展页重试。等 WeCom 子项重新出现后再授权。仅需授权 WeCom。
