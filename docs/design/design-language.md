# 界面设计语言

aicat 面向技术用户的日常检查、接入和诊断，采用克制的中性工作台风格。Codex 是布局、交互和控件的参考；aicat 的设计取舍以本文为准，不以持续复刻 Codex 为目标。

## 设计取舍

- 以微冷的中性色组织工作台。私云青绿用于主操作按钮、已开启的开关、当前步骤、选中导航、概览图表首位色、缓存命中率和消息主动模式标记。猫云水印仅用于主页用量、流量和消息的无数据状态。成功、警告、错误及其余图表分类保留各自的颜色。
- 用留白、排版和明度建立层级，减少装饰、重复标题和嵌套边框。动画只辅助理解状态变化。
- 模块标题与主操作集中在主区顶栏；正文不再叠放一套相同工具栏。顶栏分隔线只属于主工作区。
- 导航和侧栏保持稳定，切换模块不改变窗口控制的位置；辅助设置在当前工作区内打开，保留用户的浏览上下文。
- 侧栏分组由公共组件按条目数决定是否可展开。零项时保留标题、计数和箭头位置，隐藏箭头与列表。有条目时显示箭头，沿用用户的展开选择。整栏搜索无结果时，在分组外给出一处提示。
- 同一操作层级最多突出一个主操作；普通操作、选中态和焦点使用公共控件现有的角色。

## 实现入口

颜色、尺寸、间距和交互由以下入口维护。`npm --prefix ui run lint:ui` 检查模板中公共结构的静态 class 与开关 role 归属，防止重新复制组件骨架；它不判断页面布局或任意 CSS 覆盖。

| 要调整什么 | 维护入口 |
| --- | --- |
| 浅深主题、语义颜色、字体、尺寸与公共控件样式 | [app.css](../../ui/src/app.css) |
| 窗口控制、模块导航与侧栏布局 | [App.vue](../../ui/src/App.vue)、[desktop.ts](../../ui/src/state/desktop.ts) |
| 主区顶栏、标题与业务操作插槽 | [MainHeader.vue](../../ui/src/components/MainHeader.vue) |
| 搜索输入与开关交互 | [SearchField.vue](../../ui/src/components/SearchField.vue)、[ToggleSwitch.vue](../../ui/src/components/ToggleSwitch.vue) |
| 侧栏标题、搜索、滚动区与底栏 | [SidebarPanel.vue](../../ui/src/components/SidebarPanel.vue) |
| 侧栏分组与条目 | [SidebarGroup.vue](../../ui/src/components/SidebarGroup.vue)、[SidebarItem.vue](../../ui/src/components/SidebarItem.vue) |
| 主页、接入 Agent 与供应商的共同导航 | [HomeSidebar.vue](../../ui/src/components/HomeSidebar.vue) |
| 分段选择、浮层与图标 | [Seg.vue](../../ui/src/components/Seg.vue)、[Overlays.vue](../../ui/src/components/Overlays.vue)、[图标规范](icon-standard.md) |

普通按钮、字段、列表和辅助面板复用 `app.css`；业务内容和操作仍归页面所有。

各模块的入口、分组和业务行为维护在 [Feature map](../feature-map/README.md)，不在设计文档重复。新场景先复用现有实现；确有共同需求时改公共组件，仅有新的设计取舍时补充本文。

## 验证与参考

- 静态检查使用 `make frontend-check`；交互改动运行受影响的后台 E2E，完整验收使用 `make e2e`。运行限制见 [E2E 后台运行](../agents/rules/e2e-background.md)。
- 壳层与侧栏检查入口为 `e2e/titlebar-navigation.cjs`、`e2e/sidebar-resize.cjs`；消息页为 `e2e/ui-v2-messages.cjs`；公共控件为 `e2e/codex-style.cjs`。脚本参数见源码或对应 feature map。
- 查看真实页面的浅深主题和窄窗口截图，核对可见文案、布局与键盘操作；静态 HTML 预览不替代实际界面验收。
- [Codex 源码样板](codex-style-sample.md) 保留取值来源与对照方法，仅在追溯来源时查阅，不作为日常开发的第二套规范。
