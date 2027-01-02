# 文档编写与维护规范

English: [documentation-guide.md](documentation-guide.md)

本文规定 `edynasty/LumenCortex` 单仓库文档的分层结构、权威边界、脱敏要求与维护规范，避免四类常见工程失控：

1. `README.md` 演变为无结构的设计堆积；
2. 能力宣称超前于源码与测试证据；
3. 同一行为在多份文档中重复抄写或口径冲突；
4. 本机绝对路径、用户名、私网域名或密钥进入公开仓库。

## 6 层文档工程体系

1. **第 1 层 · 入口与规范**（`README*.md`、`desktop/README.md`、`AGENTS.md`）：介绍项目定位、主要能力、安装运行方式与协作守则；不堆积长篇数据模型或评测日志。
2. **第 2 层 · 系统架构**（`docs/architecture/`、`docs/diagrams/`、`docs/assets/architecture/`）：说明总体架构、组件拓扑、执行流程与工程原则；Desktop 侧对称维护在 `desktop/docs/`（总索引见 [`desktop/docs/README.md`](../../desktop/docs/README.md)）。
3. **第 3 层 · 规范与参考**（`docs/reference/`、`docs/harness/`、`docs/cognitive-core/`，以及固定在 `docs/` 根目录的 `embed.go`、`lumencortex.schema.json`、`configuration-example.md`）：说明精确契约、API、Schema、安全边界与公式定义。
4. **第 4 层 · 验证与治理**（`docs/operations/`、`benchmarks/`）：回答“哪些能力真正经过代码与测试证明、还有哪些已知限制”，并与文档规范一起维护。
5. **第 5 层 · 决策与推演**（`docs/adr/`、`docs/design-reasoning/`）：记录架构决策（ADR）与设计推理语料（DR），避免反复争论。
6. **第 6 层 · 历史归档**（`docs/archive/`、`docs/reports/`、`docs/reviews/`、`docs/chat-archives/`、`bench/evidence/`）：保存退役设计、带日期的阶段报告、正式审计报告、脱敏对话语料与历史证据包；一律标注为历史非规范资料，不得反向覆盖现行规范，且不在 `docs/reviews/` 中镜像复制 `bench/evidence/`。

## 单一权威来源（SSoT）

| 问题 | 权威文档 |
|---|---|
| 系统是什么 | [`docs/architecture/system-overview.zh-CN.md`](../architecture/system-overview.zh-CN.md) |
| 整体架构与拓扑图 | [`docs/architecture/architecture.zh-CN.md`](../architecture/architecture.zh-CN.md)、[`architecture-diagrams.zh-CN.md`](../architecture/architecture-diagrams.zh-CN.md) |
| 一次 Run 如何执行 | [`docs/architecture/execution-flow.zh-CN.md`](../architecture/execution-flow.zh-CN.md)、[`docs/reference/agent-runtime.zh-CN.md`](../reference/agent-runtime.zh-CN.md) |
| Provider、角色链与推理强度 | [`docs/reference/go-provider.zh-CN.md`](../reference/go-provider.zh-CN.md)、[`ADR-0004`](../adr/0004-m23-model-runtime-decisions.md) |
| Attention Light 上下文检索与预算 | [`docs/reference/attention-light-algorithm.zh-CN.md`](../reference/attention-light-algorithm.zh-CN.md) |
| Workflow 如何约束任务 | [`docs/reference/workflow-contract.zh-CN.md`](../reference/workflow-contract.zh-CN.md) |
| 数据如何持久化 | [`docs/reference/data-model.zh-CN.md`](../reference/data-model.zh-CN.md) |
| 安全边界与宿主契约 | [`docs/reference/security-and-trust.zh-CN.md`](../reference/security-and-trust.zh-CN.md)、[`execution-platform-security.md`](../reference/execution-platform-security.md)、[`host-boundary.zh-CN.md`](../reference/host-boundary.zh-CN.md) |
| Desktop 与 Core 如何协作 | [`desktop/docs/architecture.md`](../../desktop/docs/architecture.md) |
| 哪些能力经过验证、还有哪些限制 | [`docs/operations/go-runtime-evidence.md`](go-runtime-evidence.md)、[`validation.zh-CN.md`](validation.zh-CN.md)、[`standalone-readiness.zh-CN.md`](standalone-readiness.zh-CN.md) |

其他文档应通过相对链接指向权威文档，不要整段复制。

## 公开仓库脱敏门禁

`edynasty/LumenCortex` 为**公开仓库**。提交任何文档、报告、审计记录或语料前必须确认：

- 不包含本机绝对路径（`/Users/<name>/...`）、本机主机名、个人邮箱、私网代理/控制面域名、私网/Tailscale IPv4、真实 API Key/Token/私钥，以及隐藏模型推理内容（`thinking` / `thoughtSignature` / `Echo`）。
- 统一使用中性占位符：`<WORKSPACE_ROOT>`、`<USER_HOME>`、`<LOCAL_HOST>`、`<REDACTED_USER>`、`<REDACTED_ENDPOINT>`、`<REDACTED_PRIVATE_IP>`。
- 单元测试中的人工假凭证（如 `sk-test-...`）必须明显可辨且仅限测试夹具。

## 状态用词规范

- **已实现**：源码已合入 `main`。
- **已验证**：自动化或运行证据覆盖相同执行路径。
- **部分实现**：仍缺少关键能力或平台覆盖。
- **计划中**：仅存在设计。
- **证据不足**：已有代码但缺少要求的真实/平台证明。
- **历史归档**：已退役或带日期快照，不构成当前 `main` 规范。

避免使用“完全安全”“生产就绪”“完全替代”“完整对齐”等无边界表述。

## 修改完成标准（DoD）

- 涉及行为的代码修改须同步更新对应权威文档、验证证据与已知限制；
- 新增或修改容量预算、水位阈值、配额分摊、评分排序、校准与计费公式时，须在同一改动中将闭式方程、变量/单位定义（上游 BPE Token vs 本地校准估算）、边界条件与 Go 函数名同步写入对应 ADR 及中英文第 3 层规范文档；
- 拓扑变化须同步更新 `docs/diagrams/*.mmd` 与 2× 渲染图 `docs/assets/architecture/*.png` 并人工目检；
- 确认相对链接零断链、敏感信息零泄漏。
