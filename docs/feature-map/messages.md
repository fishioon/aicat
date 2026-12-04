# Room 管理

常驻「消息」导航进入 Room 消息页。左侧按渠道分组，渠道与组内 Room 均按最近活动倒序排列；右侧显示所选 Room 的消息流，会话设置从顶栏打开右侧浮卡。Agent 外发、定时触发与任务执行另写入 `logs/aicat.log`。

Room 名称优先显示用户自定义名称，其次使用渠道同步的平台名称，再次使用平台会话标识。卸载渠道后 Room 仍保留。分组默认展开，搜索时临时展开命中的组，清空后恢复折叠状态；Room 条目显示名称、时间和非默认模式标记。

消息折叠时显示正文摘要、发送者、类型、标识与时间；展开后显示完整正文和字段，保留换行并支持文本选择与复制。备注、身份、提及和回复对象仅在非空时显示。消息页行为与布局由 `ui/src/components/MessagesPage.vue` 和公共样式维护。

侧栏标题右侧的搜索图标展开列表搜索，按钮旁和空列表提供「添加消息渠道」，跳转扩展页并将搜索设为 `tag:channel`；入口不安装或启用渠道，未保存的 Room 设置须确认放弃。

## Room 设置

会话设置浮卡默认显示名称与自动处理；会话标识、触发条件默认折叠。平台寻址由渠道插件自行完成，Room 设置不包含外发名称。高级配置默认折叠，包含 model、Room prompt 和文本 JSON context；只有展开高级配置才向实际执行入口读取模型列表，空值使用 Codex 默认。

触发条件由三组独立开关组成，任一命中即触发：

- Chat 模式：别人私聊，或群聊中真实 @ 当前账号。
- 规则匹配：正则匹配别人发送的消息。
- 自己发送的消息：正则匹配当前账号发出的消息。Agent 的回复回流后也属于自己发送的消息，需确保回复不会匹配。

节点默认值来自 `aicat.yaml` 的 `roomDefaults`，Room 的覆盖设置和持久 thread 状态保存在 `rooms/<稳定ID>/room.json`。未保存设置不被状态刷新覆盖，切换 Room 或点「添加消息渠道」时提示丢弃修改。保存校验失败保持原配置，后续任务使用新配置。

身份和表达方式使用现有 prompt/context，依次继承全局默认、渠道模板及绑定账号的动态默认配置、Room 覆盖项。渠道资料更新在后续独立 turn 生效；Room 已显式配置的字段优先。配置示例与资料来源见 [Agent 身份](../agent-identity.md)。

从 v2 以前的 Room 存储升级时，启动会将旧 Room 目录和旧 YAML Room 设置归档到 Home 的 `room-archive/pre-v2-*/`。下一条入站消息会按当前默认值建立 Room 并开始新的历史。

页面通过 typed Desktop 服务读取，变更通知刷新，无额外轮询或插件业务页面。

## 验证

`node e2e/ui-v2-messages.cjs bin/aicat-e2e` 验证渠道分组、搜索、消息展开与复制，并保存浅深主题和不同宽度的截图。

后台定向验证：`make e2e-build` 后执行 `node e2e/messages.cjs bin/aicat-e2e build/messages-<run>`。真实 NPM 安装与宿主、Room 存储和 headless 浏览器覆盖 Room 列表与搜索、添加消息渠道跳转、设置草稿保留、校验与保存、三组触发条件、高级配置折叠与按需模型查询，以及中英文、浅深色和 1180/860 宽度，输出报告、运行日志与截图。

`node e2e/rooms.cjs bin/aicat-e2e build/rooms-<run>` 额外覆盖完整 Room 调度、触发、配置、权限和账号隔离。平台与模型夹具不代表真实送达或真实模型能力；这些入口均不操作真实桌面或账号。

`node e2e/room-attachments.cjs bin/aicat-e2e build/room-attachments-<run>` 通过真实 Codex app-server 和本地 Responses 夹具验收渠道附件落盘、重推、无效输入、主线程文本输入和子线程读取原图，覆盖纯文本续轮和追问复看。追加 `real-model` 使用当前已登录的 Codex 对合成图读取两处随机数字，并与合成渠道完成 MCP 回复。
