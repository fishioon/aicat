# AICat 工程约束

| 规则 | 执行机制 |
| --- | --- |
| AICAT-MSG-001 · mini 群消息验收使用企微指定群和发送脚本。 | `make lint-mini-message` · [发送脚本](scripts/mini-message.py) · [CI](.github/workflows/room-boundary.yml) |
| AICAT-MSG-002 · Room 只负责通用对话、授权隔离、调度和回传。外部服务的操作和流程由服务通过 MCP 提供。 | `make lint-room-instructions` · [本地检查](internal/agent/instructions_test.go) · [CI](.github/workflows/room-boundary.yml) |

验收外部服务时，从 MCP 读取指引并检查操作结果。不要要求宿主提示包含某项业务的文案。业务示例可以放在测试夹具里。

## mini 消息验收（AICAT-MSG-001）

- 在本项目中，“测试群”“虾群”和 mini 部署后的群消息验收均指企业微信（`wecom-local`）的「虾群」。只能通过企微脚本发送。禁止打开、搜索、操作个人微信或用个人微信代发。不得用通用 UI 自动化寻找候选群。
- 只有在用户明确要求发送时才执行。用 `python3 scripts/mini-message.py 请求.json` 先检查请求，确认后对原文件加 `--send` 执行一次。每次预检仅供一次尝试，超时也会消耗本次预检。请求格式为 `{"channel":"wecom-local","searchName":"虾群","text":"测试内容"}`。
- 渠道、群名、企业微信前台进程或输入框不符时停止。有草稿时保留原文。发送回执不明时先查 mini 的入站记录，不自动重发、不换群、不换客户端。
