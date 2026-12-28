# AICat 工程约束

| 规则 | 约束 | 本地与 [CI](.github/workflows/room-boundary.yml) 检查 |
| --- | --- | --- |
| AICAT-MSG-001 | “测试群”和 mini 群消息验收仅指企业微信「虾群」。[验收入口](scripts/mini-message.py)负责预检和防重发，桌面操作统一复用同级 `aicat-wecom-local/send.applescript`。 | `make lint-mini-message` |
| AICAT-MSG-002 | Room 宿主只处理通用会话、授权隔离、调度和回传。业务流程由外部 MCP 提供，验收时检查实际操作结果。 | `make lint-room-instructions` |
| AICAT-MSG-003 | 运行时 Prompt 或指令配置变更须通过群聊和私聊的真实模型回归方可合入。 | `make test-prompt` |

仅在用户明确要求发送时通过验收入口执行。禁止打开或操作个人微信，也不得用通用 UI 自动化找群。插件须核对账号、群名和输入框，遇到草稿或目标不符时原样保留并停止。回执不明先查 mini 入站记录，不自动重发、不换群、不换客户端。用法见 `python3 scripts/mini-message.py --help`。

## 设计决策

实现时随手记录自主做出的审美与设计选择，尤其是对已有设计的改动。交付时逐项说明选择、理由和实际考虑过的备选方案及其利弊。用户指定或沿用既有规范的部分单独标明。

## 文档维护

代码、配置和测试能直接说明的内容不重复记录。只维护必要的使用步骤、外部契约、设计原因和风险边界，每项只写一处，其他位置用链接。行为变更时就地修正或删除旧说明，开发过程、一次性验收和发布流水留在 Git、CI 或任务记录中。运行时加载的 Markdown 按产品代码维护。

## 分支与发布

只有用户明确要求公证时，才执行 macOS App 或 DMG 公证。构建、签名、打包、部署或发布请求均不默认授权公证。日常更新使用 [daily](docs/development.md#日常更新)。

日常修复以最新 `origin/main` 为基线。短期分支验证后合入主线，先核对独有改动、关联 PR 和工作树，再清理分支。保留其他任务尚未提交的修改。正式发布选择通过 [CI](.github/workflows/room-boundary.yml) 的主线提交，核对运行版本与目标提交，回滚时使用已验证的旧版本。
