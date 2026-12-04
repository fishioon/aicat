# 样式

## 何时读

改动 CSS、组件内样式、主题色，或清理样式声明时。

## 约束

- 样式尽量简单、统一，优先保持原生表现，只在关键位置使用主题色。
- 严格遵守 `docs/design/design-language.md` 的壳层骨架、语义变量与组件白名单：
  - 顶栏横线只属于右侧主工作区，不画通栏全局横线。
  - 侧栏统一复用 `SidebarPanel`、`SidebarGroup`、`SidebarItem`。所有模块复用全局 `.btn`、`.icon-btn`、`.switch`、`.seg`、`.field`、`.card-list`、`.inspector-card`，禁止为单个模块新增私有按钮、开关或侧栏选中态变体。
  - 悬停统一使用 `--hover`，选中统一使用 `--active`，圆角使用 `--r1 / --r2 / --r3`（`4 / 8 / 12px`），侧栏行统一用 `--side-row-radius`（`10px`）；菜单/菜单项/表单对话框使用 `--menu-radius / --menu-item-radius / --dialog-radius`（`16 / 12 / 24px`）。公共控件不使用品牌青绿，源码基线与未确认项见 `docs/design/codex-style-sample.md`。
- 能修改或合并原有规则时，不新增覆盖规则。
- 清理样式时只处理明显多余的声明，不扩大范围或重新设计界面。
- 图标尺寸、线宽、颜色与圆角以 `docs/design/design-language.md`、`docs/design/icon-standard.md` 为准。

## 来源

迁移自 `AGENTS.md` 既有条目，并随 UI v2 统一设计规范更新，防止各模块各自新增私有控件和破坏壳层一致性。

## 何时可删

项目改用组件库或设计令牌体系并由其统一约束，或设计文档被新基线取代时。
