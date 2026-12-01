# Desktop 实际兼容门禁补充

本文件为已冻结 HP-G01..24 的需求细化，不修改原验收历史。当前列：Desktop 旧参照据 BASELINE 已验证，RC3 直接路径据 BASELINE 新行为 fixtures 通过但 4 个旧测试和绑定基线失败；Host P1 仅 Core self-verification；Desktop 经 Host Embedded 与 Daemon 都是 NOT_RUN。前端替身测试不是 native/runtime 证据。

| Fixture | 分类/目标行为 | 当前 Host 候选 | 未来真实证据与阶段 |
|---|---|---|---|
| WS-01 | canonical workspace；sessions/activeRuns=[]；同项目 open 幂等 | PARTIAL，handshake/describe/list/get 不是完整 workspace/active inventory | P1C 组合单工作区真实查询；P3 attach/release、多 Workspace 隔离；G15/G19/G20 |
| SES-01 | create/list/get、持久标题 | MAPPED，尚未经实际 Desktop | 原 Go fixture 通过 Embedded/Daemon；G01/02/20 |
| SES-02 | 运行跨绑定调用；run.started→session.complete→run.stopped；assistant reply 只由持久历史确认 | PARTIAL，start constraints、typed event/transcript | P1C 全链路；P2 准入 ownership；P3 replay；G06/07/09/20/23 |
| SES-03 | 显式 Stop 取消 provider、interrupted/cancelled、事件顺序 | PARTIAL，run-bound cancel 与闲置父的 subtree stop 不同 | P1C exact run stop；P3 真实 descendants/idle parent；G10/14/20 |
| SES-04 | 已完成历史在新 App 可读并继续，第一和第二回复不同且都保留 | MAPPED/PARTIAL；旧测试名称 NewProcess 实际是同一测试进程内两个 App，不证明 OS 进程 | P1C adapter restart；P2/3 真实进程重连和 daemon crash，保留原历史/授权；G08/09/11/20 |
| APR-01 | 人工 workflow gate 在任何模型请求前 waiting_gate；未知 gate 拒绝、正确批准后重启完成 | GAP，checks.approve 是项目 check-set，不是 workflow gate | P1C typed workflow decision，真实可信 actor、当前 version/digest；原测试经 supervisor seed workflow，目标验证公开查询/审批/Start；G03/14/20/23 |
| PERM-01 | 保存禁用 write_file 后实际模型请求不得写出文件 | GAP，原 Desktop tool-permissions.json 需 Host 读取/迁移，当前 start mapping 未接 | P1C 同一持久 policy authority + false grant/revocation negative，真实 Core scripted provider；G14/20/24 |
| PERM-02 | read-only 禁写，未知 policy 拒绝 | PARTIAL，Policy 已有，须实际路径验证有效权限与 per-run constraints | P1C；G14/20 |
| TAB-01 | Tab/模式是视图；不调用 Stop/Delete/Interrupt/Restart/资源释放等写操作，必要读取允许 | Desktop 原前端 fixture，未经过真实 adapter；当前无 daemon 证明 | 保留 Vitest hook 与整壳 Playwright allowlist；P5 真 app 验证关 Tab 后 run/PTY 保持，显式 Stop 才取消；G09/16/19/20 |
| LIFE-01 | EMBEDDED_ONLY：切项目停止旧 Run；Daemon 目标为 detach 后旧 Run 继续 | 保留 Embedded 旧断言 | P3 真实两个 workspace、同一 daemon、旧 run/epoch 不变，重新 attach 得真实状态，权限/事件不串；G08/09/12/15/20 |
| LIFE-02 | EMBEDDED_ONLY：退出停止旧 Run，关闭窗口不再收事件；Daemon 目标为退出/kill 后已准入 Run 继续，旧窗口不收事件 | 保留 Embedded 旧断言 | P2 真实 Desktop client 进程断开、quit/kill 不停止；准入前断开无执行；P5 打包 App、退出文案正确，显式 daemon stop 分开；G09/11/16/19/20 |

## 原有 24 项门禁的新增覆盖

| 门禁 | 此基线新增输入及必须证明的内容 | 阶段 |
|---|---|---|
| G01 Public API | 191 binding/use-case trace；旧客户端源码/类型 fixture；边界禁止 internal/runtime imports，嵌套 schema 也隔离 | P1C + P5 |
| G02 Wire | 15 个漂移与 2 个 any 出口、12 个 RawMessage/any 线类型的关键消费形状；原旧 fixture、可选字段协商与旧端严格拒绝 | P1C + 每扩展 |
| G03 Error | 26 Core sentinel、Desktop 错误文本匹配，稳定 code/retry/refusal；不漏 secret；HB-RC3-02/05 | P1C + P2/3 |
| G04 Discovery | 真实每用例 required capabilities；unsupported 不等于 denied/available；不静默 fallback | 每阶段 |
| G05 Unknown | HB-UNK-01 独立待核验状态；unknown 不等于 completed/idle/review-ready；mutations 未知约束 fail closed | P1C + P5 |
| G06 Unknown Events | runtime:event 消费者及 hub:event；known required/optional 目录、未知 required readonly；禁止泄漏私有数据 | P1C + P3 |
| G07 Replay | SES02/03，applied cursor、缺口/过期、跨 Engine 真实查询；不能只证明 bus | P1C + P3 |
| G08 Reconnect | 旧/新连接 generation、scope、查询去重、unknown/receipt、定期权威读取；LIFE 重新 attach | P2/3 |
| G09 Disconnect | LIFE01/02、TAB01；真 OS 进程 disconnect/kill，已准入 run 继续，准入前不执行 | P2/3 + P5 |
| G10 Explicit Cancel | SES03、原 TestCancelSubtreeStopsARunningTask，idle parent 与旧 epoch 不能误杀后继 | P1C + P3 |
| G11 Restart | 原 RC3 unknown effect/child recovery 安全契约；真实 daemon crash；HB-RC3-04/05，不重放 | P2/3 |
| G12 Concurrent Clients | 同工作区多窗口、旧 actor、CAS、approval 与 controller lease、取消/重连竞态 | P2..4 |
| G13 Plugin | 原 Session Import disable fixture，内置贡献顺序/id/a11y，不同 Host/API 预检；声明式权限 | P4 |
| G14 Permission | APR01、PERM01/02、信任/MCP、file/lease、DAP grant、child launch refusal、三处 actor 消除 | 全阶段 |
| G15 Workspace | WS01、工作区切换、file/repo/worktree scope、symlink 与 owner/borrower；HB-RC3-05 | P1C/P3 |
| G16 Cleanup | 旧 window 无事件、PTY、LSP/DAP/kernel、Hub、plugin drain、FD/lease/订阅无残留 | P2..5 |
| G17 Upgrade | Quiescing 可取消、任务完成/明确 stop 后才 Stopping；旧 binary 拒不兼容 schema；不双 owner | P2/3 + P5 |
| G18 Native Transport | macOS/Linux 私有 UDS/peer、Windows pipe ACL/身份；真实 native 不是 cross compile | P2 + P5 |
| G19 Desktop Build | 精确 5721539 后继、Go+TS+Wails、契约生成与无旁路；未发布旧 pin 不当兼容验收 | P1C + P5 |
| G20 Desktop Behavior | 9 个 INVARIANT、2 个 EMBEDDED_ONLY 的目标变体；HBR-01..10 修复的弱断言负例保留；现有各模块完整行为 | 每相关阶段 + P5 |
| G21 Cognitive/Safety | typed Cognitive/Task/notice projection；HB-RC3-03/04；private reasoning、provider echo、secret、withheld 不泄漏 | P1C/P3 |
| G22 Resource Streams | 消息分页完整且大行显式 omitted；PTY offset/generation、DAP/notebook artifact 限额、慢连接 gap | P1C/P4 |
| G23 Idempotency | 所有 effectful 非安全重试命令原 receipt/unknown；旧 cancel 不误杀、approval CAS、Git push unknown | P1C/P2/P3/P4 |
| G24 Global Config | HB-RC3-02、tool-permissions、trust、credentials、MCP、plugin；single writer/digest/generation，无旧路径双写 | P1C/P2/P3/P4 |

## 保留旧测试的执行分层

- Legacy 旧参照：保留 Desktop 5721539 与 6180347 的原始证据，不重新生成旧基线覆盖失败。
- RC3 direct：保留已报告四项失败和绑定漂移；HB-RC3-03/04/05 的新增期望必须与原安全约束一致，并保留故意绕过 authority/过滤通知/配对缺失等负向断言。
- Embedded：实际 App/adapter 连接真实 Core scripted provider（不真实付费）；所有当前支持的 invariant 子集逐阶段通过。测试可以共享场景数据，不需要假造整套 UI。
- Daemon：同一 fixture runner 改 transport，不改变产品语义；LIFE 改为有意目标变体。真实 subprocess/连接断开与重连、安全竞态独立运行。
- 最终兼容：旧已编译 client 连新 daemon；新 client 连旧 server 时能力不足拒绝、不移除约束；旧 Desktop 打包真实行为和 native 平台 gate。只 mock frontend 或编译 old source 不足以宣称完整 wire 行为兼容。
- 不重跑 RC3 L4；最终 Host Platform 单次完整 L4 按冻结 lc-testing 和 HP-22。任何新候选有自己的证据，不借 RC3 PASS 代替。
