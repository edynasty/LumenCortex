# S2-R 设置重构 — 独立审核报告

> 审核者：`S2RIndependentReview`（未参与 S2-R 实现）。运行时报告的模型：`local/combo/deepseek-v4.1-flash`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-s2r`，分支 `review/desktop-2.0-s2r`，起始 `b45f6d1`。
> 本报告所在的提交是本分支 HEAD；下面的修复提交按顺序排在 `b45f6d1` 之后。

## 1. 范围

审核区间 `f447de5..b45f6d1`（S2-R 设置重构与其后续）：

- `f8a3bbb` 草稿跨分页 / 宿主 / 卸载，统一保存条，未保存标记（修 `M1-L10`）
- `b49ccd6` 注册表与搜索、作用域标签、分组导航；智能体与插件并入设置，活动栏只留工作入口（`RC-CHG-05`、`RC-DEL-03`）
- `48eec47`、`5f5bc78` 探针场景（只审断言，不运行）
- `cde37e6` 首页提问字号、`9290fa7` Playwright 用例与 trace、`c88501f` 协议名（`M1-L11`）、`b45f6d1` 文档与验收

对照的契约：`docs/desktop-2.0/module-1-shell/DESIGN.md` §7、`DESIGN_DECISIONS.md` `RC-CHG-05`/`RC-DEL-03`、`LC_DESKTOP_ACCEPTANCE_CRITERIA.md` `AC-G-01..07`、`module-1-shell/ACCEPTANCE.md` §3.5、`module-1-shell/IMPLEMENTATION.md` §8、`REVIEW_LEDGER.md` `M1-L10`/`M1-L11`。

没有修改的仓库：Core、主实现工作树 `wt/desktop-2.0-workbench`、其它工作树。没有推送、合并或打标签。没有运行打包应用探针（按指示）。

## 2. 发现

| ID | 严重度 | 触发 | 影响 | 复现 | 根因 | 修复提交 | 红 / 绿证据 | 状态 |
|---|---|---|---|---|---|---|---|---|
| S2R-IR-F01 | P2 | 打包应用 `m1-s2r/02` 在默认中文界面运行时，"活动栏没有智能体 / 插件页"的断言 | 该检查在中文界面里**永远不可能失败**：`/^(智能体\|Agents\|插件\|Plugins)\b/` 的 `\b` 需要一侧是 ASCII 词字符，`智能体` / `插件` 之后是字符串结尾（非词字符），所以永不匹配。归档运行 `2026-11-27T01-51-20Z-m1-s2r` 的 `railPages` 正是 `["对话","上下文","源代码管理"]`，`retired` 为空只是因为它比不到任何东西。`ACCEPTANCE.md` §3.5 的 `RC-DEL-03` "活动栏没有配置型入口 PASS" 因此没有实际的验证支撑。此外旧断言只查这四个名字，活动栏多出**任意**第四页也发现不了 | 见 §4 的命令 5：拿归档运行的真实标签 + 回归情形（活动栏上出现"智能体 (2)"/"插件 (2)"）跑新旧断言 | `02-cmd-comma.js` 里对 CJK 标签用了 `\b`；`pass` 只要求 `railPages.length > 0` | `d00c7ba` | 红：旧断言在 `["对话","上下文","源代码管理","智能体 (2)","插件 (2)"]` 上仍返回 `true`（退出不了）；绿：新断言在同一输入上返回 `false`，在归档的真实标签上返回 `true` | **FIXED**（打包应用需重跑，见 §6） |
| S2R-IR-F02 | P2 | 模型与提供商面板：为某个 Provider 打开编辑表单（有草稿），同时用同页的"API Key"区块保存一个字面量密钥，然后保存那个表单 | 表单草稿里仍是打开时的环境变量名；保存把 `{env:VAR}` 写回配置文件，**覆盖 API Key 区块刚刚写入的 `{secret:…}` 引用**——界面没有任何提示。Provider 从此指向一个可能未设置的环境变量（`[INFERENCE]` 本地密钥仍留在 credentials 文件里，只是不再被配置文件引用）。同一页面同时出现两个 API Key 控件，也与代码自己的两处注释（"view mode only"、`reloadCatalog` 的"No draft is in flight: the section is only rendered while no provider edit is open"）矛盾 | 临时复现用例（未提交，见 §4 命令 4）：目录 `deepseek` 的 `apiKey={env:DEEPSEEK_API_KEY}`，打开编辑表单并改显示名（形成草稿）→ 区块里输入字面量密钥并保存 → 面板重新读取，高级 JSON 里已是 `{secret:provider.global.deepseek.a1}` → 点表单的 Save → 送出的 `catalog.providers.deepseek.settings.apiKey` 是 `"{env:DEEPSEEK_API_KEY}"` | `ProviderCatalogList` 把 `ProviderCredentialSection` 渲染在与 Provider 表单同一个分支里；`commitProvider` 用 `envReference(draft.apiKey) ?? draft.secretRef` 写回，而草稿的 `apiKey` / `secretRef` 是打开表单时读到的 | `88d1870` | 红：新回归用例在旧代码上失败（`Received: <input aria-label="API key" … value="${DEEPSEEK_API_KEY}">` 在表单打开时仍在）；临时复现用例在旧代码上**通过**（它断言的是那个错误的写回值）。绿：修复后新用例通过，临时复现用例再也找不到区块（窗口不存在了） | **FIXED** |
| S2R-IR-F03 | P3 | 设置搜索里搜一个"整页"条目（如 `provider` → "模型与提供商"） | 结果的路径行写"设置"（`Settings`）而不是它所在的分页，而 `DESIGN.md` §7.7 要求"每条结果写出所在分页"；同一列表里带锚点的结果写的是分页名，因此不一致 | 见 §4 命令 3：`expected 'Settings · Applies to the next run' to contain 'Models & providers'` | `SettingsSearchResults` 的 `entry.anchor ? paneTitle(entry) : labels.settings` 分支——每个条目都有分页，这个分支没有必要 | `9303344` | 红：新增用例在旧代码上失败（报文见上）；绿：修复后 12 / 12 通过 | **FIXED** |
| S2R-IR-F04 | P3 | 设置搜索框输入一个没有任何结果的查询 | `role="combobox"` 的 `aria-controls` 仍指向一个不存在的列表 id，`aria-expanded` 仍是 `true`（"展开"的东西不存在），与 APG combobox 语义不符 | 见 §4 命令 3（第二个用例） | `aria-expanded={showing}` / `aria-controls={listId}` 没有跟随"是否真的有列表" | `9303344` | 红：旧代码上 `aria-controls` 仍在、`aria-expanded="true"`；绿：修复后两者都正确 | **FIXED** |

### 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 为什么不动 |
|---|---|---|---|
| S2R-IR-O01 | P3 | 并发数与 Provider 的保存带的是**当前已读入文件**的摘要，而不是"开始编辑时读到的"摘要。如果在草稿待保存期间应用内发生过一次重新读取（保存密钥、信任工作区、别处成功保存等），磁盘上更早的外部修改会被当作基线、随后的保存直接覆盖，不会出现 §7.3 的冲突提示。高级 JSON 草稿自带 `digest`（`advancedStale` 就在检测这件事），说明机制本身存在 | 这会把"草稿按哪个版本判冲突"从现有文档的"沿用 Core 判冲突"改成新的保存语义（会话级草稿快照），属于设计决策；需要 Owner / 设计负责人裁决，不能由审核者单方面改 |
| S2R-IR-O02 | P3 | `useSettingsReveal` 只等 12 帧（约 200 ms）等锚点出现，等不到就改成把焦点放到分页标题。今天所有带锚点的条目（通用 3 项、快捷键行）都是同步渲染的，所以没有现象；将来若某个分页的条目依赖一次 Core 往返，定位高亮会静默丢失 | 目前不可复现为缺陷 |
| S2R-IR-O03 | P3 | 并发数是全局值，但它的草稿按"项目 + 编辑器"存（`DESIGN.md` §7.3 的明文规定）。在项目 A 里改了并发数、切到项目 B：B 的设置看不到草稿，切回 A 才在。 | BY-DESIGN（文档明确），不作为缺陷 |

## 3. 契约逐项核对

| 契约 | 结论 | 证据 |
|---|---|---|
| `DESIGN.md` §7.3 `DraftStore`：干净编辑器显示 Core 当前值；有修改时跨分页 / 卸载 / 关闭 / 宿主移动都在；一份草稿只关于一个目标；按项目分键 | 符合 | `draft-store.ts`（`useDraft` 的 `caughtUp` 在绘制前清空已追平的草稿；`useSwitchGuard` 就地询问；`entries` 键为 `project\u0000editor`）。单测：`ConcurrencySection.test.tsx`（跨卸载、跨项目）、`SettingsSheet.test.tsx`（跨分页 / 关闭） |
| §7.3 密钥不进草稿 | 符合 | `ProviderDraft.apiKey` 只放环境变量名，字面量停在 `ProviderForm` 的 `rawKey` 本地状态；`ProviderCredentialSection` 的密钥只存在于输入框状态、随保存调用离开。断言：`ProviderCredentialSection.test.tsx` 的 `expectKeyInNoDraft()`、`ProviderSettingsPanel.test.tsx` 的 `NEVER-PRINT` 检查 |
| §7.4 一个保存条、状态 / 校验 / 生效说明、恢复默认 / 放弃 / 保存、表单式"取消" | 符合 | `DraftBar.tsx`（`role="status"`、保存后 4 s 生效说明、`role="alert"` 询问、失败不动草稿）。八处编辑器都接它 |
| §7.5 未保存标记三处一致、圆点是中性色、钉住时取代图钉 | 符合 | `SettingsNav`（圆点 `role="img"` + `aria-label` + `title`）、`tabViews` 的 `unsaved` + `TabStrip`、`EditorTabs`（IDE）。`grep draft-mark` 的 CSS 用 `--fg-2` |
| §7.6 信息架构、活动栏只留工作入口、"管理智能体…"、旧 Tab 恢复为设置 Tab、首页字号 | 符合（旧 Tab 的断言见 F01） | `SettingsNav` 三组；`Rail.tsx` 无配置页；`Composer`+`MenuPicker` 的 `footer`；`route-tabs.retiredPageTarget` + `reducer.retarget` + `useWorkbenchRoute` 载入时派发；`cde37e6` 用 `--text-xl` |
| §7.7 注册表、搜索位置与 `⌘F`、排序、中英 / 全半角 / 多词、上下键与回车、IME、`Esc` 两级、作用域标签 | 除 F03/F04 外符合 | `settings-registry.ts`（`normalizeQuery` NFKC、`score`/`slack`/逐词命中）、`SettingsSearch.tsx`（`isComposing` / `keyCode 229`、`aria-activedescendant`）、`useWorkspaceCommands` 的 `settingsVisible` + `focusSettingsSearch` 跳过 `[hidden]`。`settings-registry.test.ts` 逐项按标题和关键词、排序与归一化；`SettingsSheet.test.tsx` 组字期间不打开 |
| §7.8 生效时机（无"需要重启"） | 符合 | 保存条的 `effect` 文案按项传入（`effectNextRun` / `effectMcpStopped` / `effectMcpNextStart`） |
| §7.10 验收清单 | 除 F01（探针断言）外符合 | 单测与本次 Playwright 运行（§4） |

## 4. 实际运行的命令与结果

1. `cd frontend && npx tsc --noEmit` — 在 `b45f6d1` 与修复后都 **exit 0**。
2. `cd frontend && npx vitest run` — `b45f6d1`：**109 个文件 / 763 个测试通过**；修复后（本报告 HEAD）：**109 / 766**（多出 3 个回归用例：F02 一个、F03/F04 两个）。
3. `cd frontend && npx vitest run src/components/settings/SettingsSheet.test.tsx` — 修复前 F03/F04 两个新用例红：
   ```
   FAIL › names each result's pane, whole-pane results included
   AssertionError: expected 'Settings · Applies to the next run' to contain 'Models & providers'
   FAIL › does not claim a list with aria-controls when nothing is listed
   Tests  2 failed | 10 passed (12)
   ```
   修复后 **12 / 12 通过**。
4. F02 的红：`npx vitest run src/components/provider/ProviderSettingsPanel.test.tsx -t "API key section"` 在旧代码上失败（报文见上表）；临时复现用例 `src/components/provider/__review-repro.test.tsx`（**运行后已删除，从未提交**）在旧代码上通过，它断言 `saveProviderCatalogScope` 收到的 `apiKey === "{env:DEEPSEEK_API_KEY}"`，并在同一用例里先断言重新读取后的高级 JSON 含 `{secret:provider.global.deepseek.a1}`。修复后 `npx vitest run src/components/provider/` — 3 个文件 / 22 个用例通过（临时用例已删除，故只剩正式用例）。
5. F01 的红 / 绿（不运行打包应用，直接对断言做确定性比较）：
   ```
   node -e '…旧 / 新断言…'
   saved run, old: true new: true
   rail with 智能体+插件, old: true new: false
   english rail with Agents, old: false new: false
   ```
   第一行是归档运行的真实标签（有效界面，两者都通过）；第二行是回归情形（活动栏回退），旧断言仍 `true`（无法失败），新断言 `false`（能失败）。
6. `node` 对我改后的 `02-cmd-comma.js` 里的 `RETIRED_RAIL` 逐标签核对：`对话 / 上下文 / 源代码管理` → `false`；`智能体 / 智能体 (2) / 插件 / Agents / Agents (3) / Plugins` → `true`。场景脚本本身用 `vm.SourceTextModule` 解析：所有 22 个脚本只报"Illegal return statement"（runner 把它们包在函数里执行，属预期），没有其它语法问题。
7. `npx playwright test -c frontend/playwright.review.config.ts`（临时配置：`baseURL=http://127.0.0.1:34125`，`webServer = npx vite --port 34125 --strictPort`，`/visual.html`，`reuseExistingServer:false`；运行完已删除、未提交）— `b45f6d1` 的树：**193 / 193 通过（3.6 m）**；三个修复之后：**193 / 193 通过（3.5 m）**。其中与本切片直接相关的：settings tab 的 17 个用例（含"unsaved concurrency edit survives a pane switch, ⌘W and reopening, and the IDE host"、"unsaved provider form survives …"、"Manage agents…"、560/820/1180/1440 两主题），provider pane 的四个用例（协议、单密钥框、不泄漏、宽度）。
8. `git show c88501f^:frontend/src/components/provider/provider-copy.ts | grep -c "\[OI\]"` → **4**；当前文件 → **0**；`openaiCompatible` 在 `en` / `zh-CN` 两份文案里都是 `"OpenAI Compatible"`（`provider-copy.ts:54`、`139`）。
9. 归档运行（只读，不是本次运行）：`docs/desktop-2.0/verification/runs/2026-11-27T01-51-20Z-m1-s2r/report.json` 的 `02` 步：`railPages: ["对话","上下文","源代码管理"]`、`retired: []`。
10. 没有改 Go 文件，因此没有跑 `go build/vet/test`（本范围内没有 Go 改动）。

## 5. `REVIEW_LEDGER` 行 M1-L10 / M1-L11 的独立验证

| 行 | 结论 | 我的证据 | 我没有做的 |
|---|---|---|---|
| `M1-L10`（草稿跨分页 / 卸载 / 关 Tab / Agents↔IDE 都在） | **VERIFIED** | 单测：`ConcurrencySection` 的"keeps an unsaved edit across an unmount until Core's value catches up"、"keeps one project's edit out of another project's settings"；`SettingsSheet` 的"keeps an unsaved edit across pane switches and closing the sheet"。我在 34125 端口自己跑的两个 Playwright 用例（分页切换 → 真实 `⌘W` → 重新打开 → `⌃⌘2` 进 IDE → 保存后标记全消；Provider 表单草稿跨分页、关 Tab、重开、Cancel）全部通过。旧实现的根因（`GeneralPane` 在非当前分页卸载、草稿只在组件状态）在 `draft-store.ts` 里已被外置状态取代 | 打包应用探针（`m1-s2r/12–17`、`19–22`）是实现者跑的；我只读了它的报告与场景 |
| `M1-L11`（协议名"OpenAI Compatible"） | **VERIFIED** | 中英两份文案都是 `"OpenAI Compatible"`；`c88501f^` 里 `[OI]` 出现 4 次、现在 0 次；`ProviderSettingsPanel.test.tsx` 按新名称断言单选组；包 ID `openai-compatible` 未改（无需迁移） | 快照 `2026-11-27T01-51-20Z-m1-s2r/21-model-reopened.png` 的目视由实现者完成 |

两者的**独立**状态至此为 VERIFIED；`IMPLEMENTATION.md` §8 的其余声明我抽查后与实际一致（Vitest 数、Playwright 用例名、删掉的 `PluginsPage`、探针步骤数），例外是"旧的智能体 / 插件 Tab 恢复为设置 Tab"在**打包应用**里的断言（F01），以及 MCP / 技能 / 工具权限仍是后写覆盖这一条已经由文档自己写明。

## 6. 需要主实现者在打包应用里做的事（PROBE_REQUIRED）

1. 用新的探针包重跑 `m1-s2r`（至少步骤 02）：修复后的 `02-cmd-comma.js` 需要一次真实运行才能重新确立 `ACCEPTANCE.md` §3.5 里 `RC-DEL-03` "活动栏没有配置型入口"的 PASS。场景脚本改动只在断言上（`railPages.length === 3` + 无 `\b` 的名字检查），预期在同样环境下仍通过。
2. 复核 `ACCEPTANCE.md` §3.5 的 `RC-DEL-03` 表格行：它引用 `m1-s2r/02` 作为 PASS 依据，而该依据在 `b45f6d1` 的探针包里是空断言（F01）。修完后建议在该行写明"断言语义已加强（`S2R-IR-F01`）"。
3. 我改动的两处 UI 行为在打包应用里值得一次目视（本轮 Playwright 已覆盖 Chromium）：
   - 模型与提供商：点"编辑"后**不再**出现下方"API Key"区块（只有表单自己的"API Key 环境变量"字段）；取消后区块回来。
   - 设置搜索：整页结果（如 `provider`）的路径行现在写"模型与提供商"而不是"设置"。
4. 仍然属于 OWNER_CHECK 的两项（`ACCEPTANCE.md` §4 第 9、10 条）不由我代替：中文输入法在设置搜索框里组字、VoiceOver 朗读未保存标记与作用域标签。

## 7. 结论

**PASS WITH FIXES**。S2-R 的草稿生命周期（`DraftStore` / 保存条 / 未保存标记）、注册表与搜索、活动栏与路由迁移在代码与自动化测试层面成立，`M1-L10` 与 `M1-L11` 在独立验证下 **VERIFIED**。发现并修复了 1 个 P2（`S2R-IR-F01` 探针断言在中文界面下无法失败）与 1 个 P2（`S2R-IR-F02` API Key 区块与 Provider 草稿同时存在时会把刚保存的密钥引用写回成旧的环境变量名），以及 2 个 P3（搜索结果路径文案、搜索框的 `aria-controls` / `aria-expanded`）。三个 P3 观察项（`O01`–`O03`）按理由保留，其中 `O01` 需要设计决策。

`b45f6d1` 之后的本分支提交（按顺序）：

1. `88d1870` `fix(settings): the API key section is view mode only, so a provider draft cannot write its stale env name back over a key saved beside it (S2R-IR-F02)`
2. `d00c7ba` `fix(probe): the rail check names the Chinese pages too and counts the pages of work, so it can fail (S2R-IR-F01)`
3. `9303344` `fix(settings): a search result names the pane it lives in, whole-pane results too; the combobox no longer points aria-controls at a list that is not there (S2R-IR-F03, S2R-IR-F04)`
4. 本报告所在的文档提交
