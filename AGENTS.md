# AICat 工程约束

按原意和范围遵守约束，仅在实质影响当前决策时提及。不泛化局部要求，不因复述提高优先级。

记录自主做出的设计选择，交付时简述关键取舍和理由。

## 消息与 Room

| 规则 | 约束 | 本地与 [CI] 检查 |
| --- | --- | --- |
| AICAT-MSG-001 | “测试群”和 mini 群消息验收仅限企业微信「虾群」。发送须由用户明确要求，统一走[验收入口](scripts/mini-message.py)（预检、防重发）。 | `make lint-mini-message` |
| AICAT-MSG-002 | Room 宿主只处理通用会话、授权隔离、调度和回传。业务流程由外部 MCP 提供，按实际操作结果验收。 | `make lint-room-instructions` |
| AICAT-MSG-003 | 运行时 Prompt 或指令配置变更须通过群聊和私聊的真实模型回归方可合入。 | `make test-prompt` |

群消息验收的桌面操作只用同级 `aicat-wecom-local/send.applescript`。禁止打开或操作个人微信，也不得用通用 UI 自动化找群。

插件须核对账号、群名和输入框。遇草稿或目标不符，保持原样并停止。回执不明先查 mini 入站记录，不自动重发，不换群或客户端。

## 数据目录

Home 顶层只保留 `aicat.yaml` 和[约定的七类目录](docs/configuration_CN.md#数据目录)。新路径从 [internal/home](internal/home/home.go) 获取，按用途放入对应目录。布局变更使用独立的离线迁移脚本和旧目录测试，运行时只读写当前布局。

## 文档维护

文档只补充代码、配置和测试未说明的用法、外部契约、设计理由和风险边界。每项只写一处，其他位置用链接。行为变更时就地更新或删除旧说明。

开发过程、一次性验收和发布记录留在 Git、CI 或任务中。运行时加载的 Markdown 按产品代码维护。

## 分支与发布

- 保留其他任务的未提交改动。日常修复基于最新 `origin/main`。
- 短期分支验证后合入主线。清理前核对独有改动、关联 PR 和工作树。
- 日常更新用 [daily](docs/development.md#日常更新)。macOS App 或 DMG 公证须由用户明确要求。
- 正式发布选用通过 [CI] 的主线提交，核对运行版本与目标提交。回滚用已验证的旧版本。

[CI]: .github/workflows/room-boundary.yml
