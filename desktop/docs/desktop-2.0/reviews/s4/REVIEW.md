# S4 命令面板提供者、`F6`、重置布局、All Tabs 过滤与关闭锁宽 — 独立审核报告

> 审核者：`S4IndependentReview`（没有参与 S4 的实现，也没有参与 S2-R 的修复）。运行时报告的模型：`local-anthropic/combo/claude-opus-5-5`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-s4`，分支 `review/desktop-2.0-s4`，起始 `8ca750d`。
> 本报告所在的提交是本分支 HEAD；两个修复提交按顺序排在 `8ca750d` 之后。

## 1. 范围

**任务 A：S4 独立审核**（区间 `5a6710c..18d1072`，均在本分支上）：

- `788ec9e` All Tabs 过滤（`AllTabsPopover.tsx`）、关闭时锁宽（`useCloseWidthLock.ts`）、`TabStrip.tsx`、`tabs.css`、共用的 `lib/search-text.ts`
- `735826a` 转到文件并入命令面板（`CommandPalette.tsx`，删除 `QuickOpen.tsx`）、前缀 `>` / `/`、设置项与最近使用（`settings-reveal-request.ts`、`SettingsView.tsx`）；`F6` / `⇧F6`（`app/focus-regions.ts`、`data-region` 标记、`default-keybindings.ts`）；重置布局（`useWorkspaceCommands.ts`、`AppShell.tsx`、`layout-preference.ts`、`native-menu.ts`、`bridge.ts`、`menu.go`、`menu_test.go`）
- `d4ed883` Playwright `visual-tests/shell-s4.spec.ts`、探针场景 `scripts/ui-probe/scenarios/m1-s4/`（只读断言，不运行）
- `18d1072` `module-1-shell/DESIGN.md` §8

**任务 B：复核 S2-R 审核的四个修复**（另一位审核者 `S2RIndependentReview` 所写，我没有参与）：`aec15dc`（`S2R-IR-F02`）、`ea3ee55`（`S2R-IR-F01`）、`b317c57`（`S2R-IR-F03`、`S2R-IR-F04`），以及实现者在 `8ca750d` 加的探针步骤 `m1-s2r/23`、`24`。

对照的契约：`module-1-shell/DESIGN.md` §8.1–8.8、§7（S2-R）；`module-1-shell/IMPLEMENTATION.md` §9；`module-1-shell/ACCEPTANCE.md` §3.5、§3.6；`LC_DESKTOP_ACCEPTANCE_CRITERIA.md` `AC-N-05`、`AC-N-07`、`AC-X-02`、`AC-G-*`；`DESIGN_DECISIONS.md` `RC-ENH-01`、`RC-KEEP-03`（键位表与终端白名单）、`RC-NEW-06`；`reviews/s2r/REVIEW.md`。

没有修改：Core（`go.mod` 的 `v0.1.4` 未动）、主实现工作树 `wt/desktop-2.0-workbench`、其它工作树、`REVIEW_LEDGER.md` 与其它文档。没有推送、合并或打标签。没有运行打包应用探针（按指示）。Playwright 只用 34145 端口（临时配置，见 §5）。

## 2. 发现

| ID | 严重度 | 触发 | 影响 | 复现 | 根因 | 修复提交 | 红 / 绿证据 | 状态 |
|---|---|---|---|---|---|---|---|---|
| S4-IR-F01 | P2 | Tab 溢出时打开 All Tabs，用 `↓` 移到某一行；在按 `↩` 之前 Tab 条的上层组件重新渲染一次（任何一次 `WorkspaceChrome` 渲染都会：运行中的对话每收到一条 Core 事件、运行状态变化、会话列表刷新） | 键盘光标被打回第一行，`↩` 激活的是**第一个**（或过滤后的第一个）Tab，而不是用户选中的那一个；`aria-activedescendant` 也跟着跳回。有对话在运行时（正是 Tab 多、需要 All Tabs 的时候）几乎必然发生 | `TabStrip.test.tsx` 新用例 "keeps the arrowed-to row when the owner re-renders with the same tabs, so Enter opens that tab"：打开列表、`↓↓` 到 "Source Control"，用**内容相同的新数组** `rerender` 一次，再 `↩` | `WorkspaceTabs` 每次渲染都用 `tabViews(...).map(...)` 新建 Tab 数组；`AllTabsPopover` 的 `shown = useMemo(…, [query, tabs])` 因而每次都是新数组，又把它作为 `useListCursor` 的列表身份传入，`useListCursor` 见到新身份就把光标归零。命令面板为同一问题专门做了 `listIdentity`（注释"the parent re-rendering does not"），All Tabs 没有 | `1d69027`：列表身份改为可见行的 id 串（`shown.map(id).join("\n")`），字符串按值比较；过滤结果真正变化时仍从第一行开始 | 红（修复前的树 + 新用例）：`Expected element to have text content: Source Control / Received: New thread`（`TabStrip.test.tsx:311`，`rerender` 之前的同一断言在第 309 行通过）。绿：`TabStrip.test.tsx` 31 / 31 | **FIXED** |
| S4-IR-F02 | P3 | 命令面板（`⌘K`）里输入没有前缀的查询，匹配的命令超过 8 个（短查询的常态：按真实的命令表统计，有项目、Agents 在前时 `s` 命中 14 个、`t` 18 个、`e` 24 个、`i` 14 个） | 第 9 个及以后的命令不出现、也无法滚动到达，只能继续输入或改用 `>`。DESIGN §8.2 的表明确区分："命令"是**全部匹配项**，"会话""设置"才是至多 8；S4 之前的面板也列出全部匹配的命令（`788ec9e^` 的 `CommandPalette.tsx` 没有截断） | `CommandPalette.test.tsx` 新用例 "a query with no prefix lists every matching command, not the first eight"：12 个都含 "toggle" 的命令，输入 `toggle` | `sections` 的混合分支对命令也用了 `ranked.slice(0, SECTION_MAX)` | `06fbf7a`：命令分区不截断，`SECTION_MAX` 只用于会话与设置（注释同步） | 红：`expected [ <button …>, …(7) ] to have a length of 12 but got 8`。绿：`CommandPalette.test.tsx` 12 / 12 | **FIXED** |

两条都是在修复前的树上先加用例跑红、再改代码跑绿；每条一个提交，用例与修复在同一提交里。

### 观察项（未作为缺陷修复）

| ID | 严重度 | 内容 | 为什么不动 |
|---|---|---|---|
| S4-IR-O01 | P3 | 转到文件：新的查询已发出、回复未到时，列表仍显示**上一次**（已被取代的）请求的结果，这时按 `↩` 打开的是旧结果里的行（例如先输入 `foo` 得到结果，再快速改成 `bar` 并立即回车）。乱序到达的旧回复确实永远不会渲染（`latest` 计数，`CommandPalette.test.tsx` "only the answer to the latest query"），`AC-N-07` 的"只呈现最新一次请求的结果"在这个意义上成立 | 不是本补丁引入：`useFileSearch` 与 `788ec9e^` 的 `QuickOpen.tsx` 逐行相同，DESIGN §8.2 写明"原 §6.10 不变"。要不要在等待期间清空或禁用回车是交互决定，留给设计负责人 |
| S4-IR-O02 | P3 | 输入法组字期间按 `Esc`（取消组字）会直接关闭命令面板、丢掉查询：`useFocusTrap` 的 `Esc` 不看 `isComposing` / `keyCode 229`。All Tabs 的过滤框自己判断了组字，没有这个问题 | 焦点陷阱是 `0dd0bd7` 起就有的共用件，S4 没有改它；DESIGN §8.2 对组字只要求"`↩` 不执行"（已满足）。修它会影响所有对话框，应单独立项并由 Owner 用真实输入法验证（`ACCEPTANCE.md` §4 的 OWNER_CHECK） |
| S4-IR-O03 | P3 | All Tabs 弹出层（非模态 `role="dialog"`）打开时按 `F6`，焦点离开弹出层去主区，弹出层留在屏幕上，要再点一下外面才关闭。DESIGN §8.3 "覆盖层（对话框、抽屉、面板）打开时不循环"里的"面板"是否包括弹出层没有写清；`modalOpen()` 只算 `aria-modal` 的对话框 | 契约有歧义，不能证明是缺陷；需要设计负责人决定弹出层算不算覆盖层（若算，`run()` 的阻挡条件加上打开的 `.popover` 即可） |
| S4-IR-O04 | — | `>` 且未输入文字时，"最近使用"分区仍在"命令"之上；DESIGN §8.2 的表对 `>` 写"只有命令" | 最近使用的条目本身就是命令（只存命令 ID），与 VS Code 的 `>` 一致；不是缺陷 |
| S4-IR-O05 | — | All Tabs 的列表 id（`all-tabs-list`）与选项 id（`all-tabs-<tabId>`）是文档级常量，而 Tab 条有两处（Agents 标题行、IDE 的 Agent 面板） | 同一时刻只能有一个弹出层：在别处按下会关闭它，键盘 `Tab` / `Esc` 也会先关闭它，所以不会同时出现重复 id；不是缺陷 |
| S4-IR-O06 | — | `F6` 回到某区域时恢复"上次获得焦点的元素"，即使它此时是漫游 tabindex 里的 `-1`（例如标题行里已不是活动 Tab 的那个 Tab） | 与 DESIGN §8.3（"仍在、可见、可聚焦时"）和 VS Code 的行为一致：`tabIndex=-1` 的元素可以被程序聚焦；不是缺陷 |

## 3. 契约逐项核对

| 契约 | 结论 | 证据 |
|---|---|---|
| §8.2 入口：`⌘K` / `⇧⌘P` / 菜单"命令面板"搜命令、会话、设置；`⌘P` / IDE 标题行 / 菜单"转到文件…"搜文件；入口不预填前缀；`⌘P` 之上 `⌘K` 转为命令面板 | 符合 | `WorkspaceLayers.tsx`（同一个 `CommandPalette`，`key`/`entry` 由入口决定）；`useWorkspaceCommands.ts` `workbench.palette.commands` 先关转到文件；`default-keybindings.ts` `mod+k`、`shift+mod+p`、`mod+p`；`menu.go` 的两项。焦点交接：转为命令面板时旧覆盖层卸载的清理先把焦点还给原处，新覆盖层再记下它（React 先跑卸载清理再跑挂载副作用），`Esc` 仍回到原处 |
| §8.2 前缀与提供者顺序：无前缀空输入 = 最近使用（≤5）+ 命令；有文字 = 命令、会话（≤8）、设置（≤8）；`>` 只命令；`/` 文件（≤50） | 除 F02 外符合 | `CommandPalette.tsx` `sections`；`RECENT_MAX = 5`、`FILES_SHOWN = 50`；F02 修复后命令不截断 |
| §8.2 命令匹配：两种语言的标题、`normalizeQuery`、开头匹配优先，其余保持列表顺序 | 符合 | `useWorkspaceCommands.ts` 的 `action()` 用所有 locale 生成 `titles`；`matchRank` + 稳定排序；`CommandPalette.test.tsx`"finds a command by its title in the other language" |
| §8.2 / `AC-N-07` 文件搜索只用最新一次请求的结果；120ms 防抖；切换前缀使旧请求作废 | 符合（等待期间显示上一次结果见 O01） | `useFileSearch`：每次依赖变化 `++latest`，回复与当前计数不同即丢弃；前缀改成 `>` 时 `pattern` 变空，同样递增计数。Vitest "Go to File shows only the answer to the latest query" |
| §8.2 键盘、组字、焦点：`↑/↓`、`↩`（组字时不执行）、`Esc` 还焦点；`data-autofocus` 而非 `autoFocus` | 符合（组字中的 `Esc` 见 O02） | `onKeyDown` 判断 `isComposing` / `229`；`useFocusTrap` 记下打开前的焦点；Vitest "Escape gives the focus back"；指针只在真实移动时改光标（`useListCursor`） |
| §8.2 ARIA：combobox / listbox / activedescendant | 符合 | `role="combobox"`、`aria-expanded` 与 `aria-controls` 只在有列表时（与 S2R-IR-F04 同一规则）、`aria-activedescendant="palette-<n>"`、分组 `role="group"`、提示 `aria-describedby`、文件搜索中 `aria-busy` |
| §8.2 设置项：打开分页并定位该项，与设置搜索相同 | 符合 | `requestSettingsReveal` + `SettingsView` 只让屏幕上的视图接收（`getClientRects()`），1 秒过期；Playwright "a setting row opens Settings on its pane and puts the focus on it" 通过 |
| §8.3 `F6` 顺序、只算屏幕上的区域、首尾相接、焦点不在区域时去主区、回到上次的元素 | 符合 | `AppShell.tsx` 的 `data-region` 依 DOM 顺序为 titlebar → rail → sidebar → main → panel → auxiliary；`shown()` 跳过 `[hidden]`、`[inert]`、`[aria-hidden="true"]` 与零尺寸；右侧栏里背后工作区的 Inspector 是 `inert`，不会被选为入口；`focus-regions.test.ts`；Playwright "F6 and ⇧F6 move through the regions on screen" |
| §8.3 终端里 `F6` 不交给 Shell；组字期间不处理；覆盖层打开时不循环 | 符合（代码层面；打包应用未验证） | 键位行 `inTerminal: true`；`useKeybindings` 在**捕获阶段**处理并在已处理时 `preventDefault` + `stopPropagation`，xterm 的 textarea 收不到；`eventChord` 对组字返回 `null`；`run()` 在 `modalOpen()` 时只放行面板与设置 |
| §8.4 重置布局：只动前台工作区的几何（侧栏展开 264、右栏 320 / 420、面板 280）；不改 Tab、编辑器、终端、开关状态；菜单无快捷键 | 符合 | `AppShell` 的 `resetLayout` 用 `defaultLayoutPreference(spec.bounds)` 交给前台工作区的 `onLayoutChange`；IDE 的 `spec.bounds` 是 `AGENT_PANEL_WIDTH`（`WorkspaceChrome.tsx:127`）；`LayoutPreference` 只含几何，开关状态不在其中；`menu.go` `AddText(l.resetLayout, nil, …)` → `native-menu.ts` `reset-layout` → `workbench.view.resetLayout`；`menu_test.go` 期望 `{"Reset Layout", "", "reset-layout"}`；Vitest（`useWorkspaceCommands.test.tsx`）只断言命令调用了前台外壳的 `resetLayout`、没有外壳时返回 `false`——"另一个工作区不变"由 `AppShell` 只持有前台工作区的 `layout` / `onLayoutChange` 保证，我读代码核对，没有专门的单测；Playwright "puts the panes back to their defaults and leaves what is open open" 通过 |
| §8.5 All Tabs：过滤框聚焦（定位后）、子串 + 规范化、`↑/↓`、`↩` 激活并聚焦该 Tab、`Esc` 还给按钮、组字不处理、无匹配提示 | 除 F01 外符合 | `AllTabsPopover.tsx`；按钮的 `onClick` 记下按钮（WebKit 点击不聚焦按钮）；`TabStrip` 的 `focusActive` 在下一次渲染后聚焦活动 Tab |
| §8.6 锁宽：只在指针关闭（`×`、中键）时；左侧保持实际宽度，右侧取被关闭者的宽度；滚动中的条补末尾空白；释放 = 指针离开 Tab 条 / 窗口尺寸变化 / 开始拖动 / Tab 增加；离开时 160ms 过渡、其余与减少动态效果时直接到位；计时器清理 | 符合 | `useCloseWidthLock.ts`：`lockFor` 先读后写；`release(animate)` 读两次布局后交给 CSS 过渡，`settle` 由计时器（`transitionDuration` + 50ms）收尾，卸载时清除；`.tabstrip` 的 `onPointerLeave` 覆盖列表、"＋"与"所有标签页"；`resize`、`draggingId`、`tabCount` 增加都 `release(false)`；键盘 `Delete`、菜单关闭走 `onClose`，不锁。Vitest 与 Playwright（1440 连续三次、820 滚到两端）通过 |
| `RC-KEEP-03` 键位表无冲突 | 符合 | `f6`、`shift+f6` 新增，无同上下文重复（`default-keybindings.test.ts` "has no two rows with the same key and when" 在 Vitest 全量中通过） |
| Go：原生菜单 | 符合 | `go build ./...`、`go vet ./...`、`go test -count=1 ./...` 全部通过（§5） |

## 4. 任务 B：S2-R 审核修复的复核

方法：在临时的分离工作树 `/tmp/s4rv-red`（`git worktree add --detach`，`node_modules` 以符号链接指向本工作树自己的依赖，结束时已 `git worktree remove`）里，把**只有**回归用例的那部分 diff（`git diff <fix>^ <fix> -- <test file>`）应用到修复的父提交上跑红；再在 `8ca750d`（本分支起点，含修复）上跑绿。探针 23 / 24 不能运行打包应用，我把它们的判定原样搬进临时 Vitest 用例（同样的选择器、同样的正则、同样的 `pass` 表达式；只是没有 `.settings-page` 前缀，因为单测里没有设置 Tab 宿主），在修复前后各跑一次，用来回答"它们能不能失败"。临时用例从未进入本分支。

| 项 | 结论 | 红（父提交） | 绿（`8ca750d`） |
|---|---|---|---|
| `S2R-IR-F02`（`aec15dc`，父 `b45f6d1`）API Key 区块只在查看模式 | **VERIFIED** | `ProviderSettingsPanel.test.tsx` "shows the API key section only while the provider form is closed"：`AssertionError: expected <input class="input mono" …(7)></input> to be null`，收到的是区块的 `aria-label="API key"` 输入框（值 `${DEEPSEEK_API_KEY}`）；`1 failed / 11 passed (12)` | 该用例通过；两个文件 24 / 24；本分支 HEAD 的全量 Vitest 也包含它 |
| `S2R-IR-F01`（`ea3ee55`，父 `aec15dc`）探针 `m1-s2r/02` 的活动栏断言 | **VERIFIED** | 不能运行应用，做确定性比较（两条正则与 `pass` 条件与 `git show ea3ee55^:` / HEAD 中的文件逐字一致）：归档运行 `2026-11-27T03-27-12Z-m1-s2r` 步骤 02 的 `railPages = ["对话","上下文","源代码管理"]` → 旧 `true`、新 `true`；回归 `[…,"智能体 (2)","插件 (2)"]` → **旧 `true`**、新 `false`；`[…,"智能体"]` → 旧 `true`、新 `false`；多出任意第四页 `[…,"首页"]` → 旧 `true`、新 `false`；英文回归 `[…,"Agents (3)"]` → 旧 `false`、新 `false`；英文正常 → 两者 `true` | 新断言在真实标签上通过、在三种回归上都失败，能够失败；归档报告该步 `pass: true`、`retired: []`（探针包 `18d1072`，已含该修复） |
| `S2R-IR-F03`（`b317c57`，父 `ea3ee55`）整页结果写出所在分页 | **VERIFIED** | `SettingsSheet.test.tsx` "names each result's pane, whole-pane results included"：`expected 'Settings · Applies to the next run' to contain 'Models & providers'` | 通过 |
| `S2R-IR-F04`（`b317c57`，父 `ea3ee55`）无结果时不声明 `aria-controls` / `aria-expanded` | **VERIFIED** | 同文件 "does not claim a list with aria-controls when nothing is listed"：`expect(element).toHaveAttribute("aria-expanded", "false")` 失败；两个新用例 `2 failed / 10 passed (12)` | 通过 |
| 探针 `m1-s2r/23-edit-hides-key.js` 能否失败 | **能** | 它的判定在 `b45f6d1` 上：`{"before":1,"editing":1,"pass":false}`（区块在表单打开时仍在） | `{"before":1,"editing":0,"pass":true}`；归档运行该步同为 `before 1 / editing 0 / pass true`。`.provider-credential`（`ProviderCredentialSection.tsx:158`）、`.provider-form`（`ProviderForms.tsx:71`）与按钮的 `aria-label` 在两边都存在，所以失败来自行为而不是选择器缺失 |
| 探针 `m1-s2r/24-pane-result.js` 能否失败 | **能** | 它的判定在 `ea3ee55` 上：结果 `{"title":"Models & providers","path":"Settings · Applies to the next run"}`，`pass:false` | `path: "Models & providers · Applies to the next run"`，`pass:true`；归档运行为中文 `模型与提供商 · 下次运行生效`，`pass:true`。前半段"取消后区块回来"以 `probe.wait` 实现，回不来时超时失败 |

## 5. 实际运行的命令与结果

1. `cd frontend && npm ci` — 成功（npm 提示 `esbuild`、`fsevents` 的安装脚本未在 allowScripts 中；Vite、Vitest、Playwright 均正常运行）。没有使用主实现工作树的 `node_modules`。
2. 起点 `8ca750d`：`npx tsc --noEmit` **exit 0**；`npx vitest run` **110 个文件 / 783 个测试通过**；`go build ./...`、`go vet ./...` 通过；`go test -count=1 ./...` — `LumenCortex-Desktop` ok、`internal/backend` ok。
3. 起点 `8ca750d`：`npx playwright test -c playwright.review.config.ts`（临时配置：`baseURL http://127.0.0.1:34145`，`webServer: npx vite --port 34145 --strictPort`，`url …/visual.html`，`reuseExistingServer: false`，其余与 `playwright.config.ts` 相同；未提交，结束时已删除）— **204 / 204 通过（3.4 m）**，含 `shell-s4.spec.ts` 11 个。
4. F01 红：在 `8ca750d` 的树上只加新用例，`npx vitest run src/workbench/tabs/TabStrip.test.tsx -t "arrowed-to row"` → `1 failed`（报文见 §2）；修复后整个文件 **31 / 31**。
5. F02 红：在 `1d69027` 的树上只加新用例，`npx vitest run src/components/app-shell/CommandPalette.test.tsx -t "not the first eight"` → `1 failed`（`got 8`）；修复后整个文件 **12 / 12**。
6. F02 的触发统计：临时 Vitest（只在 `/tmp/s4rv-red`）按 `useWorkspaceCommands.ts` 的命令表（有项目、Agents 在前、有对话）用 `matchRank` 统计：`ide` 7、`切换` 5、`设置` 3、`s` 14、`t` 18、`e` 24、`i` 14。
7. 任务 B 的红 / 绿与探针判定：见 §4（`npx vitest run …ProviderSettingsPanel.test.tsx`、`…SettingsSheet.test.tsx`，`--reporter=verbose` 取判定输出；`node` 脚本读取归档 `report.json` 做 F01 比较）。
8. 本报告 HEAD 之前的代码 `06fbf7a`（两个修复之后）：`npx tsc --noEmit` **exit 0**；`npx vitest run` **110 / 785 通过**（多出 F01、F02 两个回归用例）；`go build`、`go vet` 通过，`go test -count=1 ./...` 两个包 ok；Playwright 34145 全量 **204 / 204 通过（3.4 m）**。本报告的提交只增加本文件，代码与 `06fbf7a` 相同。
9. 归档运行（只读，不是本次运行）：`docs/desktop-2.0/verification/runs/2026-11-27T03-27-12Z-m1-s2r/report.json` 步骤 02、23、24（见 §4）。

没有运行：打包应用探针（`scripts/ui-probe/run.mjs`）、`vite build`。

## 6. 需要实现者在打包应用里做的事（PROBE_REQUIRED）

1. **F01**：有对话在运行（探针的假模型端口）时，Tab 溢出、打开 All Tabs，真实 `↓` 移到第二或第三行，等至少一条运行事件到达，再真实 `↩`：激活的应是光标所在的 Tab。修复前这一步会激活第一个 Tab。
2. **F02**：命令面板输入一个字母（如 `s`），"命令"分组的行数应等于匹配数（多于 8），可以 `↓` 到最后一条。
3. 修复只动了 `AllTabsPopover.tsx` 与 `CommandPalette.tsx` 各一行，建议在新的探针包上重跑 `m1-s4`（重点 03–05、10–12）确认没有回归。
4. 实现记录 §9 已列为未验证、我也无法在代码层面替代的：`F6` 从终端里出来（键位与捕获阶段已核对，但 xterm 在 WKWebView 里的真实按键没有跑过）；"指针不动、连续真实点击"的锁宽（`m1-s4/14` 报告 `locked: false`，锁被激活窗口的那次点击解除）；通过点击 AppKit 菜单（而不是执行命令）触发"视图 > 重置布局"；折叠侧栏、拉高面板后的重置与重置后终端输出仍在；输入法组字下的面板与过滤框（含 O02）。

## 7. 结论

**PASS WITH FIXES**。S4 的命令面板合并、前缀与提供者、最新请求优先、`F6` 区域循环、重置布局（含 Go 原生菜单）、All Tabs 过滤与关闭锁宽在代码、Vitest、Playwright 与 Go 测试层面符合 DESIGN §8。发现并修复 1 个 P2（`S4-IR-F01` 上层组件重新渲染把 All Tabs 的键盘光标打回第一行，`↩` 打开错误的 Tab）与 1 个 P3（`S4-IR-F02` 混合搜索把命令截到 8 个，违反 §8.2）。六个观察项按理由保留，其中 `O01`、`O03` 需要设计决定。任务 B：`S2R-IR-F01`–`F04` 四项在独立复核下全部 **VERIFIED**；探针步骤 `m1-s2r/23`、`24` 都能失败。

`8ca750d` 之后的本分支提交（按顺序）：

1. `1d69027` `fix(tabs): All Tabs keeps the arrowed-to row when the strip's owner re-renders with the same tabs, so Enter opens the tab the keyboard is on (S4-IR-F01)`
2. `06fbf7a` `fix(shell): a palette query with no prefix lists every matching command again; only threads and settings stop at eight, as DESIGN 8.2 says (S4-IR-F02)`
3. 本报告所在的文档提交
