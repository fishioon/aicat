# aicat UI v2 维护入口

当前界面规范以 [design-language.md](design-language.md) 为准，控件取值与来源见 [codex-style-sample.md](codex-style-sample.md)。静态 HTML 预览用于设计对照，实际行为以 Vue 页面和后台 E2E 为准。

## 当前实现

- 五个模块共用 `SidebarPanel`、`SidebarGroup`、`SidebarItem`；主页、接入 Agent 和供应商共用 `HomeSidebar`。
- 模块轨道宽 52px，侧栏最小宽 238px，顶部控制区与主区顶栏高 44px。侧栏宽度与折叠状态跨模块保留。
- 消息侧栏按渠道分组，消息正文支持行内展开、字段查看和复制；会话设置使用右侧浮卡。
- 流量侧栏按固定、域名、应用平铺筛选，历史导航恢复所选筛选项。
- 扩展侧栏仍按已启用与推荐分组，主区直接展示所选扩展详情。

## 验证入口

- `make frontend-check`：前端类型、翻译、格式与脚本语法。
- `make check-fast`：Go 测试、vet 与前端类型、翻译。
- `make e2e`：重新构建并运行完整后台验收。
- `node e2e/codex-style.cjs build/codex-style-sample/verification`：公共控件。来源取值检查的 CSS 输入要求见 [样板验证命令](codex-style-sample.md)。
- `node e2e/ui-v2-messages.cjs bin/aicat-e2e`：消息分组与展开行为。

后台运行约束见 [E2E 后台运行](../agents/rules/e2e-background.md)。原生窗口、系统授权和真实账号不由 headless 验收替代。
