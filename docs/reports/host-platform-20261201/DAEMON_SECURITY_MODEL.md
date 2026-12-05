# Daemon 安全模型

状态：PROPOSED。目标是让新增IPC保持或收紧Core既有权限；不是给RC3补造一个未承诺的远程安全模型。

## 1. 信任边界

| Principal | 信任与能力 |
|---|---|
| OS用户 / 安装管理器 | 拥有本机进程与文件的最终权限；负责授权client和构件升级 |
| 已登记Desktop/CLI Go client | 仅按scope与operation grant操作；身份不来自请求中的name/pid |
| Desktop WebView | 非凭证存储；只调白名单桥；任意HTML/plugin view不能直接连Daemon |
| Model/Agent | 只通过原工具/任务/恢复路径；不能自签Host approval、提高契约或修改权限来源 |
| 内置/宿主编译plugin | 与Core同进程受信代码；不是sandbox |
| 已配置MCP/local adapter | 原ADR-0021显式可信进程/endpoint；进程隔离不是OS权限隔离 |
| 新第三方UI/worker | v1仅Data/声明式；任意可执行代码默认不准入，直到真实隔离可验收 |

**私有socket、peer UID/SID和token不能防住已完全控制同一OS用户的恶意程序。** 本地同UID任意代码通常能读该用户文件和进程资源。这里保证对其他用户、未持凭证的普通client、越scope请求和WebView/plugin桥旁路的拒绝；不以同UID秘密文件虚构强应用隔离。强敌手需要OS sandbox/不同身份或受限执行runtime，属独立可验证安全范围。

## 2. 认证与登记

推荐每client独立高熵凭证和授权记录；初次登记由本机Owner经受信CLI/应用安装流程明确批准。bootstrap不能是“同UID即可登记自己”。证书/签名信息如可用可作为平台加固，未核实前不以客户端自报bundleId、PID、exePath作为证据。

Desktop凭证存入受信Go/native层的OS安全存储；CLI采用明确的每用户受保护存储，权限差异如实显示。Daemon保存可验证token派生记录/撤销generation，不把主token传给WebView、MCP或插件环境。连接使用peer UID/SID+登记凭证双重核验；每个请求、stream重连和危险执行边界重新检查当前grant/revocation。

没有共享管理员token给所有客户端，没有在URL/query或日志里放secret，没有自动导入环境全部变量作为插件配置。Provider凭证读写复用既有FileCredentialStore/credential resolver，迁移当前Desktop注入的ProviderFactory到同一OS用户的Daemon；IPC客户端认证凭证是独立的宿主授权数据，不能混入Provider key库。新平台安全存储、受保护路径和解锁失败行为需要实际实现；不能用JSON回传secret解决。

## 3. 本地端点与单实例

Unix runtime目录owner专属0700，socket0600；创建前校验所有权、symlink与目录信任。单实例使用持有到退出的OS锁；endpoint rendezvous记录instance generation与构件身份，不仅PID。清理前核对inode/owner/generation，绝不unlink另一个新实例端点或signal仅由旧PID记录指向的进程。

Unix socket路径必须预检平台长度；路径过长明确选已受保护的短runtime目录或报错，不能悄悄转loopback TCP。Linux优先有效的XDG_RUNTIME_DIR；macOS采用经owner/perms验证的每用户runtime目录。不能信任攻击者传入的任意socket路径。

Windows使用仅当前用户/必要系统主体的DACL、local-only Named Pipe、remote-client拒绝和server身份校验；不接受默认Everyone pipe。peer SID检查、抢名/多实例竞态、跨用户阻断要native测试通过才提供支持。

## 4. 资源授权和边界保持

workspace注册不等于trust。规范路径与state binding沿用ADR-0016；项目配置、MCP、skills/instructions继续受ADR-0013。Facade不接受任意RepoDir，不允许客户端指定外部文件Root、任意holder、父authority或原始PID。

所有read/list/event/import/config/diagnostics都经过scope过滤；只有query也可能泄露文件名/提示词/源信息。Session属于workspace必须由server查证，猜中ID不获权限。有效Reader投影与隐私fence在最后读/写边界重检，缓存不绕过revoke。

Host文件写入需要expectedRevision/CAS、授权session/actor、有效write lease、path/protected-state guard和原编辑engine。Desktop的LSP workspaceEdit/VS Code FS provider也必须走该路径；不能默认放行任意 `applyEdit`。lease token不替代文件范围权限。

Plugin UI的点击不会自动继承全部Desktop权限。桥调用派生plugin principal/实例generation/贡献ID，映射声明且获准的operation；不能让插件塞 `approvedBy=user` 作为批准。贡献命令不能直接给出shell字符串让宿主执行。

## 5. 轻量威胁模型与验收

| 威胁 | 必要防护 | 必须观察的反例 |
|---|---|---|
| 其他OS用户连接 | 目录/socket/pipe ACL+peer身份 | 第二用户不能握手或读取token |
| 同用户未登记client | 登记凭证+不可自签grant | 仅自报PID/name拒绝；撤销立即阻断 |
| 恶意WebView/浏览器 | token不进JS；native桥白名单；无TCP/CORS开放 | 跨源、未知bridge方法、伪plugin调用拒绝 |
| workspace path替换/alias | canonical binding+受保护路径guard | symlink逃逸、旧workspace handle、恶意RepoDir拒绝 |
| replay双执行 | 持久commandId+scope+intent digest+epoch | 回执丢失重试只得原结果；不同意图拒绝 |
| stale client cancel/approve | precondition+approval ID/generation/digest | 旧Run cancel不杀新Run；审批race只有一次 |
| cursor跨workspace或DB重置 | scope/incarnation/filter绑定+访问重检 | forged/old cursor不能读其他scope或假完整 |
| 慢client/巨大请求 | body/queue/bytes/global budgets | 溢出只断该stream，其他Run继续 |
| 插件失控 | typed Host broker+可信级别+bounded call；不可信代码禁止准入 | 未授权工具/凭证/文件请求拒绝；hook超时不冒充已杀死 |
| trusted local worker直接读DB | 明确同UID能力边界；不能声称broker即可防护 | 如需强阻断，用真正OS隔离测试而非mock |
| schema升级双writer | 原shared/exclusive锁+drain | 旧Engine活跃时新迁移拒绝/等待 |
| 日志/事件泄密 | 现有脱敏+Reader projection+最小字段 | secret sentinel/hidden reasoning不出现在wire、log或plugin存储 |
| 恶意升级指令 | 仅安装管理器+已验证构件+drain | 普通client不能传exec路径替换Daemon |

## 6. 多进程与SQLite

Daemon成为新Desktop的执行owner，但不移除Core现有跨进程run/schema/worktree保护。过渡Embedded、CLI直接Core及Daemon可能并存；同一Session不能并发执行，schema迁移不能与旧Engine同时写。新CLI优先通过Daemon；受信直接embedding仍按原Core锁语义工作，不新增一个更宽松旁路。其外部写入不一定通知Daemon的Engine bus，因此活跃订阅需按IPC设计周期核验权威状态；不能只等待本进程通知。全局插件配置的受支持mutation必须走新的单writer协调入口，旧binary直接覆盖共享文件属于外部配置变更，需检测并报告冲突，不能承诺与未合作writer原子一致。

只读client绝不打开SQLite。业务状态、请求ledger、result disposition、Cognitive数据仍在原Store。Daemon授权和安装元数据是宿主管理状态，不能含第二份Run/Task真相。已有WriteLease部分是Engine内存保护，不能夸大为跨所有进程的分布式编辑锁；跨进程文件写入继续依赖原worktree/run准入及新Host adapter设计的边界。

## 7. 安全决策的范围

本包推荐首版不运行新增任意第三方worker和任意JS UI；现有明确可信MCP不被偷换成强沙箱，也不因新增Daemon自动扩大其文件/网络权限。若Owner要求第一版执行不可信worker，应另增真实macOS/Linux/Windows隔离实现与native攻击测试工作包，并重新计算关键路径；不以“进程外”签发安全PASS。

