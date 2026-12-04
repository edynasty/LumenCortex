# Gate A / Gate B 分离裁决（实施方，不代签独立验收）

| 门禁 | 当前裁决 | 尚缺 |
|---|---|---|
| **A — 本地工程冻结** | `NOT_SIGNED_PENDING_INDEPENDENT_REVERIFY` | Opus 独立关闭 `SOL-BUDGET-01`；Neon 独立签发 Git 信任边界。当前惰性对照是部分行为证据，不证明所有宿主执行路径。保留 Lifecycle、Verifier、Snapshot 与账务回归要求。 |
| **B — 独立 Provider Preflight** | `LOCAL_CONTRACT_VERIFIED_ON_FIXTURES_ONLINE_BLOCKED` | 候选变更须由 Opus 定向复验；取得以下外部证据、接入可信准入配置并独立验收，然后才可申请 Owner 单独批准。不能用格式正确的授权文件解锁。 |
| **SYS-01 / Stage 1 live** | `OPEN_HARD_LOCKED` / `NOT_READY` | 真实计量合同、认证 TLS、唯一真实路由、覆盖完整 Stage 1 请求空间的可信请求/费用上界、持久预算/停机、真正的 live runner、独立工程验收、Owner G4。Stage 1 恢复继续禁用。 |

## Gate B 外部前置

1. 权威路由证据：真实目标 URL、TLS 信任与身份、指定 DeepSeek V4.1 Flash 渠道及模型锁定，证明网关不重试、不切渠道、不 fallback；响应中的模型或渠道字符串不单独构成证明。实际透传 `thinking.type=disabled`、关闭流式，保留完整公开工具往返。
2. 两笔自身的可执行费用合同：确认完整输入的分词/包装开销、输出 ≤256、缓存与额外计费维度、错误/超时计费规则、请求 ID 与账单对账办法、每笔与合计可信上界。不得用价格目录、字节近似、两笔事后账单或 $15 本地阈值替代。
3. 可信控制平面将上述证据、审核过的实际二进制及 Commit/Tree、冻结配置与请求模板、授权 ID/有效期写入固定的准入和单次消费域；在独立验收后，由 Owner 单独书面批准。当前公开 CLI 没有该配置源；历史端点没有例外。不得直连或临时绕过安全代理取证。

两笔验证可独立于完整 SYS-01 建设，不依赖 Stage 1 live runner；它仍须先取得自身上界，不能先花费再反推。即使两笔成功，也不能证明完整 Stage 1 的最坏账单。本轮保持 `EXP-002-R=NOT_READY`、`AllowPaidNetwork=false`、`StatisticalClaimAllowed=false`、生产集成 `BLOCKED`。未变更 Carbon 已通过的科学契约，不重新签发科学结论。
