# NPM 消息渠道包

流量与 Codex 模型路由是内置扩展；消息渠道以 NPM 包声明交付，可从 registry、公开 GitHub 仓库或安装包地址安装。推荐目录包括企业微信官方 OpenClaw BOT、`@aicat/wecom-local` 与 `@aicat/wechat-linux`。后两者分别在独立的 [aicat-wecom-local](https://github.com/fishioon/aicat-wecom-local) 与 [aicat-wechat-linux](https://github.com/fishioon/aicat-wechat-linux) 仓库维护，尚未发布到公网 registry；目录元数据不代表包已可下载。主仓库及应用资源只提供通用宿主，不包含 NPM 扩展源码或归档。企业微信官方包走专用 OpenClaw 兼容适配，平台 SDK 不作为通用原生宿主的顶层依赖。

## 安装与生命周期

`internal/channelplugin` 使用应用内置 Bun 安装固定版本，禁用生命周期脚本，校验包身份、入口、API 与锁文件摘要，在暂存目录完成后原子切换 current.json。失败或取消保留原版本；停用后可更新、卸载，卸载保留配置、凭据、Room 和包业务数据。安装进度与取消复用扩展宿主服务。

扩展侧边栏底部的整行「自定义安装」进入统一来源表单。一个输入框自动识别 NPM 包名、公开 GitHub 仓库和安装包 URL，「更多选项」仅提供版本。安装使用包内 `aicat.id`，不从包名猜测 ID；完整校验后登记到权限为 0600 的 channel-catalog.json。安装完成后保持停用，用户配置并验证后另行启用。不能覆盖内置扩展或改变已有渠道的包名、格式；为推荐的 aicat 渠道指定来源时必须保持同一包身份，不生成重复条目。

| 来源 | 示例 | 版本选择 |
| --- | --- | --- |
| NPM | `@publisher/channel`、`@publisher/channel@1.0.0` | 固定版本或 dist-tag，留空解析 `latest`，按 registry 提供的摘要校验安装包 |
| GitHub | `github:owner/repo`、`https://github.com/owner/repo.git#v1.0.0` | 分支、标签或 commit，留空使用默认分支；公开 API 解析 commit 后下载归档 |
| 安装包 | `https://example.com/extension.tgz` | 使用 URL 对应版本，包内读取版本，不接受独立版本参数，也不要求 URL 有文件后缀 |

自定义来源仅接受声明 aicat API 的渠道包。GitHub 仓库根目录须包含 package.json、渠道声明和可直接加载的入口，不执行 prepare、build 或其他生命周期脚本。安装包地址支持 HTTP/HTTPS；内网地址与临时授权下载链接按相同规则处理，不带 Authorization、Cookie，也不读取本机 npm/Git 登录凭据。401/403 明确提示暂不支持安装凭据，不提供账号、Token、登录或会员入口。URL 查询参数仅保存在私有目录记录中，扩展详情只显示去除查询参数的来源。

归档为单一根目录的 gzip tar，压缩体积最多 64 MiB、文件总大小最多 256 MiB、最多 10,000 个条目；拒绝越界路径、符号链接及特殊文件。所有源码、入口和 manifest 校验完成后才切换当前版本。自定义来源的安装记录保存归档 SHA-256、GitHub commit（适用时）和独立版本目录，支持包版本号相同但内容不同的手动更新。更新从原来源重新解析，失败保留旧安装。旧的 registry 固定版本记录继续可读。

安装与下载不发生在应用构建时。旧配置和 Room 保留在用户 Home，安装相同渠道包后由通用兼容迁移接续；启动不自动下载、更新或补装已卸载的扩展。

## 原生声明

```json
{
  "name":"@example/chat",
  "version":"1.0.0",
  "type":"module",
  "aicat":{
    "api":3,"id":"example.chat","entry":"index.mjs",
    "identityFields":["account"],
    "fields":[{"key":"account","type":"string","label":"账号","required":true}],
    "capabilities":{"send":true},
    "room":{"trigger":{"chat":{"enabled":true}}}
  }
}
```

入口必须是包内常规文件，解析符号链接后不能越界。fields 支持 string/directory/boolean/secret；公开字段存 extensions.<id>.settings，secret 保存在私有 credentials.<values>，空值保留现有凭据。声明 `prepared: true` 的字段可以在保存设置时留空。插件在 `open()` 成功时以 `{values: {...}}` 返回这些字段，宿主合并已保存配置并执行完整校验。身份字段只能引用必填公开文本字段。

Room 默认模板可以描述业务 prompt、上下文及 Chat、规则匹配与自己发送三项触发的默认值，但不能自行开启自动处理或外发。模板只在读取 Room 有效配置时叠加到 `roomDefaults`，不写入 `aicat.yaml`，也不覆盖 Room 已保存的覆盖项。

## 宿主协议

每渠道独立 Bun 进程和 state/<channel>，通过 stdio JSONL 的 channel_open/close/send/observe、channel_status、message_push 与 message_publish 交接；凭据通过 stdin，session 与 source 由 Go 绑定。createChannel(api) 返回 open、close 与可选 send/observe。api 包含 configuration、stateDirectory、signal、status、publish、updateRoom、updateDefaults 及 native 环境路径（userHome）。

原生渠道统一声明 `aicat.api: 3`，调用 `publish(messages)` 提交 1 至 500 条有序消息。单条消息使用 `publish([message])`。每条事件上限 256 KiB，同一批可包含多个 Room。各 Room 写入成功后独立调度，日志写入失败时宿主记录错误并跳过该 Room 的调度。插件收到成功回执后保存本批游标，读取进度由插件维护。

`updateRoom` 通过持久待确认队列提交会话名称、头像、类型和成员展示信息，独立于 `publish` 的聊天消息；不触发 Agent，不覆盖用户设置。数据字段与持久化语义见[消息接入规范](message-ingress-standard.md)。

`updateDefaults(template)` 通过同一持久确认链路提交当前绑定来源的完整默认配置快照，字段复用 Room 模板；不能开启 automatic。保存成功才确认，不追加聊天记录或触发 Agent。省略字段继承静态模板/全局默认，空对象清除动态覆盖，显式空 prompt 清空该字段。快照按 source 隔离并在重启后保留；新快照替代同来源待确认的旧快照。修改影响后续任务，已有 Room 的显式覆盖优先。

原生渠道宿主提供 `attachmentDirectory`，按渠道和绑定来源隔离。渠道先在该目录写临时文件并原子改名，再通过 `publish` 提交相对文件名 `image.path` 和文件内容的 MD5 `image.md5sum`。文件在确认前应保留，确认后可清理。

提供 `media_id` 的原生包可实现 `getMedia({ media_id, msgtype, directory })`。宿主通过 `channel_get_media` 发起一次按需媒体拉取，默认调用超时为 5 秒。`capabilities.getMedia.roomContext: true` 可附加 Room 绑定的原始渠道会话 ID `roomid`。`capabilities.getMedia.timeoutMs` 可声明 1 至 30000 毫秒的超时，省略或设为 0 时使用默认值。

`directory` 是绑定附件目录下本次调用专用的暂存目录。插件按原文件名复制文件并返回 `{ path, md5sum }`，其中 `path` 为完整的单层文件名。文件暂不可用时返回 `null`。宿主负责暂存清理和 Room 附件持久化。

声明 `capabilities.sendImage: true` 的原生包须同时声明 `send: true`。`send(event)` 收到图片外发时，`event.data.msgtype` 为 `image`，`event.data.image.path` 是宿主校验过的 Room 原图本机绝对路径。插件应按只读方式使用这个文件，按平台要求发送并返回确认。

## 能力

- Send 为可选平台外发，仍需 Room 允许且渠道启用。
- Hosts/Intercepts 精确声明代理观测与解密域名，Page 声明页面请求与响应观测，Routes 声明位于 /.aicat/<id>/ 的采集入口，两者相互独立；WebSocket 声明帧观测。统一 gateway addon 转交包入口，按大小/时间/队列上限交接；停用或无效采集路径本地拒绝，不转发给平台。
- 生命周期只有 `open()` 和 `close()`。用户首次启用时等待打开成功才保存启用状态。恢复和重连使用同一个 open，沿用已保存的账号。`api.userInitiated` 仅在用户手动启用的首次打开时为 true，需要用户参与的授权操作由插件在这次打开中处理。自动发现账号的插件在 open 内完成验证并返回 values，可以启动后台轮询；宿主确认绑定后才放行该会话的数据。不要在返回动态字段前等待发布回执。没有动态字段的插件继续使用当前来源，可以在 open 中等待发布。停用或正常退出时 close 停止轮询并释放资源。
- 宿主向原生渠道提供真实用户目录（`userHome`）；目标客户端、目录或数据库是否可用由插件自行检查并报错。平台原生库、Profile、查询、数据库解析和发送脚本均随 NPM 包维护；宿主仅提供运行环境与进程生命周期。

`statusMessages` 可按界面语言声明状态码提示，例如 `{"zh-Hans":{"READ_FAILED":"读取失败，请检查来源。"},"en":{"READ_FAILED":"Cannot read the source."}}`。文案随扩展包维护；宿主只校验声明并按当前界面语言显示，缺少翻译时保留原始状态码。最多 8 种语言、每种 128 条提示，单条文本最多 1024 字节。

NPM 扩展是受信任的本机可执行代码，并非沙箱。能力声明用于接缝和资源边界，不宣称隔离包自身的本机权限。

Room 管理页读取 Room 服务；扩展页只负责安装、连接、平台字段与诊断。完整数据和工具契约见[消息接入规范](message-ingress-standard.md)。

## 仓库与验收边界

aicat 的 `make verify` 和 `make e2e` 不依赖扩展源码仓库，使用合成渠道夹具验证 NPM 安装与公共消息链路。扩展仓库独立运行 `npm run check`、`npm pack --ignore-scripts` 与 `npm run e2e -- --aicat ../aicat`；后台 E2E 将本仓库的实际包交给本机 registry，通过 aicat 公共服务验证完整接入链路，工件保存在各自 `build/`。扩展专属测试不复制回主仓库。
