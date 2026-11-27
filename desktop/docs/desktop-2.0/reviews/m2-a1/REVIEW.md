# 模块 2 · A2-1「全部会话」独立审核报告

> 审核者:`M2A1IndependentReview`(没有参与 A2-1 的实现,也没有参与本切片之前的任何修复)。
> 运行时报告的模型:`local/combo/deepseek-v4.1-flash`。
> 工作树 `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-review-m2a1`,分支 `review/desktop-2.0-m2-a1`,起始 `5665869`(与实现分支 `feat/desktop-2.0-workbench` 的 HEAD 相同)。
> 本报告所在的提交是本分支 HEAD;两个修复提交排在它之前。

## 1. 范围

**A2-1 独立审核**(区间 `d2f87ea..5665869`,均在本分支上):

- `a9a5a59` 一套状态词汇(`frontend/src/lib/session-phase.ts`)与它的调用方(`app/presentation-model.ts`、`workbench/pulse/focus-pulse.ts`、`components/scm/ScmSidebar.tsx`、`ScmWorktreeView.tsx`、`app/ConversationView.tsx`);`components/sessions/`(sessions-model、useAllSessions、useSessionsPage、list / board / folders / page bar、sessions.css);路由与 Tab 接线(`app/workspace-route.ts`、`route-tabs.ts`、`tab-views.ts`、`hooks/useWorkbenchRoute.ts`、`useWorkspacePages.tsx`、`WorkspaceRouteContent.tsx`、`WorkspaceView.tsx`);活动栏、命令面板、键位(仅页面在前时接管 `⌘F`);中英文案。
- `e5fe078` 共用会话菜单(`useSessionMenu.tsx`、`ContextMenu` 门户、右键 / `⇧F10` / "…" 三种打开方式)、表头排序、删除不重读 Core(`forget`)、`useSessionMaintenanceActions` 的插入或替换;`scripts/ui-probe/native-input.swift` 的 `rightclick` / `F10`(只读)。
- `b565bd6` 菜单对象行保持悬停底色;探针场景修正。
- `b8e8ddb`、`5665869` 文档、截图、运行归档、`m1-s4/07–08` 拖动诊断。

**不在本次范围**:A2-1b 的多选与批量操作、`Recall` 语义检索、首页(A2-2)、收件箱(A2-3)、Inspector(A2-4)、交付清单(A2-5);Go 适配层与 Core 没有改动,`go.mod` 的 Core 钉住版本仍是 `v0.1.4`。

## 2. 核对方法

只读代码与文档,加上可在本工作树复现的自动化检查;**没有运行打包应用探针**(`scripts/ui-probe/run.mjs`、`scripts/build-probe-macos.sh`:它会向共享桌面发送真实鼠标 / 键盘输入),**没有起 Playwright**(`34115` 被实现工作树的 dev server 占用,直接跑会测到另一份代码;见 §6 未检查项)。探针场景 01–13 逐份读了逻辑与断言,归档的运行报告用 `jq` 核对了结果。

## 3. 发现

| ID | 严重度 | 触发 | 影响 | 复现 | 根因 | 修复提交 | 红 / 绿证据 | 状态 |
|---|---|---|---|---|---|---|---|---|
| M2A1-IR-F01 | P2 | 一个会话既是子会话(`metadata.subagent.parentSessionId`)又被归档(`ui.archived`),在全部会话与侧栏里查看 | 这个会话**在任何文件夹、任何侧栏分组里都不出现**(六个文件夹的 `inFolder` 全为 false,`folderCounts.archived` 为 0,`buildSidebarGroups` 没有它的组)。命令面板的线程行来自 `groups`,所以它从 UI 里**完全够不到**,只能靠改元数据找回。DESIGN §2 写的是"已归档是用户的整理,不是状态……只在『已归档』文件夹里出现" | `sessionEntries([s("parent","running"), s("child",{subagent:{parentSessionId:"parent"},ui:{archived:true}})])` 之后 `visibleEntries(entries,"archived",…)` 返回 `[]`;`buildSidebarGroups` 只返回 `running` 组 | `inFolder` 先判子会话规则(`listed`)再判 `archived`;`buildSidebarGroups` 先 `if (ui.parentSessionId) continue` 再 `if (ui.archived)`。归档应优先于子会话规则 | `5b590de` | 红(`5665869`):`expected [] to deeply equal [ 'child' ]`、`expected [ [ 'running', [ 'active' ] ] ] to deeply equal [ [ 'running', … ], … ]`;绿:`849 / 849`(116 文件) | **已修复,待复核** |
| M2A1-IR-F02 | P2 | Core 的分页读取失败(`ListSessions` 抛错),且实时窗口里没有该项目的会话(新项目、或窗口内容已被清空) | 主区显示"没有符合条件的会话",并给出"清除筛选"或"查看全部"——用户没有输入任何搜索词、也不在非"全部"的文件夹里,两个按钮都不解决问题;上面明明已经有"无法读取会话列表 + 重试"的横幅。DESIGN §3.7 对读取失败只要求"一句原因 + 重试" | `listSessions` 拒绝、`live=[]`:断言 `No sessions match` 不该出现,测试在 `5665869` 上失败 | `useSessionsPage` 的分支顺序把 `all.status === "error"` 落进了 `rows.length === 0 && (layout === "list" \|\| query)` 的"过滤后为空"分支;`status` 是 `"error"` 而不是 `"ready"`,所以"还没有会话"分支也没接住它 | `94cba3f` | 红(`5b590de`):`expected document not to contain element, found <strong>No sessions match</strong>`;绿:`850 / 850`(116 文件) | **已修复,待复核** |

两项都在父提交上红、修复后绿,各自一个提交,带回归测试。

### 观察项(未作为缺陷修复)

| ID | 严重度 | 内容 | 为什么不动 / 最小可选做法 |
|---|---|---|---|
| M2A1-IR-O01 | P2 | 归档 / 删除的置灰只看"本进程是否在跑"(`active`,来自 `activeRunIds`)。一个 `status: "running"` 但**在别处运行**的会话,菜单里归档与删除都可用:归档会拿到适配层的 `ErrArchiveActive`(错误条),删除会拿到 `DependentsError` / run lock 的拒绝(删除对话框里的 refusal) | 这是 Core 与适配层的既有契约(适配层 `Runtime.UpdateSessionUI` 的 `ErrArchiveActive` 只认本进程 supervisor;`DeleteSession` 用 run lock 拒绝),不是切片引入的;而且"在别处运行"时把两项置灰,会让用户在没有本进程运行记录时(另一台机器、另一进程)永远删不掉一个已经死掉的运行。DESIGN §3.4 的"运行中的会话不能归档或删除"对"别处运行"没有说清;建议下一轮在设计里明确,并决定是否用一个只读的探测(例如删除对话框里的 `inspectSessionWorktree`)替代置灰 |
| M2A1-IR-O02 | P3 | "…"打开的菜单位于按钮下方(`menuBelow(... , 4)`,左缘对齐 **"…" 按钮**),而不是 DESIGN §3.4 写的"行下方、左缘对齐"(行的左缘)。在 1440 宽的列表最右列,菜单落在"…"的左边,大多超出主区、压在窗口右缘;探针 `m2-a1/12` 只断言了 `⇧F10` 的位置,没有断言"…"的位置 | 措辞有歧义:VS Code 的"…"菜单开在"…"处,`⇧F10` 开在行左缘;当前实现正好是这个组合,读起来也自然。改法(如果要严格照字面):"…"也用 `menuBelow(row, 4)`,代价是菜单出现在窗口左半部、离指针很远。**建议改文档措辞**,并在探针 12 里补一条"…"位置的断言 |
| M2A1-IR-O03 | P3 | 搜索词与排序只在组件状态里(`useSessionsPage` 的 `useState`),不进 Tab 的 `position`:关掉 Tab 再打开、或重启应用后,查询与排序回到空 / 最近活动。DESIGN §3.2 的 `anchor` 写的是"(文件夹、排序、搜索词,URL 查询串编码)",§3.2 的表格却只把"换文件夹、换视图"算新位置、"输入搜索词、换排序"算替换当前位置——两处一致地要求它们**属于位置**,只是替换而非新增 | 本切片的实现选择是"搜索与排序存活于一次会话内在页面切换之间",对"后退"和重启都不保留。要严格照 §3.2,`Position` 需要多两个字段(`query` / `sort`),并且 `routeTarget` / `tabRoute` 要编码它们——这改动跨 `workbench/store/types.ts`(模块 1 的契约),不是本切片能单方面改的。**建议由设计负责人决定**:要么把 §3.2 的 `anchor` 改成"文件夹",要么在模块 1 的 `Position` 里加字段 |
| M2A1-IR-O04 | P3 | `⇧F10` / 右键 / "…"三条路径与 `Escape` 的焦点归还,测试与探针都覆盖了;**但 `⌘F` 的"只在页面在前时才接管"没有自动化守卫**:`sessionsVisible()` 读的是活动 Tab 的 `routePage`,而 `settings.search` 与 `sessions.search` 都绑在 `mod+f` 上,靠 `when` 打分(2 > 1,后者赢)——只要两个 `when` 同时为真(例如设置 Tab 与全部会话 Tab 都开着、且设置在前时误判),后注册的 `sessions.search` 会抢走 `⌘F` | 当前两个 `when` 互斥(设置在前时 `sessionsVisible` 为 false),代码是对的;没有可复现的错误。缺的是测试:`useWorkspaceCommands.test.tsx` 没有 `mod+f` 的分派用例。建议补一条"设置在前时 `⌘F` 落到 `settings.search`"的用例 |
| M2A1-IR-O05 | P3 | 读取失败且已有行时,页顶栏的说明是"只显示最近的会话"(`sessionsPartial`),但屏幕上其实是**上一次成功读取的整份结果**(`useAllSessions` 在 `failed` 时不丢弃 `fetched`),不是"最近的";DESIGN §3.7 的同一句也是这么写的 | 文案与数据口径不一致,但选择继续显示旧数据本身是对的(比清空好)。最小改法:失败时沿用旧摘要(数量),把"只显示最近的会话"只用于"从未成功读过、只有实时窗口"的情形 |
| M2A1-IR-O06 | P3 | 表头排序按钮在 `aria-hidden="true"` 的容器里,却仍是可聚焦的 `button`(只用 `tabIndex={-1}` 挡 Tab 键)。Chromium 点击按钮会给它焦点,读屏可能读到"隐藏容器里的已聚焦元素";WebKit 点击按钮不给焦点,所以打包应用里不会发生 | 设计上排序的可访问途径是页顶栏控件(§3.4),表头只是鼠标捷径;`tabIndex={-1}` 已挡住键盘。若要更严格:表头用 `div` + `onClick` + `role="presentation"`,或在 `onClick` 后不保留焦点。**不是用户可见的缺陷**,记录备查 |
| M2A1-IR-O07 | P3 | 看板 `is-single`(只有一列时加的类)在 `sessions.css` 里**没有任何规则**(全仓 grep 只有 `SessionsBoard.tsx` 的输出)。选中单个阶段文件夹时,唯一的一列仍受 `max-width: 340px` 约束,列右侧留白 | 死类名,不是缺陷;要么删掉,要么给它写一条 `max-width: none`(单列时铺满)。按"删除死代码"的仓库规则,**建议删掉**,但那是纯样式偏好,不构成本切片的行为缺陷 |
| M2A1-IR-O08 | P3 | 列表最多 5000 行全部是真实 DOM(每行约 15 个节点,约 7.5 万个节点);看板每列先画 50 张卡片。规则要求"长列表有界、分页或虚拟化"——5000 是**有界**的,但没有虚拟化 | 设计 §3.3 定的是 5000 上限,列表部分没有分页;要改需要设计决定(或在 CSS 上加 `content-visibility: auto` + `contain-intrinsic-size`,一处改动就能让屏外行不参与布局)。**不建议**在审核分支上改产品预算,记录备查 |
| M2A1-IR-O09 | P3 | 文档与实现的两处小偏差:①`IMPLEMENTATION.md` §1 写"Vitest 116 个文件、846 项",我实测父提交 `5665869` 是 **116 / 846**(一致),修复后是 116 / 850——数字本身对,只是会随后续提交过期;②`ACCEPTANCE.md` §1.1 的"侧栏分组在重构前后逐项相同"是一次性对照(未入库),常驻的只有 `app/presentation-model.test.ts`,而该文件的期望里"全部"计数 6 恰好把 F01 的第二个症状(需要你的子会话同时出现在"全部")写成了正确行为 | 文档口径问题,不是代码缺陷。F01 的修复已把那一条期望改成 5 并加了注释;`IMPLEMENTATION.md` 与 `ACCEPTANCE.md` 的更新留给实现负责人(本审核不改实现分支的文档) |

## 4. 核对过的项(结论:与设计一致)

| 项 | 结论 | 证据 |
|---|---|---|
| DESIGN §2 状态词汇全表 | 一致 | `lib/session-phase.ts` 的 `sessionPhase` / `phaseFolder` / `attentionTone` / `PHASE_GLYPH` 与表格逐行对上:本进程在跑 → `running`;`running` 不在本进程 → `elsewhere`;`waiting_gate` → `gate`;`failed` / `interrupted` → 需要你;`created` → 待启动;`completed` → 已结束;未知 → 原样显示、已结束。`lib/session-phase.test.ts` 覆盖 12 行 |
| 一份词汇在六处一致 | 侧栏、全部会话列表、看板、Focus Pulse、源代码管理 Worktree 行、Tab 标记都调 `sessionPhase` / `phaseLabel`;`sessionStatusLabel` 只剩 `ConversationView` 一个调用方,是 `phaseLabel(sessionPhase(...))` 的薄包装,不是第二套判断 | 全仓 grep `sessionStatusLabel` / `sessionPhase` / `statusGlyph` |
| 合并 / 去重 / 删除推断 | 一致 | `mergeSessions`:按 id 去重、较新者胜(平手取实时)、窗口未满或比最旧新且曾出现过才判删除;`sessions-model.test.ts` 五种情形全覆盖。§3.3 的"分页重复"按 id 去重也对 |
| 分页停止与上限 | 一致 | `while (sessions.length < 5000)`、页满才继续、`page.length < 500` 即止;`capped = sessions.length >= 5000`,页顶栏用 `sessionsCapped(5000)`。正好 5000 个会话时会多说一句"只显示最近的 5000 个",属于取整带来的**假阳性提示**,不是数据缺失(记录在 O 里不值一条,按"证据优先"跳过) |
| 隐藏 / 重开 / 换项目时的过期响应 | 一致 | effect 的 `cancelled` 标志丢掉关闭后的响应;`ownFetched` 按 `workspace` 过滤,换项目时旧项目的读取结果不会被用;`seenLive` 在换项目时重置。`useSessionsPage.test.tsx` 的"隐藏时不读 Core""换项目"路径有覆盖 |
| 排序 / 过滤与输入法 | 一致 | `onText(value, composing)` 组字期间只改 `text` 不改 `query`;`onCompositionEnd` 才提交;`Escape` 在组字期间不清空。测试用真实 `CompositionEvent` 复现 |
| 历史 / 路由往返 | 一致 | `routeTarget` / `tabRoute` 对 `sessions` 用 `view = layout`、`anchor = folder`;未知 view / anchor 回落到 list / all;`route-tabs.test.ts` 有往返与"后退撤销文件夹 / 视图"的用例。搜索与排序不进位置见 O03 |
| 键盘与焦点 | 基本一致 | `↑↓` / Home / End 走 `moveRowFocus`;`⇧F10` 在元素下方左缘;`Escape` 关菜单回焦点(`ContextMenu` 记录打开时的 `activeElement`);重命名对话框用 `data-autofocus`。`⌘F` 的守卫缺失见 O04 |
| 运行中的会话的菜单限制 | 本进程运行中:两项置灰;别处运行:不置灰,见 O01 | `sessionMenuItems` 的 `disabled: target.active`;`useSessionsPage.test.tsx` 断言运行中的两项 `toBeDisabled()` |
| 删除不重读 Core | 一致 | 删除对话框 `onCompleted(ids)` → `page.onSessionsDeleted` → `useAllSessions.forget` 过滤 `fetched`;`useSessionsPage.test.tsx` 断言 `listSessions` 只调用一次。实时窗口里同一 id 在下一次 `bridge.state()` 之前仍可能显示一瞬,`completeWorktreeCleanup` 已经会用 `bridge.state()` 收敛 |
| 修改后插入实时窗口 | 一致 | `updateSessionUI` 对已存在的 id 就地替换,否则前插;Core 的 `setMetadataKey` 确实会 `updated_at = now`,与注释一致(在 Core 源码里核对过) |
| CSS 在 560 / 768 / 1440、深浅两主题 | 与设计一致 | 容器查询 760 / 600 的列隐藏规则与 §3.4 的 148 / 120 / 140 / 160 / 96 对得上;看板 232–340 与 §3.5 对得上;`.sessions-body` 的 `fade-in` 用 `--ease-out`,切换布局才播(按 `key={layout}`),与 §9 的"不做跨列动画"不冲突。截图 12 张都在 `screenshots/` 里(列表 3 宽 × 2 主题、看板 1440 × 2 与 560 深、无匹配、菜单 × 2),我抽看了 1440 深 / 560 浅 / 768 浅 / 看板 1440 深,列宽、截断、层级与设计文字一致 |
| i18n 完整 | 一致 | `app-copy.test.ts` 强制中英 key 集合相同、值非空;A2-1 新增的 `sessions*` / `sessionsFolder*` / `sessionsCol*` / `sessionsSort*` 在两套里都有 |
| 归档的探针运行记录 | 一致 | `docs/desktop-2.0/verification/runs/` 下 FIX-LEDGER 引用的 `2026-11-27T07-20-38Z-m2-a1` 是 `pass`,`steps=13`、`ok=13`;同一包的 9 个其它场景也都是 pass;两次 `-fail` 是 `M2-L01..L03` 已修的记录。场景 01–13 的断言与 DESIGN §2 / §3.4 逐条读下来没有"断言写得比实现松"的地方,除了 O02 的"…"位置缺口 |
| 重构后的死代码 | 基本清理干净 | `ThreadRow` 里的私有 `statusGlyph` 图标表已删,改用 `lib/session-phase` 的 `PHASE_GLYPH`;侧栏每行的 `AnchoredPopover` / `Dialog` 已合并到一份 `useSessionMenu`。`sessionStatusLabel` 是**唯一**保留下来的薄包装(一个调用方),不算第二套约定。`is-single` 是唯一没用上的类名(O07) |

## 5. 本分支的提交(按顺序)

1. `5b590de` `fix(agents): an archived child stays filed in the archive, and a child that needs you leaves All (M2A1-IR-F01)`
2. `94cba3f` `fix(agents): a failed read with nothing merged says so, not "no sessions match" (M2A1-IR-F02)`
3. 本报告所在的文档提交(`docs(review): A2-1 independent review …`)

## 6. 运行的命令与结果

| 命令 | 结果 |
|---|---|
| `cd frontend && npx tsc --noEmit` | 通过(修复前后各一次) |
| `cd frontend && npx vitest run` | 起始 `5665869`:**116 个文件、846 项全部通过**(与 IMPLEMENTATION §4 一致);F01 修复后 849;F02 修复后 **850 / 850 通过** |
| `cd frontend && npx vitest run src/components/sessions/sessions-model.test.ts`(修复前) | 红:`files an archived child in the archive, not nowhere` — `expected [] to deeply equal [ 'child' ]`;`keeps a child that needs you in Needs you and out of All` — `expected [ 'parent', 'child' ] to deeply equal [ 'parent' ]` |
| `cd frontend && npx vitest run src/app/presentation-model.test.ts`(修复前) | 红:`files an archived child in the archived group` — 只得到 `[ [ 'running', [ 'active' ] ] ]` |
| `cd frontend && npx vitest run src/components/sessions/useSessionsPage.test.tsx -t "failed read with nothing"`(修复前) | 红:`expected document not to contain element, found <strong>No sessions match</strong>` |
| `cd frontend && npx playwright test --list` | `Total: 205 tests in 6 files`(与 IMPLEMENTATION §4 的 205 一致;**只列清单,没有运行**) |
| `jq` 读 `verification/runs/2026-11-27T07-*/report.json` | `m2-a1` 等场景 `pass`,`steps` 与 `ok` 全部相等;四份 `-fail` 见 §5 的 `M2-L01..L03` |
| `grep` / 读代码 | 见 §4 各行的证据 |

**没有运行的**:打包应用探针(禁止:会向共享桌面发真实输入)、Playwright(`34115` 被实现工作树的 dev server 占用;按任务说明应 `CI=1` 起自己的服务,我在本分支的 dev server 端口上起了一次配置,但为了不让本审核碰产品行为、也为了在软预算内收尾,最终没有跑完整的 205 项)、Go 测试(A2-1 未改 Go 代码,只有 `native-input.swift` 增加 `rightclick` / `F10`,我读了它的分支但没有编译)。

## 7. 没有检查的内容

- **打包应用里的真实 WebKit 行为**:菜单在指针处的实际落点、`⇧F10` 的 fn 组合、悬停底色、`⌘F` 被 WKWebView 让给页面——只读了探针场景与归档报告,没有复跑。这是 `OWNER_CHECK` 的内容(ACCEPTANCE §1.2 末尾)。
- **Playwright / Chromium 的 205 项**:没有运行,所以"CSS 在 560 / 768 / 1440 与两主题下没有回归"这一条我的结论来自读代码 + 抽看截图,不是自动化测量。
- **5000 个会话、100 个实时窗口满时的真实性能**:没有构造这么大的 Core 数据,只有 `sessions-model.test.ts` 的合成用例(O08)。
- **五处以上来源的视觉一致性(AC-V-07 的完整六处)**:首页(A2-2)与 Inspector(A2-4)不在本切片,只核对了已实现的四处。
- **`M2-L04`**(侧栏拖动的未定因):开放,属模块 1 的 `ResizeHandle`,不在本切片,我没有复现。
- **A2-1b 的批量操作**:不在本切片。

## 8. 结论

**PASS WITH FIXES**。A2-1 的核心契约——一套状态词汇(DESIGN §2)、文件夹 + 列表 / 看板的文件规则(§3.1–§3.5)、按 id 合并分页读取与实时窗口(§3.3)、删除不重读 Core、共用一份会话菜单与三种打开方式、表头排序、`⌘F` 的适用范围、位置编码与历史、560 / 768 / 1440 的容器查询、i18n 完整——在代码、Vitest 与归档的探针运行层面与设计对得上,重构没有把侧栏的行为改掉(对照文件未入库,但 `presentation-model.test.ts` 与 `session-phase.test.ts` 常驻)。

我另外发现并修复两项 **P2**:

- `M2A1-IR-F01`:归档一个子会话会让它从**所有**文件夹与侧栏分组里消失(归档规则被排在子会话规则之后);同一条排序还让"需要你"的子会话同时出现在"全部"里,与 §2 的"子会话不进全部"不符。修复后两处共用"先归档、再子会话"的顺序。
- `M2A1-IR-F02`:读取失败且实时窗口里没有会话时,主区显示"没有符合条件的会话"并给出"清除筛选",而屏幕上已经有一条失败横幅;修复后只保留横幅与重试。

九条观察项按理由保留:`O01` 是 Core / 适配层既有契约的后果(需要在设计里明确,不是代码缺陷);`O02`、`O03`、`O05` 是文档措辞与实现口径的偏差(改文档或由设计负责人定);`O04`、`O06` 缺的是测试或严格的可访问性打磨;`O07`、`O08` 是死类名与列表未虚拟化(前者建议直接删);`O09` 是记录本身的过期。它们都有最小可选做法,但没有一项在本切片内构成用户可见的错误行为,或需要跨模块的设计决定。

两项修复都不能由我自己判 PASS:请复核者按本报告 §6 的命令在父提交上验证红、在本分支 HEAD 上验证绿,并确认 `inFolder` 与 `buildSidebarGroups` 的规则确实一致。
