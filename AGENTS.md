# AICat 工程约束

| 规则 | 约束 | 本地与 [CI](.github/workflows/room-boundary.yml) 检查 |
| --- | --- | --- |
| AICAT-MSG-001 | “测试群”和 mini 部署后的群消息验收只指企业微信「虾群」，仅用[专用脚本](scripts/mini-message.py)。 | `make lint-mini-message` |
| AICAT-MSG-002 | Room 宿主只处理通用会话、授权隔离、调度和回传。业务流程由外部 MCP 提供，验收时检查实际操作结果。 | `make lint-room-instructions` |

仅在用户明确要求发送时执行群消息验收。禁止打开或操作个人微信，也不得用通用 UI 自动化找群。遇到草稿或目标不符时原样保留并停止。回执不明先查 mini 入站记录，不自动重发、不换群、不换客户端。用法见 `python3 scripts/mini-message.py --help`。
