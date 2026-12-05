# IPC 协议与唯一技术选型

状态：PROPOSED。实际可行性验证：`evidence/ipc-feasibility/`；仅std库传输与合成生命周期，非Core集成验收。

## 1. 唯一推荐

**HTTP/1.1 over Unix Domain Socket（macOS/Linux），Windows使用受保护Named Pipe；typed JSON unary + 一种NDJSON server event stream。** 同一Host方法与Go Client、同一错误和权限契约，只替换listener/dialer。第一版不实现第二套JSON-RPC/gRPC/Connect，也没有TCP后备监听。

Unix socket是传输，HTTP是请求/流封装；JSON-RPC、gRPC、Connect是另一层协议安排，不能做不分层的“UDS vs JSON-RPC”比较。Go `net/http` 与现有JSON DTO最贴近LC。Docker go-connections源码已经用同一http.Transport对接unix/npipe；go-winio提供net.Listener/Conn、SDDL及拒绝remote pipe连接。Pinned证据见[Research](ARCHITECTURE_RESEARCH.md)。Windows实现预计需要小范围平台包，必须在正式实施授权后引入与审查，本轮未加依赖。

| 选择 | 类型/Go复杂度 | 流、大消息、背压 | 取消/重连/多client | 演进/维护结论 |
|---|---|---|---|---|
| 自定义帧 over UDS/npipe | DTO可强类型，framing/dispatch全自担 | 全双工，所有限制自建 | 全部语义自建 | 自定义协议负担高，不选 |
| 裸JSON-RPC2 | Go简单，schema仍需单独维护 | 双向request可用；没有内建可靠事件流 | cancel/deadline/replay/幂等需扩展 | LC已有LSP/MCP可保留，不扩成Host主协议 |
| HTTP+JSON+NDJSON | stdlib+显式DTO/schema；易诊断 | unary与server stream足够；PTY输入独立请求 | HTTP取消辅助，业务取消/幂等独立；自然多连接 | **选择**；现有Go/Wails桥适合 |
| gRPC | protobuf生成强；新IDL和工具链 | HTTP2流控与bidi成熟；仍要业务限额 | deadlines较标准；不能自动恢复副作用 | 技术可行，当前收益不足 |
| Connect | net/http+protobuf；比gRPC轻 | server-stream可HTTP1.1，真正bidi需HTTP2 | 有规范错误/timeout；应用仍需状态恢复 | 暂不承担IDL迁移 |
| stdio子进程 | 最简单 | 一父一子，不自然多client | EOF容易绑定宿主退出 | 适合MCP子服务，非独立Daemon入口 |

可观测性来自稳定方法ID、错误码、correlation和receipt，不依赖HTTP服务公开端口。Desktop WebView不直接访问UDS/npipe；Desktop Go bridge持有Host Client，UI只有白名单Wails方法。

## 2. 端点与请求框架

候选路由如下，最终以单一方法规范生成handler/client/schema与测试：

```text
POST /host/handshake
POST /host/v1/workspaces/open
POST /host/v1/executions/start
POST /host/v1/executions/cancel
GET  /host/v1/commands/{commandId}
GET  /host/v1/sessions/{id}/snapshot
GET  /host/v1/sessions/{id}/events?cursor=opaque
POST /host/v1/permissions/respond
```

每个workspace请求都由已认证principal绑定scope；路由ID不是授权。无自动重定向、无proxy-from-environment、无TCP fallback。Host header只接受协议固定值；拒绝浏览器跨源入口，不用CORS代替认证。Authorization header不进入日志或URL；stream同样每次连接认证。

mutation带业务 `commandNamespace/commandId`、preconditions与requiredCapabilities；HTTP `requestId`仅用于一次传输诊断。同commandId+同意图返回原receipt；相同ID不同内容拒绝。所有非幂等动作不用GET或无回执notification。

## 3. Handshake 与 discovery

```json
{
  "client": {"id":"registered-client-id","name":"LumenCortex Desktop","productVersion":"<actual>"},
  "hostApi": {"major":1,"minor":0},
  "wireProtocol": {"major":1,"minor":0},
  "requiredCapabilities":["execution.start.v1","events.session.resume.v1"],
  "optionalCapabilities":["terminal.attach.v1","plugins.declarative.v1"]
}
```

认证不依赖自报的client.id/name；它们必须与服务端授权记录匹配。响应包含negotiated版本、产品build身份、serverInstanceId、可用功能、限制和deprecated清单。不返回store路径/credential；unknown required capability拒绝，optional返回unsupported。serverInstanceId每次Daemon重启变化，用于失效临时handle，不让持久Session身份变化。

兼容major不匹配返回 `VERSION_INCOMPATIBLE` 和支持范围，不尝试用旧schema猜新权限语义。产品版本统一是发行规则，不等于技术上拒绝每个不同patch客户端；灰度升级窗口由Host/Wire兼容承诺覆盖。

## 4. 事件 envelope 与游标

```json
{
  "schemaVersion":1,
  "id":"event-id",
  "type":"execution.changed",
  "scope":{"workspaceId":"workspace-id","sessionId":"session-id"},
  "runId":"run-id",
  "sessionEpoch":"42",
  "cursor":"opaque-bound-cursor",
  "sequence":"17",
  "reliability":"durable",
  "compatibility":"optional",
  "resourceRevision":"opaque-revision",
  "data":{"resource":"execution","change":"invalidated"}
}
```

Cursor是传输恢复位置，不是权限或业务状态版本。封装绑定workspace、数据库incarnation、Session、filter与schema，不能串workspace、套到重建DB或改过滤器重用。数据库incarnation需要在现有state元数据/迁移中明确持久身份，不能用Daemon每次启动的instance替代，否则无法跨正常重启重放。现有Core只提供uint64 cursor；该外层绑定属于新增接缝。

64位cursor/sequence/epoch在wire使用十进制字符串或完全opaque字符串，避免JS Number精度丢失。当前Go中的值语义保持。

### 三类流

1. **durable metadata notification**：原EventStore支持的已保留Session事件，至少一次交付、按cursor去重，过期显式reset。对UI主要表示“资源变化，请刷新”，不假设全部业务状态可从事件重建。
2. **live progress**：LLM delta/tool output/diagnostics等可丢内容；`reliability=live`，无durable ACK承诺。重连从消息、Job result、状态API恢复已持久结果，不能补造丢字。
3. **resource byte stream**：PTY输出、日志/文件分块；有resource generation和独立byte offset，有界ring越界返回gap。不是全局EventStore，也不能向cognitive memory自动灌入。

## 5. 重连算法与快照一致性

客户端建立授权订阅→开始缓存有界live通知→取权威资源snapshot与历史事件高水位→重放至高水位→按事件ID/cursor去重→对受影响资源再读→切换live。cursor过期或scope不匹配，先清除该scope的投影，再完整重读；删除/revoke不可由旧snapshot复活。

**v1选择收敛模型，不承诺原子snapshot+delta。** 当前`GetRunSnapshot`不是原子截面。Facade返回数据库资源的revision/epoch和单独observed runtime状态，不能把活跃map包装成持久事实。`resourceRevision`仅用于相等性/CAS，不排序。每资源只允许一个正在进行的刷新；期间收到失效通知则标dirty，结束后再读；连接/授权/view generation变化时丢弃旧响应。仅以后明确提供单调projectionVersion的资源才可比较版本大小。订阅有gap或persistence failure则明确degraded并恢复，不静默前进。需要精确delta reducer的后续接口须先实现事务内projection revision与watermark的真实一致性门禁。

当前eventBus仅在Engine内通知。为了覆盖直接Core/Embedded的另一Engine写入和未与事件原子提交的领域更新，活跃订阅必须增加有预算的周期权威状态再核验（建议默认5秒调度一次、按workspace合并与分页），并在重连/重新聚焦时立即再核验。不能只比较事件水位，也要核对当前关注资源及列表成员；bus安静不证明状态未变。大集合按预算分批，承诺写入静止且服务可用时最终收敛，不承诺所有资源5秒内强一致。外部owner的内存Run不可观测时显示foreign-owner/unknown，不显示idle；危险命令总由当前Core状态重验。此再核验能力尚需实现，HP-G07/08须使用第二Engine写同Store且不触发本bus的fixture。

恢复位置推进与Task ACK/approval response分开：收到通知不能确认结果已消费。未知optional通知可推进received cursor并刷新资源；未知required消息不得声称已经处理，须resync或禁用对应功能。

## 6. 取消、期限、背压

HTTP断开取消的是本请求等待/订阅/未交接的准入。已提交Run只能通过独立授权cancel、deadline、revoke、shutdown等Core语义终止。若响应丢失，查询原commandId；不生成新ID自动重试。

建议初版每条控制消息最大1MiB，单连接事件缓存按条数与序列化字节双重限制（候选1,024条/8MiB）；daemon再有总stream预算。限额是待实施fixture冻结的设计默认，不是现有能力测量。已有文件读上限4MiB保留，走专门受权文件响应；较大物件显式拒绝或分块，不能靠增大所有RPC上限。

慢client不能阻塞Run事件生产：队列溢出发送可行的gap控制或关闭stream，客户端按最后**已确认接收**cursor重连。应用队列、序列化批次、单次write上限、连接数和允许的传输缓冲上界纳入预算；HTTP write deadline只管本连接。没有应用ACK时不能精确知道已交付网络字节，服务端Write成功不算client已收到；恢复位置以客户端实际解析并保存的cursor为准。不能为避免掉事件把所有输出无限落磁盘。

PTY input使用独占controller lease、generation及单调input sequence。写入确认不等于shell副作用完成；断线未知input不得自动重送。resize可设计幂等；输出observer不获取输入权。双向需求以独立unary输入和server stream满足，不额外维护WebSocket协议。

## 7. 本轮可行性结果与未验证项

macOS Go1.26.5标准库小程序在私有UDS上验证HTTP准入回执、增量NDJSON、取消订阅、合成服务worker继续存活、body limit、显式cancel与清理，共7断言PASS/exit0。没有TCP、没有生产依赖，临时目录已清理。

这不证明LC的准入事务、认证、peer UID、持久幂等、事件一致性或Daemon crash恢复已经实现。Windows只有go-winio/Docker实际源码可行性证据，没有native运行实证；Windows正式enable需HP-G18。

