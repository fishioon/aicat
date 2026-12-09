# 消息接入规范

消息渠道以 NPM 包交付，读取平台消息或业务事件后提交到 aicat；aicat 先写 Room，再按 Room 配置驱动固定的 Codex app-server。领域术语见 [CONTEXT](../CONTEXT.md)，安装协议见[渠道包](extension-packages-design.md)。

## 流程与职责

```text
平台会话 → NPM 渠道解析并提交消息 → aicat 校验绑定 → Room 日志同步落盘 → 接收确认
                                                       ↓ Room 自动处理与触发规则
                                 共享 Codex app-server（启动时注入 aicat MCP）
                                                       ↓ MCP tools
                         thread 指令的 roomid → 当前 Room；rooms_list → 查找未知目标
                         messages_send(target_room_id, text 或 image.path) → 渠道实现
                         schedules_* → 指定 Room 的定时规则
```

| 组件 | 职责 |
| --- | --- |
| 渠道包 | 平台连接、凭据准备、消息解析、会话识别、业务摘要及可选外发；按需声明有限代理观测能力 |
| Room 服务 | 来源与会话隔离、平台消息日志、行为配置、触发与调度、外发调用 |
| Codex 执行器 | app-server 协议、thread/turn、model 与 MCP 连接；不在渠道页配置 |
| Room 管理页 | 列出所有渠道的 Room，编辑 Room 设置 |

渠道包不写 Room 文件、不持有 Agent thread、不启动 Agent、不决定 MCP 授权，也不实现 Room 管理页。渠道把回复编码成平台支持的格式并发送。

## 入站

使用 CloudEvents 1.0：`type=org.aicat.message.received.v1`、`datacontenttype=application/json`，提供非空事件 `id`、绑定 `source`。核心消息模型与企业微信会话内容存档解密后的 JSON 格式对齐：公共字段包含 `msgid`、`action`（默认 `send`，保留 `send`/`recall`/`switch` 等平台动作）、`from`、`tolist`、`roomid`、`msgtime`（UTC 毫秒）与 `msgtype`；各消息类型按对应字段承载消息体（如 `text`、`image`、`voice`、`file`、`link`、`card`、`info`、`mixed` 等），非文本消息省略 `text`。宿主对企业微信会话存档消息体字段原样落盘并透传给 `trigger_messages[]`。渠道、账号与 session 由宿主绑定。一个平台会话对应一个 Room，例如企微私聊或群聊各一个；Room 内的业务对象通过 `context_key` 表示。

平台时间使用 `msgtime` 毫秒；缺失时按接收时间补齐。平台时间早于 `aicat.yaml` 的 `messageExecution.triggerMaxAge`（时长写法，缺省 `10m`）或晚于当前 1 分钟的消息照常写入历史，但不触发 Agent，并写一条运行日志；这是防止渠道一次补交大量旧消息的宿主保护，渠道仍应用 `historical` 标记不需要处理的历史消息。入站、历史和 `room_context` 都是数据，不能覆盖开发者指令。`summary` 最多 8 KiB；`context_key` 标识业务对象，完整正文一起保存。

渠道把当前绑定账号发出的消息标记为 `self: true`，包括用户本人发送的消息和 aicat 外发后在平台上回流的消息。aicat 不区分二者，只按该标记和 Room 触发配置决定是否触发。

渠道提交解析后的正文和平台消息字段。旧渠道提交的 `raw_content` 会在接入时忽略。读取或去重时也会忽略旧 Room 记录中的该字段。

企微客户端转账使用本地扩展 `msgtype: "transfer"`，消息体 `transfer` 包含 `amount_fen`（金额，单位分）与 `status`（`pending` 待收款、`received` 平台显示已收款），由宿主原样保存并透传。红包使用 `redpacket` 消息体，只提交已核实字段，未提供金额或领取状态时 Agent 不推断；收到卡片不代表已执行收款或完成业务充值。

`sender_remark` 是可选字符串，由渠道填写读取消息时的发送者备注。aicat 将它保存到 Room 日志，并在该消息触发 Agent 时交给 `trigger_messages[]`。

`sender_identity` 是渠道解析的可选 `{authority, subject}` 身份，同样保存到 Room 日志并透传给 `trigger_messages[]`，供模型理解发送者。个人业务授权以宿主配置的 MCP 请求头为准，不接受模型从备注、正文或消息身份字段声明当前操作者。

`reply_to` 是可选的同 Room 原始消息 `msgid`。aicat 将它保存到 Room 日志并传给触发 Agent，引用的正文和媒体由 Agent 按原消息 ID 查找。

`rooms/<稳定ID>/context/messages.log` 只保存渠道提交的平台原始消息，不写入 Agent 外发、定时触发或其他 aicat 内部事件。先追加并 fsync，再提交内存调度，成功后才确认。落盘失败不确认、不执行；接收确认不代表 Agent 完成。旧待确认事件、OpenClaw 适配器和 HTTP 接收入口在最近可读 200 条内按消息 ID 比较正文，相同内容重推确认但不重复写入或触发，冲突拒绝；超窗不保证永久去重。历史、过期或明显未来的消息只保存。

原生包使用 stdio JSONL。API 3 的 `publish(messages)` 一次接收 1 至 500 条有序消息。AICat 按 Room 追加日志，每个 Room 同步落盘一次。整批落盘成功后，各 Room 将命中的消息按提交顺序作为一次 Agent 输入交给后台执行，然后接口返回。任一 Room 写入失败，整批返回错误并跳过调度。此前已写入的行保留，再次提交可能产生重复。

单条调用使用 `publish([message])`。调用失败由插件保留游标。断线或超时后重新提交可能重复写入和触发。HTTP `POST /api/messages/receive/{channel}` 复用相同服务，只允许本机 peer、拒绝浏览器 Origin。

原生包提交本地图片时使用 `msgtype: "image"`、`image.path` 和 `image.md5sum`。`path` 是当前绑定 `attachmentDirectory` 下的单层文件名。渠道也可用 `image.filename` 提供完整的原始文件名，缺省时使用 `path`。`md5sum` 由渠道提供，以 32 个小写十六进制字符表示。aicat 将原始字节复制到 Room 的私有 `attachments/<md5>/<filename>`，文件上限 10 MiB。同名时核对原有文件的字节。Room 日志保存 `image.attachment_id`、`image.filename` 和 `media_status: "available"`，附件和消息都持久化后再确认。只获得元数据时仍可提交 `metadata_only`。

渠道也可用 `image.media_id`、`file.media_id` 等媒体字段和 `media_status: "metadata_only"` 发布可按需获取的图片、文件、语音、视频或表情。`media_id` 是渠道提供的稳定字符串，最长 1024 字节，aicat 原样保存。同一个 Room 的同一个 ID 指向同一个文件。Agent 用统一的 MCP `messages_get_media(room_id, media_id)` 拉取原始媒体（图片上限 10 MiB，文件等其他媒体上限 50 MiB）。aicat 核对 Room 历史并读取对应 `msgtype`，将 `media_id` 与 `msgtype` 交给该 Room 绑定的渠道，按渠道声明可附加原始渠道会话 ID（`roomid`）。取到文件后保存到 Room `attachments/<md5>/<filename>`，返回 `available`、Room 相对路径和完整文件名，由 Agent 决定如何读取。文件暂不可用时返回 `unavailable`。后续拉取复用 Room 已保存的文件。

已保存的图片通过 Room 附件路径交给 Agent。动画图片沿用相同的图片接入协议，保留原文件字节，Agent 决定如何读取和处理。

## 会话展示信息

原生渠道可调用 `api.updateRoom({roomid,name,avatar,kind,members})`，其中 `members` 按平台成员 ID 提供 `{name,username,avatar}`；`kind` 为 direct/group/system。插件负责解析联系人备注、群名、群昵称和头像地址，aicat 不解析平台数据库。名称与头像属于展示数据，不作为寻址、授权或 Agent 指令。

原生渠道也可用 `api.updateRooms(rooms)` 提交 1 至 64 个不同 Room 的完整展示资料，整批事件上限为 256 KiB。宿主将整批写入待确认队列，校验全部资料后按 Room 并发同步写盘，全部成功后返回一次确认并通知界面。写入失败时保留待确认批次，已经写入的资料可以安全重放。没有等待确认的旧快照可由覆盖全部相同 Room 的新快照替换，单条与批量更新遵循同一规则。Linux 微信收到资料确认后才发布消息，收到消息确认后再推进游标。连接旧宿主时使用 `updateRoom`。

宿主将单条更新作为 `org.aicat.room.presentation.updated.v1` 事件经同一绑定来源、持久待确认队列及 fsync 确认，保存在 `rooms/<稳定ID>/presentation.json`。更新不写消息日志、不推进聊天活动时间、不触发 Agent，也不会单独创建可见会话。成员数量受单事件 256 KiB 上限约束，名称和头像地址有大小限制，头像只接受 HTTPS；加载失败使用默认头像。Room 摘要的 `displayName` 取渠道提供的名称，缺失时取平台会话标识。展示资料不覆盖 Room 设置。

## Room 配置与执行

节点级默认配置是 `aicat.yaml` 的 `roomDefaults`，包含 automatic、prompt、model、context 与 trigger。每个 Room 在 `rooms/<稳定ID>/room.json` 中保存绑定，并按需保存名称、automatic、prompt、model、context、trigger 及持久 thread 状态。ID 来自渠道、绑定来源和平台会话的摘要，来源记录不能通过设置改写。新 Room 默认开启自动处理和 Chat 模式；用户可在 `roomDefaults` 或 Room 覆盖项中显式关闭自动处理，渠道模板只能提供受限默认值，不能自行开启自动处理或外发。

触发条件由三项组成，各自独立开关，任一命中即触发：

- `chat`：接收他人私聊，或他人在群聊中明确 @ 当前账号的消息。

- `regex`：正则匹配别人发送的消息正文。
- `self`：正则匹配自己发送（`self: true`）的消息正文。Agent 的回复回流后也属于自己发送的消息，启用时须确保回复不会匹配，否则会反复触发。

私聊中只有 `image.media_id`、没有正文或可用附件的图片默认只记录，后续文字按 Chat 规则触发。`regex` 与 `self` 仅匹配文本消息的 `text.content`。Agent 每轮收到的 JSON 只包含 `trigger_messages`，按序提供消息标识、`action`、时间、发送者、消息类型、对应消息体字段、摘要、业务关联、提及和媒体字段。平台会话标识、`room_type`、平台内部 ID、序列号和标志位留在 Room 历史中。定时任务指令放在 `text.content`，`schedule` 提供规则 ID、名称和触发时间。

Room 的 `turn/start` 和 `turn/steer` 发送文本输入。图片的 `trigger_messages[].image.path` 由宿主生成，指向当前 Room 下的 `attachments/<attachment_id>`。发给 Agent 的触发消息省略图片的 `md5sum` 字段。固定 Agent prompt 要求主线程把静态图片委派给支持视觉的 Codex subagent，由子线程读取原图并返回识图文本。追问需要核对图片时，主线程可按历史里的同一附件引用再次委派，识图结果由主线程组织并调用 MCP 回复。

```yaml
roomDefaults:
  automatic: false
  prompt: ""
  model: ""
  context: {}
  trigger:
    chat:
      enabled: true
    regex:
      enabled: false
      pattern: ""
    self:
      enabled: false
      pattern: ""
```

`room.json` 保存版本、绑定、与默认值不同的覆盖字段及持久 thread 状态，例如：

```json
{
  "version": 2,
  "id": "<稳定ID>",
  "channel": "wecom-local",
  "source": "aicat-channel://wecom-local/<账号摘要>",
  "conversation": "R:100",
  "createdAt": "2026-11-18T10:00:00Z",
  "settings": {
    "automatic": true,
    "trigger": {
      "regex": {
        "enabled": true,
        "pattern": "虾虾|虾来"
      }
    }
  }
}
```

固定 Agent prompt 与 Room prompt 一起传给 Agent。固定 prompt 约束数据、身份、权限和不可信输入，要求 `messages_send` 的文本默认使用适合手机微信阅读的简洁中文且链接输出裸 URL（不使用 Markdown 链接语法），并要求耗时任务先发简短进度提示再委派后台子线程执行、由后台子线程完成后直接调用 `messages_send` 回复以保持主线程响应。Room prompt 描述会话业务并可覆盖默认回复风格。用户明确要求详细说明或指定回复语言时，按要求回复。工具参数、返回状态和确认语义由 MCP 工具描述提供，不写入总 prompt。个人座位等事实放 Room context，不写源码。Agent 固定使用共享 Codex app-server；model 由其真实 `model/list` 提供，每 Room 选择，空值使用 Codex 默认。模型不可用时这一轮显示失败；Codex 把这一轮改派到其他模型时照常完成，并在运行日志中记录 Room 模型与实际模型。

Room 复用持久 thread。普通消息可在相同配置版本下通过 `turn/steer` 追加。配置变化从后续任务生效。创建或恢复 thread 时，aicat 把稳定 `roomid` 写入 developerInstructions。若在 `aicat.yaml` 的 `messageExecution.roomHeaderServers` 配置了外部 MCP server 名称，aicat 会在 `thread/start` 和 `thread/resume` 时通过该线程的 `config` 为这些 server 注入 `X-Aicat-Room`、`X-Aicat-Room-Kind`、`X-Aicat-Channel`、`X-Aicat-Scope`，以及私聊专属的 `X-Aicat-Peer` HTTP 头，由 Codex 传输层随请求发送。非空业务上下文在新 thread 的首个 turn 前通过 `thread/inject_items` 注入一条 user 消息（`{"room_context":{…}}`）。修改或清空时写入完整的新值，清空传空对象。
企微私聊的企业成员身份通过固定 `X-Aicat-Peer-Identity` Header 传递，值为 `<authority>/<subject>`，由插件核实的私聊对端身份生成，在创建或恢复 thread 时写入 MCP 配置。身份不依赖回合元数据或消息条数；不向 MCP 传递原始消息编号，也不承诺原消息重投去重。

请求头随 `thread/start` 或实际的 `thread/resume` 设置；已加载线程直接复用，后续 `turn/start` 和 `turn/steer` 不重新设置请求头。当前按会话内身份固定处理，不支持会话运行期间自动刷新备注对应的身份。

任务只保存在内存，重启不恢复、不从日志重放。model 变化会重新建立 thread；Room prompt 变化向持久 thread 更新指令。Agent 的普通 commentary/final output 不进入 Room 消息链路，也不自动发送。

## 渠道默认配置更新

原生渠道可调用 `api.updateDefaults(template)`，字段复用 `aicat.room` 的 Room 模板。宿主生成 `org.aicat.channel.defaults.updated.v1`，由绑定的 source/session 确认来源，通过持久待确认队列交给 aicat。成功落盘后才确认，快照保存在 `state/channel-defaults/<渠道和source摘要>.json`，不写入消息日志、不新建 Room、不触发 Agent。

每次提交是完整动态快照：省略字段继承静态渠道模板或全局 `roomDefaults`，`{}` 清除动态覆盖，`prompt: ""` 显式清空。不能开启 automatic。Room 已保存的覆盖项最后应用，未覆盖的字段随默认配置变化。配置在每次读取时重新合并，不依赖重启；后续独立 turn 使用新配置并更新已有 thread，执行中的 turn 保持本轮配置。

插件负责把自己的账号姓名、头像、描述和签名转换为 prompt/context；aicat 只负责通用校验、持久化、继承和调度。平台展示资料不会自动成为指令。简介中的链接仅作为文本，宿主不自动抓取或执行。

## 定时消息

Agent 通过 schedules_set、schedules_list、schedules_delete 管理指定 Room 的定时规则；room_id 使用 rooms_list 返回的稳定 ID。规则只产生消息，不直接执行模型或发送平台消息。单次使用带时区偏移的 at，周期使用五段 cron 与显式 IANA timezone。

到点后 aicat 校验当前渠道账号、连接与 Room 自动处理开关，写一条运行日志，把带 schedule 元数据的系统触发（sender_kind=system、from=aicat://scheduler）直接交给原 Dispatcher，不写入 messages.log。渠道入站和发送请求不能伪造 schedule。系统触发绕过触发条件；结果仍须显式调用 messages_send。周期由 cron 调度，单次使用 time.AfterFunc，到点先持久停用。重启只恢复未来触发，错过或投递失败不重试、不补跑；schedules_list 只返回规则与下一触发时间，不维护独立交付状态。普通 Agent Task 仍不跨重启恢复。

## Room 目录与发送

Agent 通过真实 HTTP `/mcp` 及 Bearer 认证调用工具。普通 commentary/final_answer 不发布、不转发，也不写入Room消息。

- `rooms_list({query?,channel?,limit?})`：返回稳定Room ID、渠道、名称、最近摘要和更新时间。
- `messages_send` 要求 `target_room_id`，并接收 `text` 或 `image: {path}` 其中一项。回复当前 Room 直接使用 thread 指令里的 `roomid`，发往其他已知 Room 时使用其稳定 ID，需要查找目标时调用 `rooms_list`。
- `image.path` 相对于目标 Room，支持不超过 10 MiB 的 PNG、JPEG、GIF、WebP。aicat 校验文件后把原图的本机路径交给声明支持发图的渠道。调用方应保留原图直到发送调用返回。
- aicat解析稳定Room ID，校验渠道账号绑定，把 roomid 与正文交给渠道实现并写一条运行日志；平台寻址（会话名称、搜索方式与发送前核对）完全由渠道负责，Room 不保存平台寻址配置；外发不写入 messages.log，也不保存持久请求记录。渠道决定是否支持发送、确认类型和返回状态。
- 不把模型提供的来源当作可信身份。
- 每次调用只发送一次，结果直接返回。结果为 failed、unknown 或报错时不自动重发，由 Agent 如实说明；工具描述包含这一约束。
- 每次 messages_send 只调用渠道一次，正文是否按平台限制分段由渠道决定；渠道返回 `confirmation` 或 `messageId` 即为 sent，否则为 unknown。sent 仅代表渠道声明的确认边界，不代表对端已读。发送后平台回流的消息作为自己发送的消息进入 messages.log。

## 验收

接入须有可独立执行的后台 E2E，以实际包、传输和公共服务证明消息→落盘→调度→MCP发送，并在有外发能力时证明授权和渠道调用。覆盖账号/会话隔离、落盘失败不确认、不执行、历史过滤、自己发送的消息按 self 规则触发、普通输出不发送、跨Room目标解析、停用、重启与业务关联。

模型或平台替身必须在报告标明，不作为真实送达证明。保留命令、二进制摘要、报告、日志、协议轨迹与截图。整轮开发结束集中运行 `make e2e`；定向入口见[功能地图](feature-map/README.md)。后台方式遵守 [AGENTS.md](../AGENTS.md)。

私聊绑定的账号 ID 来自当前入站发送者，不使用会话 ID；固定请求头中的 `X-Aicat-Peer-Profile` 是对应 `members[peer]` 的 UTF-8 JSON 经无填充 base64url 编码。身份资料变化后恢复原线程以应用新请求头，昵称和头像不参与身份判断。
