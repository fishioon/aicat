# 开发说明

Go、Node、Bun 和 UI 依赖版本分别以 `go.mod`、`ui/package.json`、`runtime/channel-host/bun.json` 和 lockfile 为准；当前需要 Go 1.27.4+、Node 22.12+、Bun 1.4.5。macOS 应用打包另需带 `actool` 的 Xcode 26+。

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

直接使用标准 `go` 命令构建，依赖以 `go.mod` 和 `go.sum` 为准。构建宿主使用 `AICAT_BUILD_BUN` 或 PATH 中指定版本的 Bun；成品使用应用内运行时。

前端开发可分别运行 `npm --prefix ui run dev` 和 `MYGO_DEV_URL=http://127.0.0.1:5173 bin/aicat-dev --home <隔离目录>`；先生成绑定和开发二进制。生产构建忽略开发 URL。生成绑定不能启动服务、读取 Home 或操作 OS。

## Windows 主程序

在 macOS、Linux 或 Windows 上运行 `python3 scripts/build-windows.py`（Windows 可用 `python`），或在有 Make 的环境运行 `make windows`。需要 Go、Node.js、npm 和 Python 3.9+；无需 Xcode 或本机 Bun。默认构建 Windows x64，`--arch arm64` 构建 Windows ARM64。只有复用本轮已构建的前端时才加 `--skip-frontend`。

脚本从固定的官方 Bun release 下载目标架构的 ZIP，并校验 `bun.json` 中的 SHA-256。它独立准备 Windows 运行资源，不覆盖 `bin/channel-host` 的本机资源。产物位于 `build/windows-<arch>/aicat-<version>-windows-<arch>.zip`，同目录保存构建命令、日志和文件摘要。不要用 `GOOS=windows make build` 或 MyGo 的跨平台 `dist` 命令代替此入口，后者的资源列表仍用于本机打包。

解压后保留整个 `aicat/` 目录：`aicat.exe` 是嵌入前端的桌面程序，`aicat-cli.exe serve` 是控制台入口，`channel-host/` 包含同架构的 `bun.exe` 和渠道脚本。桌面运行需要 WebView2 Runtime。用户不必安装 Node.js、Bun 或 Go；Agent 可执行文件仍按现有配置单独提供。当前交付便携 ZIP，不包含安装器或 Windows 签名。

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

该验收只使用本机夹具和全新隔离 Home，检查真实插件安装、内置 Bun 启动、Room/图片落盘、错误文件拒绝、正常退出与重启。输出目录必须不存在，报告和日志保存在其中。它不操作真实聊天账号、不验证 Windows 企微，也不代替双击桌面程序后的 WebView2 和界面验收。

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

常用场景名：`provider`、`codex`、`mcp-aggregate`、`extension-lifecycle`、`extension-source`、`rooms`、`messages`、`schedules`、`traffic-browse`、`traffic-content`、`certificate`、`system-proxy`、`sidebar-resize`。完整列表和命令映射在 `e2e/prototype.py`，单场景也可直接运行对应脚本并指定全新输出目录。

ACP 的定向入口为 `node e2e/rooms.cjs bin/aicat-e2e build/agents-<run> agents`；`agents-cli` 使用已安装的真实 CLI、隔离认证配置和本地模型夹具。附件入口为 `node e2e/room-attachments.cjs bin/aicat-e2e build/attachments-<run>`，验证真实 Codex app-server 和本地模型夹具的图片读取与显式回复，同时验证供应商 API 接入、无登录运行、多 Room 模型及重启恢复；其中无历史子线程是测试场景指定的读取方式，不是产品强制策略。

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

### macOS 正式发布

在 Apple Silicon 开发机上操作。Xcode 需要已登录的公司团队账号，登录钥匙串中需要该团队的一张有效 `Developer ID Application` 证书和对应私钥。用 `security find-identity -v -p codesigning` 核对身份。将 `TEAM_ID` 设为公司团队编号，`BUILD_NUMBER` 设为本次构建号，例如 `2612.14.1`。每次新提交使用独立目录。

```sh
release="build/install-${BUILD_NUMBER}"
python3 scripts/release-macos.py submit --team "$TEAM_ID" --build "$BUILD_NUMBER" "$release"
```

`submit` 运行 `make verify`，复制应用，写入构建号与 Git 提交号，依次为 Bun、应用签名，最后用 Xcode 向苹果提交公证。Xcode 导出时可能再次签名。钥匙串弹窗由本机用户处理，私钥留在开发机。主程序允许申请 Apple 事件权限。仅 Bun 启用 JIT 和加载独立签名的渠道原生库，供插件的 FFI 调用使用。

若返回码为 2，苹果仍在处理。用原目录续查，无需重新签名或上传。

```sh
python3 scripts/release-macos.py finish "$release" --wait 1800
```

成功后核对 `release.json` 和 `release.zip`。发布脚本会检查证书团队、时间戳、Hardened Runtime、权限、嵌入的公证票据和 Gatekeeper。上传或导出失败时检查 Xcode Organizer 里的原归档，避免重复提交。安装前还应在目标机复核摘要、签名和公证，再按下文的正常退出、替换、启动和验收流程切换应用。

### 固定本机签名身份

本机安装使用下列固定身份，后续更新直接沿用，不重新生成或替换证书。用户已授权以此身份更新本机 aicat，无需每次重新确认签名身份；macOS 钥匙串要求的密码或授权仍由用户在系统弹窗中完成。

| 项目 | 固定值 |
| --- | --- |
| 证书名称 | `aicat Local Code Signing` |
| 证书 SHA-1 / codesign identity | `57BF8FA4BB71891C5F9E5655112190280F97E8B7` |
| 私钥与证书所在钥匙串 | `~/Library/Keychains/login.keychain-db` |
| 公开证书副本 | `~/Library/Application Support/aicat/CodeSigning/aicat-local-codesign.pem` |
| Bundle identifier | `ai.netcat.aicat` |
| 安装位置 | `~/Applications/aicat.app` |

签名身份按节点固定，不把开发机证书替换到其他节点。`mini` 的现有安装位于 `/Applications/aicat.app`，沿用它原有的同名证书，SHA-1 为 `4AD9591BF05FD28CABB7887EC5E7981DFF6E366C`；其 requirement 的 leaf 指纹必须保持 `4ad9591bf05fd28cabb7887ec5e7981dff6e366c`。该节点的证书与私钥在用户 `fish` 的 login 钥匙串中。通过 root SSH 检查或签名时，用 `launchctl asuser 501 sudo -H -u fish` 在该用户的 GUI 会话中执行 `security` 和 `codesign`，并显式指定 `/Users/fish/Library/Keychains/login.keychain-db`；root SSH 域中的“无有效身份”不能作为证书缺失的结论。

固定的 designated requirement 为：

```text
designated => identifier "ai.netcat.aicat" and certificate leaf = H"57bf8fa4bb71891c5f9e5655112190280f97e8b7"
```

证书仅在当前用户域按 `codeSign` 策略信任，用于本机自签名，不是 Apple Developer ID，也没有公证。公开 PEM 文件不含私钥，单独保留它不能恢复签名能力。不要把私钥或钥匙串凭据写入仓库、日志或验收工件。缺少此证书或私钥、证书失效、已安装应用的身份不匹配时，停止覆盖并说明阻塞，不自动创建新身份，不改用 ad-hoc 签名。

### 签名与替换安装

1. 完成本轮构建和验收，将 `build/desktop/aicat.app` 复制到本次独立的 `build/install-<run>/aicat.app`。保留待签名原产物和旧应用备份，不重新运行整套 E2E 来代替安装校验。
2. 使用 `security find-identity -v -p codesigning` 确认固定 SHA-1 的身份可用。对已安装应用执行 `codesign --verify --deep --strict` 和 `codesign -d -r-`，核对其完整性和固定 requirement；校验失败则停止覆盖。
3. 从内到外签名 Bun 和整个应用。以下命令中的 `signing_app` 必须指向本次待安装副本：

```sh
signing_app="$PWD/build/install-<run>/aicat.app"
signing_identity=57BF8FA4BB71891C5F9E5655112190280F97E8B7
codesign --force --sign "$signing_identity" --timestamp=none "$signing_app/Contents/Resources/channel-host/bun"
codesign --force --sign "$signing_identity" --timestamp=none --identifier ai.netcat.aicat "$signing_app"
codesign --verify --deep --strict --verbose=2 "$signing_app"
codesign -d -r- "$signing_app"
```

4. 必须与已安装应用逐字比较 designated requirement，不能只比较证书名称。使用 `codesign -d -r-` 输出 requirement。钥匙串弹窗由用户授权 codesign 使用固定私钥，可选择“始终允许”；不索要聊天中的密码，也不放宽其他应用对私钥的访问。
5. 从应用菜单正常退出当前实例，确认进程已结束，让退出流程恢复系统代理并关闭业务服务。桌面入口不使用 `kill -TERM` 代替正常退出。备份 `~/Applications/aicat.app`，用 `ditto` 将签名副本复制到同级临时路径，验证签名和 requirement 后再通过重命名替换；切换失败恢复旧应用。不删除或覆盖 `~/.aicat/` 中的配置、凭据和业务数据。
6. 对最终安装路径再次执行完整签名验证并比较 requirement，然后启动 `~/Applications/aicat.app`。核对实际进程路径、网关监听、原生主页就绪和原有配置可见，不主动发送消息或触发系统授权验收。异常时保留日志和备份，正常退出失败实例后回退旧包。
7. 在本次 `build/install-<run>/` 保存安装报告、提交 SHA、证书 SHA-1、requirement、签名前后与最终安装校验、运行路径和监听结果。安装备份和验收工件不入库。

## 渠道账号身份资料

私聊 MCP 的 `X-Aicat-Peer` 只取非本人入站消息的 `from`，不从 Room ID 反推。
扩展可在 `updateRoom` 的 `members` 中按原生账号 ID 提供 `{name,username,avatar}`。
宿主仅将 `members[from]` 编码为 UTF-8 JSON 的无填充 base64url，置于 `X-Aicat-Peer-Profile`；
资料用于账户展示，不参与授权。会话资料和头像不能用来推断账号。
同一私聊身份的资料变化会让 Codex 卸载并恢复原线程以应用最新头。私聊发送者或其渠道身份变化时，消息分批处理，不追加到旧回合，也不沿用旧身份的模型线程。群聊没有个人权限，多人仍可在同一个 Room 中连续对话。ACP 在打开会话时传入当前头。

跨仓库入口为 X 扩展 E2E 产出的 `identity-headers.json`，接续 netcat Web 的账户绑定 E2E，详见其 e2e/README.md。

## 通过私云 MCP 处理 GitHub 工作

在共享助手的 `aicat.yaml` 中沿用私云助手入口。已经配置的服务只需确认启用了 `roomHeaders`。

```yaml
messageExecution:
  mcpServers:
    netcat:
      url: https://ai.tiny.yun/mcp/assistant
      tokenEnv: NETCAT_ASSISTANT_TOKEN
      roomHeaders: true
```

`NETCAT_ASSISTANT_TOKEN` 是助手服务凭证。GitHub App 的用户授权由会员在私云「账户设置」完成，宿主机无需登录 GitHub。共享服务应使用独立系统账号和独立 Codex 配置，避免复用个人凭据。Codex 的 Room 命令环境排除配置的 MCP 凭据变量，文件权限禁止读取对应票据文件。其他 ACP 客户端需自行提供命令隔离。仅接入可信渠道和运行时。

Room 负责对话和回传，持续委托遵循私云发布的 `skill://netcat/references/github.md`。例如“给 alice/aicat 增加导出入口”会定位仓库和 Issue，后台带着原链接和验收条件处理，仍可在原会话问进度。重启后发送“继续刚才那件事”或指定 Issue 链接。由私云按当前私聊身份重新授权。AICat 不维护项目表或 Issue 状态副本。

跨仓验证由 netcat 的 `web/e2e/github.mjs` 启动，指定本仓库的 `AICAT_REPO` 和 `AICAT_E2E_BINARY`。它调用 `e2e/room-attachments.cjs` 的 `github` 模式，只接受本机回环的测试端点，不向真实渠道发送消息。
