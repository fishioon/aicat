# AICat 工程约束

| 规则 | 执行机制 |
| --- | --- |
| AICAT-MSG-002 · Room 只负责通用对话、授权隔离、调度和回传。外部服务的操作和流程由服务通过 MCP 提供。 | `make lint-room-instructions` · [本地检查](internal/agent/instructions_test.go) · [CI](.github/workflows/room-boundary.yml) |

验收外部服务时，从 MCP 读取指引并检查操作结果。不要要求宿主提示包含某项业务的文案。业务示例可以放在测试夹具里。
