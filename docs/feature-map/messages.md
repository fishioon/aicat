# Room 管理

常驻「消息」导航进入 Room 消息页。左侧按渠道分组，渠道与组内 Room 均按最近活动倒序排列；右侧显示所选 Room 的消息流，会话设置从顶栏打开右侧浮卡。Agent 外发、定时触发与任务执行另写入 `logs/aicat.log`。

Room 显示名优先使用渠道同步的名称，缺失时使用平台会话标识。消息侧栏、会话标题、定时规则和 `rooms_list` 共用这套名称。卸载渠道后 Room 仍保留。分组默认展开，搜索时临时展开命中的组，清空后恢复折叠状态；Room 条目显示名称和非默认模式标记。

消息折叠时显示正文摘要、发送者、类型、标识与时间；展开后显示完整正文和字段，保留换行并支持文本选择与复制。备注、身份、提及和回复对象仅在非空时显示。消息页行为与布局由 `ui/src/components/MessagesPage.vue` 和公共样式维护。

侧栏标题右侧的搜索图标展开列表搜索，按钮旁和空列表提供「添加消息渠道」，跳转扩展页并将搜索设为 `tag:channel`；入口不安装或启用渠道，未保存的 Room 设置须确认放弃。

## Room 设置

会话设置浮卡默认收起，从顶栏打开。平台寻址由渠道插件自行完成，Room 设置不包含外发名称。高级配置包含 Agent、model、Room prompt 和文本 JSON context。打开浮卡时从实际执行入口读取可用模型，加载完成后可选择，失败时可重试。选择器显示模型 ID，空值跟随当前 Agent 默认模型。切换 Agent 会清空已选模型，新消息从下一独立回合开始交给新 Agent；已有 Room 缺省使用 Codex。

内置执行入口为 Codex、Claude Code（需安装 `claude-agent-acp`）、Gemini CLI（`gemini --acp`）及 DeepSeek Harness（`dsh acp`）。使用对应 CLI 的本机认证和配置。ACP Agent 需支持 HTTP MCP，并提供 `session/load` 或 `session/resume`。运行中的追加消息按原序留到下一轮。模型查询读取 Agent 在 Room 工作目录下返回的可选项。

在 `aicat.yaml` 中用 `roomDefaults.agent` 设置默认 Agent。用 `messageExecution.acpAgents` 覆盖启动命令或登记其他 ACP Agent，Room 只保存对应的 ID。启动程序必须能从桌面进程的 PATH 找到，也可以配置绝对路径。例如：

```yaml
messageExecution:
  acpAgents:
    opencode:
      command: /opt/homebrew/bin/opencode
      args: [acp]
```

浮卡的成员按稳定成员 ID 排序。刷新成员资料时，返回字段的顺序不影响成员位置，选中状态跟随成员 ID。

用户明确要求切换模型时，Agent 先调用 `rooms_models_list` 查询实际执行入口的模型，再调用 `rooms_model_set` 保存准确的模型 ID。模型名称有歧义时先让用户选择。工具仅接受 `model`，目标会话取自宿主注入的 MCP 请求头，并核对渠道与绑定来源；缺少上下文、未知模型或模型查询失败时不修改配置。保存仅更新模型覆盖项，当前回合继续使用原模型，后续独立回合使用新模型；模型改变时新建 thread，消息历史和其他会话设置保留。成功后通过 `messages_send` 确认下一条消息生效。模型列表可选不代表供应商推理一定成功。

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

后台定向验证：`make e2e-build` 后执行 `node e2e/messages.cjs bin/aicat-e2e build/messages-<run>`。真实 NPM 安装与宿主、Room 存储和 headless 浏览器覆盖 Room 列表与搜索、添加消息渠道跳转、设置草稿保留、校验与保存、三组触发条件、按需模型查询与模型 ID 显示，以及中英文、浅深色和 1180/860 宽度，输出报告、运行日志与截图。

`node e2e/rooms.cjs bin/aicat-e2e build/rooms-<run>` 额外覆盖完整 Room 调度、触发、配置、权限和账号隔离，以及 MCP 模型切换、错误不落盘、旧回合确认、下一轮新模型、重复切换与重启保留。平台与模型夹具不代表真实送达或真实模型能力；这些入口均不操作真实桌面或账号。

`node e2e/room-attachments.cjs bin/aicat-e2e build/room-attachments-<run>` 通过真实 Codex app-server 和本地 Responses 夹具验收渠道附件落盘、重推、无效输入、主线程文本输入和子线程读取原图，覆盖纯文本续轮和追问复看。追加 `real-model` 使用当前已登录的 Codex 对合成图读取两处随机数字，并与合成渠道完成 MCP 回复。

定向验收 `node e2e/rooms.cjs bin/aicat-e2e build/room-agents-<run> agents` 从桌面切换 Agent 和模型，以本地 ACP 协议夹具验证会话恢复、运行中排队和实际 HTTP MCP 渠道回复。

本机已安装上述三个 ACP 入口时，使用 `node e2e/rooms.cjs bin/aicat-e2e build/room-agents-cli-<run> agents-cli` 验证真实 CLI。该入口使用隔离的 CLI Home、本地模型响应和合成渠道，逐个检查实际模型列表、会话恢复和两次 MCP 回复。Claude 验收使用逐次确认模式，aicat 根据 CLI 提供的工具来源确认本次调用。
