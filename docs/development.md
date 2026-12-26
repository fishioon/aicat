# 开发说明

Go、Bun 和 UI 依赖版本分别以 `go.mod`、`runtime/channel-host/bun.json` 和 lockfile 为准。前端构建需要 Node 22.12+。macOS 应用打包另需带 `actool` 的 Xcode 26+。

## 构建

图标生成器及预览工具位于 `scripts/icon/`，macOS 打包资源位于 `packaging/darwin/`。`build/` 只存放可重新生成的产物，可以整目录删除；Make 自动生成其中的 `go.mod`，用于隔离临时 Go 文件。`make clean` 删除 `build/`、`bin/`、MyGo 缓存和前端产物；需要长期保留的验收工件与安装备份应先复制到仓库外。

| 命令 | 用途 |
| --- | --- |
| `make build` | 生产桌面二进制 `bin/aicat` |
| `make cli` | 无界面入口 `bin/aicat-cli` |
| `make app` | 待签名应用 `build/desktop/aicat.app` |
| `make dist` | MyGo 分发打包 |
| `make bindings` | 从 Desktop 服务生成前端类型客户端 |
| `make frontend` | 生成绑定、检查并构建前端 |
| `make run` | 构建并启动开发版；验证时自行指定隔离 Home |

直接使用标准 `go` 命令构建，依赖以 `go.mod` 和 `go.sum` 为准。Apple Silicon 构建默认下载 [bun.json](../runtime/channel-host/bun.json) 锁定的官方 Bun 并校验 SHA-256，其他本机构建使用 PATH 中的 Bun。可用 `AICAT_BUILD_BUN` 指定同版本可执行文件。发布构建固定使用官方 Bun。应用的最低 macOS 版本取主程序和 Bun 两个可执行文件要求的较高值。

前端开发可分别运行 `npm --prefix ui run dev` 和 `MYGO_DEV_URL=http://127.0.0.1:5173 bin/aicat-dev --home <隔离目录>`；先生成绑定和开发二进制。生产构建忽略开发 URL。生成绑定不能启动服务、读取 Home 或操作 OS。

## Room 的 Codex 运行时

Room 使用 Codex 时，回复结束后若上下文已占有效窗口的 15%（百万窗口约 15 万 Token），就提前压缩，为下一轮留出空间。执行中仍保留 20 万 Token 的自动压缩上限，小窗口模型可能更早触发。[启动参数](../internal/agent/client.go)仅作用于 Room 启动的进程，不修改全局 Codex 配置。

aicat 启动时从本地供应商配置和 `provider-models.json` 生成 `cache/codex-models.json`，保存供应商、同步模型或调整启用范围后会更新这份缓存。Room 启动 Codex 时通过 `model_catalog_json` 传入文件路径，子代理可以用 `供应商 ID/模型 ID` 指定已启用的对话模型。已加载的会话会沿用原目录，直到重新加载。

所有 Agent 共用「设置 → 通用 → 命令搜索路径（PATH）」中的目录（`aicat.yaml` 顶层 `extraPaths`）。重启后按列表顺序优先查找，再查找继承的 `PATH`。未配置或清空列表时使用本机已有的常用目录。只添加可信目录，避免同名命令被替换。

Room 优先使用 `messageExecution.codexBinary`，路径失效时会提示修正。未指定时，使用 `PATH` 中支持 Room 的 `codex` 命令。命令不可用时，使用[扩展管理的私有副本](configuration_CN.md#接入)。更新扩展后，正在执行的任务结束时会切换到新版本。开启 `messageExecution.codexMirror` 时，优先从 npmmirror 下载，下载失败回退到 npm 官方源。

## Room 接入 ACP Agent

在「扩展 → 添加 → 自定义安装插件」安装可信的 ACP 包，然后在会话设置中选择 Agent。包的 `package.json` 示例见下方。

```json
{
  "name": "@example/assistant",
  "version": "1.0.0",
  "bin": { "assistant": "./bin/assistant.js" },
  "aicat": {
    "api": 1,
    "id": "example-assistant",
    "agent": { "protocol": "acp", "bin": "assistant", "args": ["--acp"] }
  }
}
```

`aicat.id` 在扩展与本地 Agent 中须唯一，`codex` 保留给官方包。`agent.bin` 选择包内可由 Bun 运行的 npm 入口。安装禁用生命周期脚本。查询模型和处理消息时会以当前用户身份运行入口，通过标准输入输出使用 ACP。卸载保留会话设置，恢复同一 ID 后可重新使用。

已有本地 CLI 或 ACP 适配器也可以直接配置。完成登录或配置模型凭据后，退出 aicat，将需要的条目合并到数据目录的 `aicat.yaml`（默认 `~/.aicat/aicat.yaml`）中，保留已有的 `messageExecution` 设置。

以下示例适用于 macOS 和 Linux。键名是 Room 中显示的 Agent ID。命令不在[上述搜索路径](#room-的-codex-运行时)中时请写绝对路径。使用 CodeBuddy 时请先替换下面的项目路径前缀，使用 Gemini 时请替换策略文件路径。

`args` 用于每次启动。只有新建或恢复 Room 对话时才追加 `roomArgs`，查询模型列表时不追加。aicat 将 `roomArgs` 中的 `${roomDir}` 替换为当前 Room 工作目录的物理绝对路径，`${roomId}` 替换为当前 Room 的原始 ID。每一项作为一个参数直接传递，不执行 shell 展开。权限规则由 Agent 解释，不要把路径拼入 shell 命令。

```yaml
messageExecution:
  acpAgents:
    codebuddy:
      command: /usr/bin/env
      args: ["CODEBUDDY_DEFER_TOOL_LOADING=false", "codebuddy", "--acp", "--permission-mode", "dontAsk"]
      roomArgs:
        - --allowedTools
        - "mcp__aicat__*"
        - "Read(/${roomDir}/**)"
        - "Write(/${roomDir}/**)"
        - "Edit(/${roomDir}/**)"
        - "Read(~/.codebuddy/projects/Users-alex-.aicat-rooms-${roomId}/memory/**)"
        - "Write(~/.codebuddy/projects/Users-alex-.aicat-rooms-${roomId}/memory/**)"
        - "Edit(~/.codebuddy/projects/Users-alex-.aicat-rooms-${roomId}/memory/**)"
    claude:
      command: claude-agent-acp
    gemini:
      command: /usr/bin/env
      args: ["GEMINI_CLI_NO_RELAUNCH=true", "gemini", "--acp", "--policy", "/path/to/aicat.toml"]
      roomArgs: ["--approval-mode", "auto_edit"]
    dsh:
      command: dsh
      args: ["acp"]
```

### Room 工具与文件权限

aicat 为每个 Room 会话注入名为 `aicat` 的 MCP 服务和访问凭据，无需手动添加服务器。宿主拒绝 ACP 的交互式工具权限请求。外部 MCP 工具通过 [URL Elicitation](https://modelcontextprotocol.io/specification/2026-07-28/client/elicitation) 请求授权时，宿主只在发起请求的本人私聊展示来源和完整 HTTPS 地址。用户自行打开链接并回复后再继续。下列通配规则会预先允许该服务提供的所有工具，包括以后新增的工具。请确保没有其他同名服务，按需缩小授权范围。

**[CodeBuddy](https://www.codebuddy.ai/docs/cli/permissions)**（`@tencent-ai/codebuddy-code`）保留[自动记忆](https://www.codebuddy.ai/docs/cli/memory)。上例对应 `/Users/alex/.aicat/rooms/<Room ID>`。按实际数据目录修改三处 `Users-alex-.aicat-rooms-`，可在查询模型后核对 `~/.codebuddy/projects/` 下以该 Room ID 结尾的项目名。保留 `${roomId}`，不要用通配符覆盖其他项目。若 CLI 使用其他记忆路径，请按该路径配置，避免多个 Room 共用一个项目记忆目录。

`Read(/${roomDir}/**)` 展开后以 `//` 开头，表示绝对路径。数据目录名含通配符等规则字符时，应按 CLI 规则转义或使用独立启动脚本。`dontAsk` 会拒绝仍需询问的操作。关闭工具延迟加载可直接调用 MCP，避免为通用延迟调用工具额外授权。

**[DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness)**（`@deepseek-ai/dsh`）使用 `dsh acp`，保留 `workspace-write`。此模式也允许写入系统临时目录，请将正式数据目录放在临时目录之外。

**[Claude Code](https://github.com/agentclientprotocol/claude-agent-acp)** 需要安装适配器 `@agentclientprotocol/claude-agent-acp`。在对应 Room 的 `.claude/settings.local.json` 中合并以下 [`permissions.allow`](https://code.claude.com/docs/en/permissions) 规则，将示例路径替换为当前 Room 的真实路径。此文件由 Claude Code 读取，不支持 aicat 参数占位符。

```json
{
  "permissions": { "allow": ["mcp__aicat__*", "Edit(//Users/alex/.aicat/rooms/<Room ID>/**)"] }
}
```

**[Gemini CLI](https://geminicli.com/docs/reference/policy-engine/)**（`@google/gemini-cli`）需允许在目标 Room 工作目录运行。`auto_edit` 允许在工作区编辑文件。将以下内容保存为上面 `--policy` 指定的 `aicat.toml`。示例通过 `env` 关闭 CLI 二次启动，避免退出时子进程仍占用 MCP 连接。

```toml
[[rule]]
mcpName = "aicat"
toolName = "*"
decision = "allow"
priority = 900
```

### 选择 Agent

启动 aicat，在「消息」中打开目标 Room 的设置，选择配置的 Agent ID 和模型。若使用了 `roomDefaults.agent`，请确保该 ID 已注册。能列出模型只说明 Agent 可以启动，若会话能运行却无法回复，请检查该 Agent 对 `aicat` 服务的 `messages_send` 授权。

其他 Agent 同样按 `command` 和 `args` 注册，需支持 ACP v1、HTTP MCP 和会话恢复（`session/load` 或 `session/resume`）。启动命令应在标准输入关闭后退出并释放 MCP 连接。Agent 的内置工具和其他 MCP 由它自己的配置管理。只运行可信的 Agent，Room 工作目录本身不提供进程隔离。

## Windows 主程序

在 macOS、Linux 或 Windows 上运行 `python3 scripts/build-windows.py`（Windows 可用 `python`），或在有 Make 的环境运行 `make windows`。需要 Go、Node.js、npm 和 Python 3.9+；无需 Xcode 或本机 Bun。默认构建 Windows x64，`--arch arm64` 构建 Windows ARM64。只有复用本轮已构建的前端时才加 `--skip-frontend`。

脚本从固定的官方 Bun release 下载目标架构的 ZIP，并校验 `bun.json` 中的 SHA-256。它独立准备 Windows 运行资源，不覆盖 `bin/channel-host` 的本机资源。产物位于 `build/windows-<arch>/aicat-<version>-windows-<arch>.zip`，同目录保存构建命令、日志和文件摘要。不要用 `GOOS=windows make build` 或 MyGo 的跨平台 `dist` 命令代替此入口，后者的资源列表仍用于本机打包。

解压后保留整个 `aicat/` 目录：`aicat.exe` 是嵌入前端的桌面程序，`aicat-cli.exe serve` 是控制台入口，`channel-host/` 包含同架构的 `bun.exe` 和渠道脚本。桌面运行需要 WebView2 Runtime。用户不必安装 Node.js、Bun 或 Go；可在「扩展」中按需安装 Agent。当前交付便携 ZIP，不包含安装器或 Windows 签名。

Windows 文件读取沿用 `os.Root` 的目录边界，并校验普通文件及打开前后身份。文件内容仍在重命名前同步；Windows 不对目录句柄执行 `fsync`，不能承诺与 Unix 目录同步相同的断电持久性。OpenClaw 兼容层在 Windows 复制包内文件并校验内容，避免要求管理员或开发者模式来创建符号链接。

本轮验证范围为交叉构建、实际 ZIP 内容检查和 macOS 上的生产入口回归；Windows 真机桌面与渠道运行验收仍待执行。企业微信客户端的 Windows 读取和发送、系统代理及系统证书信任不在本轮范围。

可以在构建机检查实际 ZIP：

```sh
python3 e2e/windows-package.py build/windows-amd64/aicat-0.1.0-windows-amd64.zip --output build/windows-amd64/inspection
```

在 Windows 测试机的仓库中，以解压到 `C:\aicat-test\aicat` 为例，编译验收安装工具并运行生产入口验收（PowerShell）：

```powershell
go build -o C:\aicat-test\aicat\runtime-install.exe e2e/runtime-install.go
python e2e/runtime.py --binary C:\aicat-test\aicat\aicat-cli.exe --installer C:\aicat-test\aicat\runtime-install.exe --output build\windows-runtime-check
```

该验收只使用本机夹具和全新隔离 Home，检查真实插件安装、内置 Bun 启动、Room 与媒体引用落盘、正常退出与重启。输出目录必须不存在，报告和日志保存在其中。它不操作真实聊天账号、不验证 Windows 企微，也不代替双击桌面程序后的 WebView2 和界面验收。

## 验证

| 范围 | 命令 |
| --- | --- |
| Go 测试、vet、前端类型和翻译 | `make check-fast` |
| 前端类型、格式与脚本语法 | `make frontend-check` |
| Go 格式和宿主语法 | `make fmt-check channel-check` |
| 增量后台验收构建 | `make frontend-e2e e2e-fast`；仅 Go 改动可省略 frontend-e2e |
| 带 race 的完整验收构建 | `make e2e-build` |
| 生产构建、打包和 smoke | `make verify` |
| 整轮结束的完整后台 E2E | `make e2e` |

按改动选择检查，不重复运行已经通过且未受后续改动影响的项目。全套 E2E 在确有需要时放到开发结束执行，不要求每次修改都跑全量；产物回收机制使用 `make artifacts-check`，涉及构建接入时再验证实际构建入口。不在只读检查中运行 `format` 改写文件。

后台验收的统一入口会管理隔离环境和证据。首次准备依赖执行 `npm --prefix e2e ci`，构建后可指定场景：

```sh
python3 e2e/prototype.py --background --scenarios rooms messages --output build/check-<run>
```

Room 详情 MCP 的定向验收覆盖渠道资料入库、成员 ID 匹配、头像缺失、资料更新及错误请求。使用当前构建运行：

```sh
python3 e2e/prototype.py --background --scenarios rooms messages connect mcp mcp-aggregate --output build/room-details-<run>
node e2e/rooms.cjs bin/aicat-e2e build/room-details-live-<run> details-live
```

第二条命令使用本机已登录的 Codex 和真实模型，沿用生产 Room 指引，让两位同名成员分别请求自己的头像链接。渠道与头像资料使用夹具，回复只进入隔离渠道；输出包含模型记录、MCP 调用及报告，不向真实聊天发送消息。可用 `AICAT_LIVE_CODEX` 指定 Codex 可执行文件。

常用场景名：`provider`、`connect`、`mcp-aggregate`、`extension-lifecycle`、`extension-source`、`rooms`、`messages`、`schedules`、`traffic-browse`、`traffic-content`、`certificate`、`system-proxy`、`sidebar-resize`。完整列表和命令映射在 `e2e/prototype.py`，单场景也可直接运行对应脚本并指定全新输出目录。

ACP 的定向入口为 `node e2e/rooms.cjs bin/aicat-e2e build/agents-<run> agents`；`agents-cli` 使用已安装的真实 CLI、隔离认证配置和本地模型夹具。附件入口为 `node e2e/room-attachments.cjs bin/aicat-e2e build/attachments-<run>`，验证真实 Codex app-server 和本地模型夹具的图片读取与显式回复，同时验证供应商 API 接入、无登录运行、多 Room 模型及重启恢复；其中无历史子线程是测试场景指定的读取方式，不是产品强制策略。

用 `node e2e/room-attachments.cjs bin/aicat-e2e build/images-<run> image-models` 验证 Room 生图。真实 Codex app-server 连接本地模拟供应商和测试渠道，依次检查默认 Sunburst、指定 Flare 的上游请求、PNG 内容和回传目标。该用例不使用真实上游凭据，也不发送群消息。

`room-background` 场景使用真实 Codex 和本地模型夹具，验证主回合结束后能先回答同一 Room 的新消息，子任务随后通过 `messages_send` 直接回报结果或失败。

默认浏览器 headless，应用设置 `AICAT_E2E_BACKGROUND=1`。测试使用隔离 `--home`、本地平台和模型夹具，OS 授权使用适配器，不修改真实账号、钥匙串或系统代理。浏览器默认使用已安装 Chrome，可由 `AICAT_CHROMIUM` 指定路径。

`e2e/desktop.cjs` 与 `prototype.py --only desktop` 会操作真实窗口，须先取得同意；`prototype.py` 无参数同样会操作桌面。真实模型、平台发送和系统授权单独明确范围。`room-attachments.cjs ... real-model` 和 `schedules.cjs ... real-agent` 须显式设置 `AICAT_TEST_PROVIDER_URL`、`AICAT_TEST_PROVIDER_KEY`、`AICAT_TEST_MODEL`，经 aicat 供应商 API 调用，不复用个人 ChatGPT 登录。后台通过不代表这些入口通过。

从正常用户入口走通受影响场景，并核对落盘文件或实际调用结果。报告标明夹具和未覆盖部分，保存命令、二进制摘要、日志与必要截图；不把凭据写入可分享的证据。

统一入口和构建验收 `e2e/build.py` 将报告、日志、截图与依赖信息保存到本轮 `evidence/`。成功后删除 `work/`（包括测试安装环境和验收 ZIP）；最近三轮普通失败环境最多保留 14 天，普通证据也保留 14 天。`--archive` 永久保留证据，不永久保留工作环境。运行开始和结束都会清理；如果进程异常退出，下次清理会把无人占用的运行标记为中断，收集已有证据，再按失败规则回收。

`make e2e-clean` 同时回收登记工件和 `build/` 下超过 14 天未修改的临时文件、独立脚本输出及审查目录，以目录内最新修改时间判断。它保留 `go.mod`、`app-icon/`、`desktop/`、活跃进程使用的路径及归档证据；不跟随符号链接。常用构建入口会自动执行它，期限到后在下次构建、测试或显式清理时回收，不依赖后台定时任务。长期资料、安装备份不要直接放在临时目录，应移到仓库外。

单独验收或临时调查优先使用 `python3 e2e/artifacts.py run -- <命令> '{work}'`，将产物写进 `{work}`，获得成功后即时回收；直接运行脚本的输出只受上述 14 天兜底清理。`make artifacts-check` 在隔离目录验证整个生命周期，包括中断、到期、进程占用和符号链接；`make verify` 也包含此检查。外部扩展的专属验收在各自仓库运行 `npm run e2e -- --aicat ../aicat`。

## 重启运行中的应用

aicat 可能承载当前聊天的网络。先准备构建产物、启动和检查命令，再用一个本地脚本连续完成正常退出、启动与就绪检查，避免依赖退出后的网络。失败立即回退可用版本，保留日志；不在停机后才构建或排查。

## 本地构建与已安装应用

`make app` 生成待签名应用，`make verify` 不包含证书签名或安装，不覆盖已安装应用。Go 的 macOS arm64 可执行文件可能带有编译器生成的 ad-hoc 临时签名；这种本机构建可以启动，但不代表整个 `.app` 的资源签名完整，也不提供跨版本固定的证书身份。不得将待签名产物直接覆盖安装。

### macOS 日常更新与对外发布

本地和 mini 的日常更新使用 `daily`。执行 App 或 DMG 公证前，遵循[公证授权约定](../AGENTS.md#分支与发布)。两条流程都在 Apple Silicon 开发机上构建，运行 `make verify`，在副本中写入构建号和 Git 提交号，先签内置 Bun，再签整个 App。两者都保留安全时间戳、Hardened Runtime 和签名校验。时间戳服务需要联网，与提交公证是两个步骤。

开发机的登录钥匙串需要公司团队 Shenzhen Siyun Technology Co., Ltd. 的 `Developer ID Application` 证书及配对私钥。用 `security find-identity -v -p codesigning` 核对身份，将 `TEAM_ID` 设为证书名称末尾括号中的团队编号，`BUILD_NUMBER` 设为本次构建号，例如 `2612.14.2`。每次构建用新目录。钥匙串授权由用户在系统弹窗中完成，私钥留在开发机。身份缺失或不唯一时停止，不回退到本地自签或 ad-hoc。

#### 日常更新

```sh
daily="build/daily-${BUILD_NUMBER}"
python3 scripts/release-macos.py daily --team "$TEAM_ID" --build "$BUILD_NUMBER" "$daily"
```

产物为 `aicat.app`、`daily.zip` 和 `daily.json`。清单中 `notarized` 为 `false`。本地使用已签名的副本，mini 使用同一次构建的 ZIP 和清单，无需在 mini 再签名。此流程不上传、不等待公证，也不要求公证票据。按系统策略检查安装和启动结果。若目标机器拦截日常包，保留原安装并报告，不能关闭 Gatekeeper 或移除隔离属性。

#### 正式对外发布

Xcode 需要登录公司团队账号。使用独立的发布目录，不能将日常 ZIP 改名后对外分发。

```sh
release="build/release-${BUILD_NUMBER}"
python3 scripts/release-macos.py submit --team "$TEAM_ID" --build "$BUILD_NUMBER" "$release"
```

`submit` 在签名后创建 Xcode 归档并向苹果提交公证。Xcode 导出时可能再次签名。若返回码为 2，苹果仍在处理。用原提交目录续查，无需重新签名或上传。

```sh
python3 scripts/release-macos.py finish "$release" --wait 1800
```

仅在票据验证和 Gatekeeper 检查通过后才生成 `notarized/aicat.app`、`release.zip` 和 `release.json`，新清单中 `notarized` 为 `true`。上传或导出失败时检查 Xcode Organizer 里的原归档，避免重复提交。

制作拖拽安装包需在 Python 环境中安装 `dmgbuild==2.0.0`。首次使用按[苹果说明](https://developer.apple.com/documentation/security/customizing-the-notarization-workflow)运行 `xcrun notarytool store-credentials aicat` 配置钥匙串。Xcode 登录只用于上面的 App 公证。

```sh
python3 scripts/release-macos.py dmg "$release"
xcrun notarytool submit "$release"/pending/AICat-*.dmg --keychain-profile aicat --wait
# 仅在 Apple 返回 Accepted 后执行
python3 scripts/release-macos.py finish-dmg "$release"
```

保留提交 ID。等待中断时用 `xcrun notarytool wait "$SUBMISSION_ID" --keychain-profile aicat` 续查。只分发发布目录顶层的 DMG 和配套的 `.sha256` 文件，`pending/` 内的镜像尚未完成票据验证。

#### 安装与验收

脚本只构建和打包。日常安装路径为开发机 `~/Applications/aicat.app` 和 mini 的 `/Applications/aicat.app`，两处均以 `fish` 用户启动。mini 已于 2026-12-14 迁移到公司 Developer ID。开发机第一次从历史自签或临时签名切换时，先确认旧包来源并保留可恢复的副本，切换后可能需要重新授予系统权限。签名损坏或来源不明时停止覆盖。

1. 核对 ZIP、主程序和 Bun 的 SHA-256 与清单一致，检查构建号、提交号、团队和 `ai.netcat.aicat` 标识。使用 `codesign --verify --deep --strict` 校验应用，并单独校验 `Contents/Resources/channel-host/bun`。主程序申请 Apple 事件权限，只有 Bun 启用 JIT 并允许加载渠道插件的原生库。
2. 对已使用 Developer ID 的安装，核对新旧 TeamIdentifier，并双向验证 designated requirement。Xcode 导出的正式包和日常包的规则文本可能不同。将 `old` 和 `new` 分别设为已安装和待安装路径，以下检查失败时停止切换。

   ```sh
   (
     set -e
     old_req=$(codesign -d -r- "$old" 2>&1 | sed -n 's/^designated => //p')
     new_req=$(codesign -d -r- "$new" 2>&1 | sed -n 's/^designated => //p')
     test -n "$old_req"
     test -n "$new_req"
     codesign --verify --strict -R "=$old_req" "$new"
     codesign --verify --strict -R "=$new_req" "$old"
   )
   ```

3. 将应用放到目标路径同一卷上的临时目录，复核签名。通过应用菜单正常退出，等系统代理恢复并确认进程结束。不要用 `kill -TERM` 代替正常退出。原子替换应用，保留旧包直至验收通过。日常部署只替换应用，保留 `~/.aicat/`，不要从暂存目录复制 `plugins/` 或 `channel-catalog.json`。需要同步更新插件时，使用[扩展的推荐源](configuration_CN.md#配置)，不要指定版本或部署归档路径。
4. 在最终路径复核签名后启动，验证进程路径、网关 API、原生主页、渠道宿主、配置和系统代理状态。失败时正常退出并恢复原包。记录提交、摘要、签名及就绪检查结果，验收通过后清理临时安装副本。安装备份和验收工件不入库。

## 渠道账号迁移

`rooms.db` 版本 5 按平台和账号保存 Room，按接入来源保存游标。旧库必须先停机备份并离线迁移，启动时不会改写旧库。托管插件的 `plugin_id` 对应清单的 `aicat.id`，平台与账号按 [Channel API v1](message-api.html) 核对。切勿仅根据登录名合并账号。

### 版本 1 和 2 离线迁移

停止旧版和渠道写入，完整备份 Home。只在隔离副本上运行转换。用 `SELECT DISTINCT channel, source FROM rooms` 清点旧库，结合平台登录身份和旧配置逐一核实账号。在 Home 外准备映射清单，每个旧渠道一项。同一旧渠道存在多个来源时先核实归属，工具不会合并记录。

```yaml
- old_channel: wecom-local
  source: "从旧库原样复制的 source"
  channel: {plugin_id: wecom-local, channel_id: wecom, username: local}
  me_id: "平台原始账号 ID"
  state_dir: state/wecom-local/旧账号目录
  cursor_file: state/wecom-local/旧账号目录/cursor-旧标识.json
```

独立 HTTP 服务在 `channel` 中用 `endpoint` 替换 `plugin_id`。需要补充连接密码时，另用 `password_file` 指向仅当前用户可读的密钥文件。`state_dir` 和 `cursor_file` 使用相对旧 Home 的路径，仅在确实没有对应状态时省略。游标选用宿主的消费位置或旧渠道确认的读取位置，XChat 的上游事件记录随状态目录保留，不能用作宿主游标。

```sh
go run ./cmd/migrate-rooms -home /backup/old -out /backup/new -accounts /backup/accounts.yaml
```

输出必须是尚不存在的同级目录。转换失败时源目录保留，修正冲突后重新运行。成功后在新副本中更新托管插件至 API 4，原 Room ID 和目录保持不变。核对账号、Room 数量、目录、历史、上下文、凭据、游标和定时任务。用隔离服务验证尚未收到新消息时的任务路由，确认无误后再整体切换。回退时停写并恢复原版本和完整旧 Home，勿混用两版的数据库、目录和配置。连接协议见 [Channel API v1](message-api.html)。

## 渠道账号身份资料

Agent 通过 Room ID 和 Room Token 连接本地 MCP 网关。网关在会话调用 HTTP 上游时自动发送由会话身份生成的 `X-Aicat-*` 请求头，请只接入可信的服务。上游使用自己的服务凭据，不接收 Room Token。连接测试、工具发现和 stdio 不发送会话身份头。

`X-Aicat-Channel` 是渠道 ID，`X-Aicat-Account-Id` 传递路径转义的平台账号 ID。`X-Aicat-Username` 可附带路径转义的登录名，仅作为连接信息转发，不参与 MCP 鉴权或 Room 绑定校验。私聊 MCP 的 `X-Aicat-Peer` 只取非本人入站消息的 `from`，不从 Room ID 反推。
渠道可在 `GET /v1/room` 响应的 `members` 数组中按平台账号 ID 提供成员资料。
宿主仅将发送者的姓名和头像 编码为 UTF-8 JSON 的无填充 base64url，置于 `X-Aicat-Peer-Profile`；
资料用于账户展示，不参与授权。会话资料和头像不能用来推断账号。
同一私聊身份的资料变化会让 Codex 卸载并恢复原线程以应用最新头。私聊发送者或其渠道身份变化时，消息分批处理，不追加到旧回合，也不沿用旧身份的模型线程。群聊没有个人权限，多人仍可在同一个 Room 中连续对话。

跨仓库入口为 X 扩展 E2E 产出的 `identity-headers.json`，接续 netcat Web 的账户绑定 E2E，详见其 e2e/README.md。

## Room 接入外部 MCP

在「设置 → 外部 MCP 服务」添加可信的 HTTP 服务，配置服务凭据并选择要共享的工具。
Room 连接本机 aicat 网关。网关按会话隔离上游连接，向 HTTP 上游传递已校验的 Room 身份。
服务端仍须校验调用者权限。共享助手使用独立系统账号，避免复用个人凭据。

## macOS 虚拟工作屏

在「设置 → 通用 → 虚拟工作屏」选择已运行的应用，再打开开关。每次管理一个应用的普通窗口。新开窗口后可点「重新移入窗口」。关闭开关或正常退出 aicat 会恢复原位置和尺寸。切换应用前先关闭工作屏。选择只在当前进程有效。

需要辅助功能权限、实体主屏和可用的 macOS 私有显示接口。全屏、最小化、模态窗口及多个同一应用实例不参与搬移。窗口恢复失败或有其他应用的窗口留在工作屏上时，先处理提示再重试关闭。强制退出、系统注销或拔掉显示器时无法保证恢复。

工作屏是同一登录会话中的 1920 × 1080 扩展屏，仍共享登录会话、剪贴板、鼠标、键盘与前台焦点，只负责将所选应用窗口移入虚拟屏并在关闭或退出时恢复原位置。

原生实现沿用历史提交 `47db803` 中的 Yomado 显示管理代码，保留[原始许可](../internal/workscreen/YOMADO-LICENSE.txt)。在 Mac 上用以下命令运行独立测试应用。测试会临时创建一块真实的虚拟显示器，专用构建只允许选中测试应用。

```sh
make frontend-e2e bin/channel-host/.ready
go build -tags e2e,workscreencheck -o bin/aicat-workscreen-e2e ./cmd/aicat
node e2e/work-screen.cjs bin/aicat-workscreen-e2e
```
