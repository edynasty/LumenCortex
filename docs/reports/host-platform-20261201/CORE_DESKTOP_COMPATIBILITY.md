# Core / Daemon / Desktop / Plugin 兼容性门禁

状态：PROPOSED_TEST_CONTRACT；本轮仅设计与传输smoke，下面正式门禁尚未执行。

## 1. 变化与责任矩阵

| Core变化 | 已部署兼容Daemon的旧Desktop | Embedded过渡Desktop | 适配责任 |
|---|---|---|---|
| Loop/Compaction/Memory检索/Provider routing内部重构，契约不变 | 不改UI、不需重建Desktop | 更新Core pin并重建/验证 | Core实现与Facade保持旧行为 |
| schema迁移，外部投影不变 | 不改UI；升级drain/版本错误按现有交互 | 重建且迁移fixture通过 | Core迁移与Daemon管理 |
| 新可选DTO字段/非关键event/capability | 忽略或generic展示；旧路径不变 | 重新生成仅在采用新字段时 | Core契约生成/Client |
| 内部struct/function签名变化 | 不影响wire | Core Facade mapping适配，UI不变 | Core Host实现 |
| Wails bridge原始事件shape替换为Host DTO | 通过Desktop Adapter维持旧UI shape | 同左 | 一次性Adapter迁移，不改每个Panel |
| 新Debug/Recovery/审批产品操作 | 原功能继续；新功能按discovery隐藏 | 可渐进接入 | 新UI交互与相应验收确实需要 |
| 不兼容授权或生命周期变化 | 明确版本/gate，不静默降级 | 同样语义门禁 | Owner决策+兼容适配/major |
| Core修复撤销/隐私泄露 | 拒绝危险旧行为并给稳定错误 | 同左 | 不为了兼容保留漏洞 |

真正稳定的是“已支持用例的行为与安全语义”，不能用Go编译通过代替。

## 2. 正式测试集

每项需生成可机器读取receipt：server SHA/tree、client binary/schema hash、OS/arch、配置、命令、exit、实际执行用例、skip原因。下面HP-G是本设计新增ID，不替换冻结SR/R/V/FI编号。

| Gate | 验证内容 | 确定性通过条件 |
|---|---|---|
| HP-G01 Public API | hostapi导出类型、可选interface、旧client构建 | 旧fixture源码不修改可编译；internal/runtime依赖禁入Client/UI边界 |
| HP-G02 Wire Schema | 旧请求/新response、新client/旧server支持路径 | 旧支持操作结果一致；新增安全字段不被旧server忽略执行 |
| HP-G03 Error Semantics | 每个稳定错误码及effects | code+receipt阶段一致；不parse raw err.Error，不漏secret |
| HP-G04 Discovery | major/minor、required/optional与workspace权限 | required不支持则拒绝；supported不等于permitted；撤权立即失效 |
| HP-G05 Unknown Fields/Enums | 新响应字段、未知状态、未知command字段 | 旧UI不崩，unknown不显示成功；mutation未知约束拒绝 |
| HP-G06 Unknown Events | optional/required、旧schema | receivedCursor与appliedRevision分离；required触发resync/readonly |
| HP-G07 Replay | subscribe/query交错、重复、prune、filter变化 | 无假完整、重复不重复动作、cursor过期明确reset、scope不可串用；第二Engine写入且无本bus通知仍最终收敛 |
| HP-G08 Reconnect | 响应/事件丢失与新server instance | 原command查原receipt；opaque revision不排序；刷新期间dirty重读、旧generation/倒序响应不覆盖新视图；周期权威校验收敛 |
| HP-G09 Disconnect | HTTP返回、close window、Desktop kill | 已准入fake-provider真实Core Run继续，准入前取消未执行 |
| HP-G10 Explicit Cancel | 两client并发start/cancel与旧epoch | 一次准入，旧cancel不杀新Run；终态由Core确认 |
| HP-G11 Restart | Daemon SIGKILL、stale Run、未决Job/effect | 原Core对账；处置后原receipt仍可见outcome_unknown；不重放completed tool；idle parent零model请求 |
| HP-G12 Concurrent Clients | 每connection订阅/控制lease/approval race | 不以同clientId抢另连接资源；CAS一次回应；observer无输入权 |
| HP-G13 Plugin Compatibility | 旧API1/新贡献/版本不符/禁用 | 旧插件运行；unknown required拒绝；不产生第二enablement权威 |
| HP-G14 Permission Regression | trust、fence、grant expiry、撤权竞态 | auth后但副作用前撤权仍拒绝；plugin不能伪装Host actor |
| HP-G15 Workspace Isolation | 别名规范化、symlink escape、恶意Root/Holder、跨scope cursor | 同workspace一Engine；跨workspace数据/lease/事件拒绝 |
| HP-G16 Cleanup | stream flood、plugin失败、DAP/LSP/PTy清理 | 缓存有界，其他Run不阻塞；子进程/FD/lease无静默残留 |
| HP-G17 Upgrade/Schema | 旧Engine+新迁移、drain、失败rollback | 无冲突writer/迁移；Quiescing可取消且不杀Run，Stopping不可回Ready；旧binary拒绝新schema；unknown不假成功 |
| HP-G18 Native Transport | macOS/Linux UDS、Windows pipe peer+ACL | 拒跨用户、抢名、remote pipe；Windows不是cross-compile替代 |
| HP-G19 Desktop Build | 精确当前workbench/harness与新client | 真实Go+frontend/Wails构建；既有types/绑定无遗漏 |
| HP-G20 Desktop Behavior | Agents/IDE、消息、Hub、file read、terminal、Debug、settings | 相同fixture用例与真实打包App路径；UI输入/布局不因transport改写 |
| HP-G21 Cognitive/Safety | cognitive posture、evidence、privacy、provider echo | off→on不得扩大、Reader正确、hidden reasoning无持久/wire泄漏 |
| HP-G22 Resource Streams | 大消息、PTY offsets/controller generation、backpressure | 断线input不重放，output gap真实可见，body/queue总量有界 |
| HP-G23 Idempotency | command receipt丢失、crash前后、intent冲突 | 事务关联准入；same intent一次；namespace/tombstone防GC后重执行；disposition不覆盖原unknown |
| HP-G24 Global Config | plugin desired/observed generation、多Engine并发编辑 | 合作writer不丢更新；外部旧writer/手工改写检测冲突；每Engine observed可追踪；MCP include含义保持 |

## 3. 支持矩阵

| Client / Server | v1 Server | 后续兼容v1.x Server | 下一个major Server |
|---|---|---|---|
| v1 frozen client | 必须通过全核心fixture | 必须通过同一旧binary行为fixture | 支持窗口内经旧major adapter通过，否则明确拒绝 |
| 新v1.x client | 仅使用协商可用子集；required缺失拒绝 | 全对应能力fixture | 按协商与窗口 |
| 旧Embedded Desktop | 先adapter兼容迁移gate | 退役前保持必需行为fixture | 不凭runtime aliases宣称支持 |
| Plugin API1旧插件 | 原能力支持 | 保持旧interface与语义 | 有明确版本adapter或拒绝 |
| 新UI contribution | 支持descriptor版本才加载 | 兼容schema保持 | 单独contribution版本协商 |

## 4. 真实行为fixture与隔离环境

用确定性Provider运行真实Engine/Store/Toolset/Supervisor，配真实本地子进程/临时git workspace，而不是只mock返回DTO。原RC3的promotion、owner安全、ACK、Recovery和checkpoint回归作为受影响继承门禁，不能把本设计smoke替代它们。

至少保留一个上一支持版本的**编译好客户端**，与新Daemon实际通信，覆盖事件、取消、权限和cleanup；仅重新编译旧源码不足以证明wire兼容。旧Desktop的Core pin `v0.1.4` 和H1 `b21049c` 证据不能当RC3集成PASS，需要新临时精确SHA integration fixture验证。

旧Desktop UI试验应覆盖真实Wails/WKWebView bridge；纯网页测试不证明native lifecycle/PTY/IME。当前Owner人工交互项继续保留，不拿协议test冒充完成。

## 5. 运行强度与停止条件

每个工作包先跑相关contract/API/permission fixture；新跨域执行/迁移切片按lc-testing规则跑必要L3/L4。在最终冻结Host候选上一次完整兼容和Core/实际Desktop集成门禁。没有新增行为风险时继承原证据，不为文档或同SHA重复跑整仓。

正式付费Provider、TB2、Desktop发布、Core tag/release都需要独立范围；兼容性用fake provider不产生真实账单。所有not-run/skip明确保留，FI-01..14缺定义不改名借用HP-G测试“补齐”。

