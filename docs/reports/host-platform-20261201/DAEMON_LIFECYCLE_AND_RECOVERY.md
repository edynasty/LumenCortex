# Daemon 生命周期与恢复契约

状态：PROPOSED；RC3 的 ADR-0019/0025 与当前Engine/Job恢复语义为不可弱化底座。

## 1. 客户端和执行分别拥有生命周期

| 操作/事故 | 已准入 Agent Run / Job | 订阅与UI | PTY / DAP / LSP | 恢复方式 |
|---|---|---|---|---|
| 关闭Session Tab | 继续；不等于Cancel/Archive/Delete | 释放本tab订阅 | 释放attachment；不Stop共享服务 | 再开tab查询snapshot+resume |
| 关闭一个Desktop窗口 | 继续 | 关闭该连接资源 | 同上 | 其他窗口/CLI不受影响 |
| 退出Desktop | Daemon存活时继续 | 连接关闭 | 目标daemon-owned资源继续；旧临时Desktop PTY仍按原语义停止 | 重开认证，查询真实状态 |
| Desktop崩溃 | 继续，不能靠客户端析构维持 | EOF回收连接handle | controller lease失联后失效；不自动重放输入 | 显式重新attach与取得controller |
| IPC断连/请求超时 | 未准入可拒绝；已准入继续 | 取消查询/stream，不自动CancelRun | 不把一个view detach映射LSPStopAll | 原commandId查receipt，cursor重连 |
| 显式Stop Run | 原Core cancel/cascade | 显示停止中直到终态 | 按资源绑定执行原规则 | 不新建Run，不假成功 |
| Daemon正常退出 | inventory→Quiescing等自然结束，或明确确认后Stopping；无法确认不假成功 | 发server.draining并断流 | 清理拥有的资源；无法确认须报告 | 新启动只对账，不自动执行 |
| Daemon崩溃 | 进程内loop丢失；Job按既有owner guard与unknown语义 | 所有连接lost | v1不承诺PTY/DAP重建；LSP可重新启动但缓存作废 | Core持锁对账，真实unknown/needs_repair |
| 系统重启/断电 | 不承诺任务连续；所有内存/内核进程已失去 | 新instance | 新generation；没有旧FD/stack | 原Store恢复可见状态，显式恢复Agent |
| Core/Daemon升级 | 先保持旧Daemon服务活动任务；drain后切换 | 版本协商兼容窗口 | v1不热迁移PTY或debug堆 | schema检查、backup/migrate、重开对账 |

业务“停止”命令需要单独能力；用户只是离开界面不能构成取消。客户端失联也不能自动批准pending approval。具体费用仍受已有执行授权、预算、deadline及Owner stop约束；不因Daemon独立存在新增自动Agent。

## 2. Daemon 状态机

```mermaid
stateDiagram-v2
  [*] --> Starting
  Starting --> Ready: identity与端点就绪
  Starting --> Failed: 锁或配置失败
  Ready --> Degraded: workspace或服务局部失败
  Degraded --> Ready: 明确恢复
  Ready --> Quiescing: 等待式退出或升级
  Degraded --> Quiescing: 等待式退出或升级
  Quiescing --> Ready: 取消等待且未开始关闭
  Quiescing --> Stopping: 已自然完成或明确终止确认
  Stopping --> Stopped: 所有拥有资源确认关闭
  Stopping --> Unconfirmed: 到期仍无法确认
  Unconfirmed --> Stopped: 后续确认
  Ready --> Crashed: 进程异常终止
  Crashed --> Starting: 服务重启
  Stopped --> [*]
```

`Quiescing`只关闭新的顶层业务准入，允许既有Run及其已授权工具/Job/child继续、原审批响应和停止操作；不能全面fence现有运行所需准入。此阶段不调用Engine.Shutdown，可取消升级。`Stopping`才调用原Shutdown/Close；该操作不可撤回，超时后仍继续teardown，不能再回Ready。当前ShutdownInventory仅含Run/Job/admittingJobs，宿主须另汇总PTY、暂停DAP、LSP、MCP及插件服务。

`Unconfirmed` 不能输出成功停机回执或启动同state的新writer。强制终止是另一个显式操作，须记录仍未知资源。service restart之后必须获得原schema/run锁、校验state binding，不能靠旧PID强制接管。

## 3. 命令准入与幂等

每个有副作用命令绑定principal、workspace、operation、目标对象、precondition和规范化payload digest。caller创建稳定commandId，server在Core既有事务边界内写receipt与对应准入；可复用现有 `hub_commands` 幂等原语，但不能把仅支持特定命令的当前实现假设成泛用服务。新增接缝必须有明确schema/txn变更方案，不能只在Daemon另写“已成功”状态。

```mermaid
stateDiagram-v2
  [*] --> Received
  Received --> Rejected: 验证或准入前取消
  Received --> Admitted: 原Core准入与receipt提交
  Admitted --> SettledKnown: 原终态结果已知
  Admitted --> SettledUnknown: 对账结算且原结果未知
  SettledUnknown --> UnknownWithDisposition: 附加核验处置记录
  Rejected --> [*]
  SettledKnown --> [*]
  UnknownWithDisposition --> [*]
```

上图是Host命令receipt视图，**不是新增Run生命周期表**。phase表示处理阶段；outcome表示原结果；dispositionRef表示后续处置。SettledUnknown与UnknownWithDisposition均保持outcome_unknown，处置完成不等于原执行成功。检查与处置是附加记录；具体“恢复新Run”仍由ADR-0025执行。

失去response时client查询原commandId；同ID同意图返回同receipt，同ID不同意图拒绝。同一安全scope内command去重窗口须覆盖运行/副作用未决期，未决receipt不能普通retention掉后再次执行。过期已归档ID给明确unknown/expired，不把它当新的命令。去重记录的payload可按保留策略清理，但应保留commandNamespace/ID/digest的紧凑tombstone；namespace由server持久签发并绑定client principal，跨daemon重启有效，与连接ID不同。回收整个旧namespace前撤销其新准入权，旧ID仍可查历史或明确expired，绝不当新请求接收；未决记录不被普通GC删除。该机制属于新增事务/schema设计，不是当前已有通用能力。

外部工具不能普遍exactly-once：工具已发生但记录未提交时保持outcome_unknown，不能“幂等重试”未知写入。

## 4. Crash后的权威链

1. Daemon获得其实例锁，Engine按原schema lock与workspace binding Open。
2. 运行owner、OS run lock、epoch和进程guard分别核验；free lock不是所有Job已经停止的证明。
3. 对持久Run/request/tool/job residue按现有Core规则对账。旧Job已成功终态不改写；未知效果保留；queued死owner工作不自动采纳执行。
4. 对可恢复child先quiesce、reconcile、settle、inspect、classify；预算/绝对deadline/祖先授权/current authority只能维持或收紧。
5. Host展示恢复方案；原生child显式调用RecoverNativeChild。完成child只读结果，不为取结果重启。
6. Root session续跑也必须明确输入/options与授权；当前Hub lastRuns是进程内缓存，crash后不能凭它恢复旧配置或假定安全。

隐私tombstone、fence、source撤销与expiry检查先于任何replay。事件恢复只恢复观察，不能触发模型、工具、hook副作用或promotion。opaque reasoning/echo绝不成为恢复state。

## 5. 审批与控制权

Approval以现有Core定义/epoch/digest为权威；连接断开既不approve也不deny。Daemon只分发经过权限过滤的pending视图，并在回应时绑定已登记client/principal。两个client同时回应通过CAS只接受一个；后到返回已决receipt或stale，不能重复执行。

需要新增的通用UI approval只是对已有各类authority的投影，不建立独立“默认允许”审批引擎。数据持久性按类型声明：check approval已持久；某些Debug grant是进程内，Daemon重启后必须重新授权。未来持久恢复grant必须继续受原contract、command和epoch约束。

PTY输入controller、DAP控制者、临时文件编辑lease有独立generation；lease撤销后旧连接即使socket仍在线也不得输入/写入。UI视图observer不继承控制权。已知Daemon重启使临时lease失效，不能从client缓存复活。

## 6. 升级和任务保护

推荐v1为有界drain升级，不实施任意process/fd/heap热迁移：

1. 安装管理器校验准备好的Core产品构件身份，获取旧Daemon inventory/version。
2. 旧Daemon进入可逆Quiescing，只拒绝新的顶层执行；既有Run所需的受权工具/Job/child和结算可继续。用户可选择等待、取消升级或明确停止。自然完成/明确终止后才进入不可逆Stopping并调用原Shutdown。等待期限到只报告仍在等待，不能因此自动杀任务。
3. 所有Engine释放其schema shared lock后，执行已有备份/迁移路径；有旧writer则等待/拒绝，不从新Daemon抢数据库。
4. 新binary启动与握手，重新打开workspace并对账；旧client按兼容策略继续或明确提示升级。
5. 启动失败恢复旧binary仅在schema兼容时允许。新schema不可读时拒绝自动降级；不能假定backup恢复无数据丢失，回滚需核对新写入并获处置授权。

没有自动resume idle parent/child，没有替客户端下载任意exec命令、也不允许插件请求自更新Daemon。系统服务restart与Agent自动恢复是两件事。

