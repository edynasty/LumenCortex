# 设计实验（Design Lab）

把需要在候选方案之间做视觉裁决的问题，用**生产组件和生产样式表**并排画出来比较。候选方案与已采用方案的区别只在它声明的 Token 覆盖或实验样式（`frontend/src/design-lab/lab.css`），所以图里的"采用"就是应用里实际的样子。没有 Bridge、没有 Core、没有冒充产品数据的夹具。

| 项 | 内容 |
|---|---|
| 入口 | `frontend/design-lab.html`（只在开发服务器上；生产构建只有 `index.html` 一个入口） |
| 代码 | `frontend/src/design-lab/`（`Lab.tsx` 板面、`LabTitleRow.tsx` 标题行样机、`ActivityLab.tsx` 活动指示候选） |
| 截图 | 本目录，每块板深色 / 浅色各一张，2 倍像素 |
| 重新生成 | `cd frontend && npx playwright test -c playwright.lab.config.ts design-lab/capture.lab.ts`（板或它展示的 Token 变化时运行） |
| 浏览 | `npm run dev` 后打开 `http://127.0.0.1:34115/design-lab.html?theme=dark&plate=modes` |

截图的做法：Chromium，`reducedMotion: reduce`；悬停、按下、键盘焦点三种状态通过 DevTools 协议强制到状态样本上（`CSS.forcePseudoState`），一张图同时显示，样式仍是生产 CSS；拖动样本是一次真实的鼠标拖动，在按住时截图。

## 板面与裁决

| 板 | 问题 | 候选 | 裁决 | 设计决定 | 截图 |
|---|---|---|---|---|---|
| `heights` | 标题行高度 | 40 / 42（Carbon）/ 46（折中）/ 52（R2） | **40**：AppKit 统一紧凑工具栏把交通灯中心放在 y=20，28px 控件与它同一中线；42、46 没有对应的原生几何 | RC-CHG-01、LC-D01 | [深](heights-dark.png) · [浅](heights-light.png) |
| `tabs` | Tab 形状与状态 | 胶囊 / 柔和圆角 8px / 紧凑 6px（Devin 实测）；560 宽 8 个 Tab | **柔和圆角 8px**；活动 = 实底 + 0.5px 描边 + 控件阴影，悬停只是浅叠层 | RC-CHG-02、LC-D07 | [深](tabs-dark.png) · [浅](tabs-light.png) |
| `modes` | 模式开关 | A Devin 下拉 / B Carbon 分段 / C 融合 | **C**：一次点击，中性凹槽 + 凸起滑块，与活动 Tab 同材质，不读作第二排 Tab；窄窗只留图标；另一模式的分段承载 Focus Pulse（数字 + 形状） | RC-CHG-03、LC-D05、LC-D06 | [深](modes-dark.png) · [浅](modes-light.png) |
| `r2r3` | R2 → R3 对照 | R2（`74b6c44`）/ R3 | **R3**：行高 52 → 40，圆角按控件高度分级，活动 Tab 实底凸起，拖动保留区 96 / 48px | RC-CHG-01、RC-CHG-02 | [深](r2r3-dark.png) · [浅](r2r3-light.png) |
| `activity` | 活动指示（Owner 2026-11-25："loading 图标太丑"） | 旧 A1 三分转、旧三点；A 弧、B 流光、C 流光环、D 三点环行、E 光圈。每个候选画出各尺寸和一圈中的定格帧，并放进 Tab、侧栏行、对话三个真实位置 | **C 流光环**：外形始终是与"完成 / 失败 / 中断"同尺寸、同描边的完整圆，结束时原位换成状态图标；1.2s 匀速一圈、身后渐隐；只转 `transform`，所有实例同相 | LC-D10 | [深](activity-dark.png) · [浅](activity-light.png) |
| 拖动样本 | Tab 拖动中的样子 | — | 被拖的 Tab 抬起、插入线落在间隙 | Owner §5.1 | [深](tab-drag-dark.png) · [浅](tab-drag-light.png) |
| 主标题字号（`RC-DEL-03`） | Carbon 建议欢迎页与 Agents 首页的主标题从 24 收到 22 | 欢迎页产品名 24 / 20；首页提问 24 / 20 | **欢迎页保留 24**（`--text-display`，短的拉丁字母品牌名、位于 88px 图标之下，20 显得弱）；**首页提问用 20**（`--text-xl`，页面标题级，输入框是这一页的主体）；不引入 22 这一级 | RC-DEL-03 | [对照](display-size-compare.png)（深色） |

## 这些图不能证明的

- **不是 WKWebView。** 字体渲染、`-webkit-app-region` 的实际拖动、交通灯位置以打包应用为准，见 [verification/UI_PROBE.md](../verification/UI_PROBE.md) 与 [模块 1 验收](../module-1-shell/ACCEPTANCE.md)。
- **动效看不到。** 定格帧只说明轨迹；实际转速与同相由 Playwright（"activity rings that mounted at different times turn in step"）和打包应用探针 `m1-s0/15` 测量。
- **"是否足够圆润、精致"** 是 Owner 的判断，图只提供比较的依据。

生产界面在各宽度、两套主题下的整窗截图在 [module-1-shell/screenshots/](../module-1-shell/screenshots/README.md)。
