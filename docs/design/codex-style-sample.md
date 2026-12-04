# Codex 源码样板

本文保存 UI v2 采用的来源声明与对照方法，不要求后续界面持续匹配 Codex。日常维护见 [界面设计语言](design-language.md)，当前取值以公共组件和 `ui/src/app.css` 为准。

## 基线与范围

参考本机 ChatGPT.app 中的 Codex 26.1123.101703（33106），`webview.asar` SHA-256 为 `5609ffc31be92c3fea3193bec625386595bdb74b84c48916c096d6ebe191c578`。主样式是 `webview/assets/async/c3db79ed303e.css`。本样板以 electron / 非 extension 默认分支为声明基线，不代表运行中的 Codex 当前启用了所有这些声明。

aicat 保持 Vue/MyGo、52px 模块轨道和现有模块结构。侧栏默认使用 238px 的下限，两者合计 290px。公共操作使用中性色，成功、警告和错误使用独立语义色。

## 已采用的源码声明

| aicat | Codex 来源 | 样板映射 |
| --- | --- | --- |
| `--surface` | `--app-color-background-surface` | 浅色白色、深色 #181818 |
| `--chrome` | `--app-color-background-surface-under` | 浅色 #f9f9f9、深色黑色；不模拟原生材质 |
| `--ink` | `--app-color-text-foreground` | #1a1c1f / #dfdfdf |
| `--ink-2 / --ink-3` | foreground-secondary / tertiary | oklab 混色；浅色正文70%/50%，深色白色70%/50% |
| `--line / --line-strong` | app-color-border / border-heavy | 浅色正文8%/12%，深色白色8%/16% |
| `--hover / --active` | secondary-ghost-hover / active | 浅色正文5%/12%；深色白色8%/正文16% |
| `--action / --on-action` | neutral-solid / text-neutral-solid | 正文色 / 主画布色；选择中性操作角色是 aicat 的设计映射 |
| `--focus-ring` | color-ring-accent | #0169cc / #0285ff |
| `--ui-weight` | electron font-ui-weight | 430 |
| 侧栏模块标题 | `sidebar.customize.title` 经 `R803` 的侧栏头部使用 `text-heading-sm leading-6 font-semibold`，与 Activity 声明一致 | 18px、行高 24px、字重 600，沿用 aicat 系统字体 |
| 模块轨道 | `334728.54c7a8a753.js` 的 rail 布局与 `990574.2027be1041.js` 的 rail 列表，CSS `size-9`、`gap-2` | 36px 按钮、8px 按钮间距、44px 中心步距 |
| 侧栏与主区边界 | `334728.54c7a8a753.js` 的双栏布局下限和 `223015.407441d291.js` 的 `border-l-hairline` | 窗口左缘至主区最短 290px，分隔线绘制在主区侧，高像素密度下宽 0.5px |
| 文本按钮 | `b737be1cd24d.css` 的 `data-size=sm/md/lg`、`control-gutter` 和 `button-gap` | 28/32/36px 高度，13px 字号，水平内边距 10/12/12px，图文间距 4/6/6px |
| 输入框、选择框与搜索 | `c3db79ed303e.css` 的 `input-outline-border-color`、`control-gutter-sm`，`9204f5153649.css` 的小号选择框 | 小号描边字段用 28px 高度和 10px 水平内边距。搜索图标与快捷键按字段高度居中 |
| 分段控件 | `295022.d062693306.js` 中的 `inset` 变体、`638731.3dd48c9468.js` 中的选中态 | 2px 内边距与选项间距、10px 外圆角、8px 内圆角，选中片使用主画布色 |
| 设置开关 | `378472.5653685a1b.js` 调用 `992878.a005cf454b.js` 的 `F0xz`，选用其默认尺寸和中性色变体 | 32×20px 轨道、16px 滑块、距两端各 2px；菜单内置开关另有独立尺寸 |
| `--hairline` | hairline 与 resolution 条件 | 1px；像素密度≥1.5x时0.5px |
| `--menu-radius / --menu-item-radius` | menu-radius / menu-item-radius | 16/12px |
| 菜单字号、间距 | `78ac799eab4b.css` 的菜单面与选项，electron 默认 `menu-font-size / menu-line-height / menu-item-padding` | 13px、约 18.57px 行高、4px 8px 内边距 |
| `--overlay-shadow` | shadow-dropdown-overlay | 0.5px描边及 0 8px 16px -4px #0000001f |
| 表单与确认对话框 | `992878.a005cf454b.js` 的 `form`/`confirmation` 变体，`498272b40e71.css` 的 `dimmedOverlay`，`shadow-form-dialog` | 24px 圆角、20px 内边距、0.5px 描边和双层投影。遮罩浅色 #e3e3e380、深色 #00000080、模糊 1px |

## 尚未确认与明确保留

Codex 的模式切换器在 `334728.54c7a8a753.js` 中通过 `sidebarElectron.productMode.trigger` 定位。可见的 Codex 字标是 `h-3.5` 的 SVG，原始 viewBox 为 `322 × 80`，CSS 高度为 14px。模块轨道顶部通过 `(导航头部高度 − 36px) / 2` 居中首个按钮。并排实窗截图中，Codex 前四颗图标的轮廓中心相邻约 88 个 Retina 截图像素，与 44 CSS px 中心步距吻合。aicat 在现有 44px 顶栏下让标题与首个模块按钮共用 `y = 69px` 的中心线。

- 当前 Codex 的外观 preset、动态注入、具体组件 props、窗口材质、原生字体渲染没有运行时证据。未宣称整窗像素一致。
- 保留 aicat 的44px顶栏、52px轨道、侧栏结构和业务页面布局。Codex 的 toolbar 有46/36/40px等不同角色，不能直接替换原生标题栏高度。
- 选择列表和 tooltip 继续使用系统控件。Codex 的浮层式选择列表和自绘 tooltip 有各自的键盘交互与渲染路径。
- Toast、业务卡片、请求表格、消息内容和布尔状态色保留 aicat 的设计。Codex 的聊天、编辑器和工具视图具有各自的样式作用域。
- 浮层采用包内 elevated-primary-opaque 的白色/#282828基色，不复制未确认的原生透明材质；菜单透明度/模糊仍待实窗确认。
- 标题栏横线和模块轨道内侧分隔线使用既有壳层样式。
- 中性色进入现有开关、模式点和动作提示；状态色与图表分类色不是品牌装饰，保持现有语义。

## 可重复验证

```sh
make frontend-e2e e2e-fast
node e2e/codex-style.cjs build/codex-style-sample/verification
```

脚本启动隔离 Home、隐藏原生窗口和真实 Desktop 服务，使用 headless Chromium。验收覆盖通用设置、代理开关两态、折叠侧栏、扩展搜索与菜单、供应商表单和移除确认对话框。报告记录两主题下的计算样式、尺寸与截图，并检查菜单和对话框的 Esc 关闭及焦点回归。系统代理使用隔离的模拟 OS 服务，供应商连接本地验收服务。

自动验收截图属于实际 aicat 前端和真实业务服务的浏览器渲染。轨道布局另由 `e2e/titlebar-navigation.cjs` 测量所有模块按钮和 SVG 的中心，覆盖双主题和两种窗口宽度。用户提供的 Codex 实窗截图用于核对轨道步距，字形与窗口材质未作整窗像素匹配评估。

源码声明及原始作用域保存在 [codex-source-declarations.json](codex-source-declarations.json)。对完整提取CSS的颜色级联核验命令：

```sh
node e2e/codex-source-tokens.cjs /absolute/path/to/c3db79ed303e.css
```

该命令在隔离页面中加载源码CSS，不连接或执行 Codex 应用。逐一比较12项语义颜色在两主题的浏览器解析结果，保存24项结果，独立于 aicat 业务流程截图验收。
