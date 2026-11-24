# Linux 微信

`@aicat/wechat-linux` 是独立 NPM 消息渠道，由 [aicat-wechat-linux](https://github.com/fishioon/aicat-wechat-linux) 维护。它连接 [Webox](https://github.com/netcat-ai/webox)：Webox 在 Docker 中运行 Linux 微信，读取本地数据库并通过微信界面发送。渠道按 Webox 游标拉取消息，Room 落盘确认后推进游标。Agent 显式调用 MCP 后，渠道经 Webox 发送文本或图片。`webox_ui` 回执表示微信发送脚本已执行，实际送达仍需核对平台回流或接收端。

## Sub-features

- 只接入在微信中把备注设为 `webox.` 开头的联系人或群聊；完整备注作为 Room 的默认显示名，例如 `webox.test`。不同步头像和群成员。
- 启用时由包的准备入口调用 Webox `/userinfo`，把当前微信账号写入身份字段；Webox 换号后渠道报错并要求重新启用，新账号使用独立 Room。
- 首次启用导入 Webox 默认最近五天的消息并标记为历史，只保存不触发；之后的消息按 Room 触发规则处理。群聊中提及的账号来自 Webox `tolist`。
- 文本与引用回复正文进入 Room，引用消息的原消息 ID 保存为 `reply_to`。含 Webox 文件引用的图片和 GIF 可由 Agent 按需取回，aicat 原样归档到对应 Room。取图需要 Webox 提供 `GET /ilink/bot/media`。
- 发送图片需要配置 Webox 共享媒体目录。Agent 提供目标 Room 内的图片路径，宿主校验文件后交给插件暂存到目标会话的 `outbox/`，发送调用返回后清理暂存文件。
- 扩展实现、打包与专属验收由外部仓库维护；aicat 提供 NPM 安装、通用宿主、Room 持久化、Agent 调度与显式 MCP 回复。

## How to get to it (user POV)

先按 Webox 说明启动容器并在 noVNC 页面登录微信，给需要接入的会话设置 `webox.` 开头的备注。扩展 → 推荐 → Linux 微信，安装后填写 Webox 地址（如 `http://127.0.0.1:38080`）和 Token（Webox 状态目录下的 `weagent/api-token`），保存后启用。微信账号 ID 在高级设置中显示，由启用自动获取。自动处理在「消息」Room 管理页对应 Room 中设置。

## Driving it with Playwright and native harness

在 [扩展仓库](https://github.com/fishioon/aicat-wechat-linux) 运行：

```sh
npm run e2e -- --aicat ../aicat
```

实际扩展包由本机 NPM registry 提供，使用 Webox HTTP 协议替身、隔离 Home 与后台 aicat 验证消息→Room→Agent→MCP→Webox 发送。报告与日志保存在扩展仓库的 `build/`。

## Gotchas

- 主仓库的 `make e2e` 不代替本扩展的完整接入验收。
- Webox 替身不证明真实微信收发；真实送达需连接已登录的 Webox 容器验证。
- 包尚未发布到公网 NPM，推荐目录仅保留元数据。
