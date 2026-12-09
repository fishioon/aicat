# 开发说明

Go、Node、Bun 和 UI 依赖版本分别以 `go.mod`、`ui/package.json`、`runtime/channel-host/prepare.mjs` 和 lockfile 为准；当前需要 Go 1.27.4+、Node 22.12+、Bun 1.4.5。应用打包另需带 `actool` 的 Xcode 26+。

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

按改动选择检查，不重复运行已经通过且未受后续改动影响的项目。不在只读检查中运行 `format` 改写文件。

后台验收的统一入口会管理隔离环境和证据。首次准备依赖执行 `npm --prefix e2e ci`，构建后可指定场景：

```sh
python3 e2e/prototype.py --background --scenarios rooms messages --output build/check-<run>
```

常用场景名：`provider`、`codex`、`mcp-aggregate`、`extension-lifecycle`、`extension-source`、`rooms`、`messages`、`schedules`、`traffic-browse`、`traffic-content`、`certificate`、`system-proxy`、`sidebar-resize`。完整列表和命令映射在 `e2e/prototype.py`，单场景也可直接运行对应脚本并指定全新输出目录。

ACP 的定向入口为 `node e2e/rooms.cjs bin/aicat-e2e build/agents-<run> agents`；`agents-cli` 使用已安装的真实 CLI、隔离认证配置和本地模型夹具。附件入口为 `node e2e/room-attachments.cjs bin/aicat-e2e build/attachments-<run>`，验证真实 Codex app-server 和本地模型夹具的图片读取与显式回复；其中无历史子线程是测试场景指定的读取方式，不是产品强制策略。

默认浏览器 headless，应用设置 `AICAT_E2E_BACKGROUND=1`。测试使用隔离 `--home`、本地平台和模型夹具，OS 授权使用适配器，不修改真实账号、钥匙串或系统代理。浏览器默认使用已安装 Chrome，可由 `AICAT_CHROMIUM` 指定路径。

`e2e/desktop.cjs` 与 `prototype.py --only desktop` 会操作真实窗口，须先取得同意；`prototype.py` 无参数同样会操作桌面。真实模型、平台发送和系统授权单独明确范围。后台通过不代表这些入口通过。

从正常用户入口走通受影响场景，并核对落盘文件或实际调用结果。报告标明夹具和未覆盖部分，保存命令、二进制摘要、日志与必要截图；不把凭据写入可分享的证据。

统一入口将证据保存到本轮 `evidence/`，成功后回收工作环境，保留最近三轮失败环境，普通证据保留 14 天；`--archive` 永久保留证据。`make e2e-clean` 只回收登记过的工件。直接运行脚本不自动管理产物，可用 `python3 e2e/artifacts.py run -- <命令> '{work}'` 包装。外部扩展的专属验收在各自仓库运行 `npm run e2e -- --aicat ../aicat`。

## 重启运行中的应用

aicat 可能承载当前聊天的网络。先准备构建产物、启动和检查命令，再用一个本地脚本连续完成正常退出、启动与就绪检查，避免依赖退出后的网络。失败立即回退可用版本，保留日志；不在停机后才构建或排查。

## 本地构建与已安装应用

`make app` 生成待签名应用，`make verify` 不包含证书签名或安装，不覆盖已安装应用。Go 的 macOS arm64 可执行文件可能带有编译器生成的 ad-hoc 临时签名；这种本机构建可以启动，但不代表整个 `.app` 的资源签名完整，也不提供跨版本固定的证书身份。不得将待签名产物直接覆盖安装。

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
固定请求头变化后 Codex 卸载并恢复原线程，以应用最新头；ACP 在恢复时传入当前头。
跨仓库入口为 X 扩展 E2E 产出的 `identity-headers.json`，接续 netcat Web 的账户绑定 E2E，详见其 e2e/README.md。
