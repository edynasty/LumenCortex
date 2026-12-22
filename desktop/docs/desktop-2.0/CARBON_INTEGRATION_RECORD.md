# Carbon 独立评审：来源与整合记录

## 1. 来源

| 项 | 内容 |
|---|---|
| 评审者 | Gemini 4 Carbon（独立创意产品设计与架构评审） |
| 分支 / 提交 | `review/desktop-2.0-carbon` @ `aa3fb3c`（2026-11-24 16:09 +0800），工作树 `wt/desktop-2.0-review-carbon` |
| 评审基线 | Desktop `74b6c44`（`feat/desktop-2.0-workbench`）、Core `main` @ `b21049c`、Desktop 发布钉住 Core `v0.1.4`；旧 Harness 集成分支 `27880d8` |
| 原始文档 | [reviews/carbon/](reviews/carbon/README.md)，14 个文件，2170 行。**原样保留，不修改**；本仓库内对它们的任何引用都指向 `aa3fb3c` 的内容 |
| 合入方式 | `aa3fb3c` 只新增文档且以 `74b6c44` 为父提交，已快进合入 `feat/desktop-2.0-workbench`，没有改写任何提交 |
| Carbon 的环境限制 | 它对 Devin 的 GUI 观察受 macOS TCC 权限限制，文档里标 `UNKNOWN` / `TCC` 的条目没有实际观察依据 |

## 2. 整合方式

- Carbon 的 26 项修改建议与 6 项创新都是**候选设计**，由主设计师逐项裁决，结果在 [DESIGN_DECISIONS.md](DESIGN_DECISIONS.md)；Carbon 文档本身不是规范。
- 客观缺陷（代码或文档与事实不符）单独登记为 Finding，按"谁发现谁修复"处理（§4），登记在 [REVIEW_LEDGER.md](REVIEW_LEDGER.md)。
- Carbon 未能实测的 Devin 细节，本轮用辅助功能接口做了只读测量（[research/DEVIN_AX_MEASUREMENTS.md](research/DEVIN_AX_MEASUREMENTS.md)），§3 列出与 Carbon 判断的对照。

## 3. Carbon 关于 Devin 的关键判断与本轮实测对照

| Carbon 判断 | 本轮实测 | 结论 |
|---|---|---|
| Devin 用顶部下拉切换模式，需要两次点击 | 下拉"Agents"84×28，两项菜单；菜单栏无模式快捷键 | 成立 |
| 会话 Tab 在标题行 | 成立；Tab 28 高、6px 圆角，关闭按钮在左端、悬停出现 | 成立；细节补全 |
| 建议标题行 42px | Devin 是 40px；macOS 能与交通灯对齐的行高只有 32 / 40 / 52 | 42 不采用，改 40 |
| 建议 Tab 8px 圆角 | Devin 6px | 方向成立；LC 取 8（裁决见 RC-CHG-02） |
| Settings 作为 Tab | Devin 的设置作为标题行 Tab 打开 | 成立 |
| IDE 视图是 VS Code 工作台 | 成立：`monaco-workbench`，文件 Tab 在编辑器组 | 成立；据此不把 IDE 文件放进标题行（RC-CHG-04） |
| 动效时长与曲线 | 本轮同样无法录屏 | 仍未验证 |

## 4. 客观 Finding

| ID | 严重度 | 内容 | 核实 | 负责人 | 状态 |
|---|---|---|---|---|---|
| `CARBON-F01` | P2（Carbon 定 P1，见下） | 标题行拖动保留区 `.toolbar-spacer` 在 Tab 多时缩到 0 | **成立**。`visual-tests/titlebar-drag.spec.ts` 在修复前的代码上失败：8 个 Tab 时标题行中线最长可拖动段 ≥820 宽为 24px，560 宽为 12px | 发现者 Carbon；Owner 在本轮任务 §5.1 把"保障可用的原生窗口拖动区域"明确交给主设计师，因此由主设计师在标题行 R3 中修复 | 见 [REVIEW_LEDGER.md](REVIEW_LEDGER.md) |
| `CARBON-F02` | P3 | `docs/design-system.md` 的语义圆角表与代码不一致：`--r-card` 写 10（代码 `var(--r-lg)` = 14），`--r-inset` 写 6（代码 `var(--r-sm)` = 8） | **成立**（`docs/design-system.md:83-84` 与 `frontend/src/styles/tokens.css:57-58`） | Carbon | OPEN，列入 Carbon 修复清单（§5） |

`CARBON-F01` 的严重度：Carbon 称"整个标题栏没有任何空白可拖动"，实测不成立——52px 行里 Tab 上下各有 12px 的带仍可拖动（同一测试在 y=3 一线整行可拖）。所以在当前 52px 行上它是 P2（可抓区域缩成细带，难用但不是完全不能拖）。若按 RC-CHG-01 把行高降到 40px 而不加保留区，上下带只剩 6px，会升为 P1；因此修复与降高必须同时落地。

## 5. Carbon 修复清单

| ID | 需要 Carbon 做的事 | 文件 | 前置条件 |
|---|---|---|---|
| `CARBON-F02` | 让 `docs/design-system.md` 与当时的 `tokens.css` 一致，或把它的数值表改为指向 [DESIGN_SYSTEM.md](DESIGN_SYSTEM.md) 并标明它记录的是 1.x | `docs/design-system.md` | 等标题行 R3 的 token 修改提交之后再改，避免两边同时修改同一组数值；主设计师在此期间不修改该文件 |

修复后由未参与该修复的一方复核，结果记入 [REVIEW_LEDGER.md](REVIEW_LEDGER.md)。

## 6. 修订记录

| 日期 | 修订 |
|---|---|
| 2026-11-24 | 建立本文：来源、整合方式、实测对照、2 项 Finding 与修复清单 |
