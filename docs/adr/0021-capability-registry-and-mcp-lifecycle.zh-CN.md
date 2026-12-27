# ADR-0021：能力目录和 MCP 按需生命周期

## 目标
统一展示 Agent 可用的内置工具、LSP 和 MCP 能力，避免 Engine 启动时就启动所有外部服务。

## 决策
- `Engine.Capabilities` 是当前 Run 可用能力的统一视图。
- 能力说明包含来源、权限、可用状态、执行约束和配置要求。
- MCP Server 按需启动，空闲后停止。
- 工具权限由 Server 声明和可信 Host 覆盖配置共同决定。
- 项目 MCP 配置受工作区信任约束。
- 凭据只使用环境变量引用，不保存明文。
- 查询能力目录不应意外启动外部进程。
- Server 崩溃、超时和资源限制必须可观察。

### 请求披露与能力注册分离

大型已注册目录不必占据每次请求。保留原生 `mcp__` 调用，不用通用网关代执行：权限、工作区证据、图像与回放均绑定原工具名。`StepTools` → `discloseMCP` 只在策略、允许/拒绝列表和工作流授权过滤后改变呈现。$T$ 为获准的原生工具规格（按注册权限呈现），$E(x)$ 为 `window.Estimate(x)`，单位是本地估算值而非上游 BPE。`deferMCP` 和 `selectMCP` 使用：

$$D=\mathbf{1}[\text{select\_mcp allowed}]\,\mathbf{1}[|T|>16\ \lor\ \sum_{t\in T} E(t)>4096],\qquad k^*=\max\big(\{0\}\cup\{1\le k\le\min(6,n):\sum_{j=1}^k E(t_j)+E(R_k)\le S\}\big).$$

$D=0$ 保持直接披露，包括恰好达到上限、授权不含 `select_mcp` 的情形。否则本地选择器检索获准的名称与描述，不执行服务端工具。$n$ 为按原生名称排序并跳过偏移后剩余的匹配数，$R_k$ 为前 $k$ 项名称及有后页时游标的 JSON 回执字符串，$S$ 为 `Loop.Run` 扣除预留后的单调用份额。放不下第一项则工具报错，保留原页。规格估算之和从同批份额中预留。每步最多一次成功选页，**下一步**替换本次运行的选择。`stepOffer` 重新检查可见性；Resume 不从历史恢复授权。`projectRows` 按实际候选工具切片计 $B_{tools}=E(\text{presentStepTools}(\ldots))$。换页付出一轮发现和前缀复用代价，换取有限的空闲开销；不换页时无需重复选择。

## 实现原理
Capability Registry 描述工具，不替代权限系统。MCP Manager 管理按需启动、并发、超时、空闲关闭和错误状态；调用仍经过统一权限门禁。
