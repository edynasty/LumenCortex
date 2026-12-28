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

`Engine.assembleTools` 将同一呈现策略用于配置的服务和当回合获准的 ClientMCP 工具。`StepTools` → `discloseMCP` 先过滤授权。默认即使只有一个 MCP 工具也按需披露；仅在选择器获准且有可选项时提供本地 `select_mcp`。`features.mcpDirect: true` 或宿主、工作流给出非 nil 允许列表时，直出获准原生工具；空列表不提供工具，拒绝选择器不会自动改为直出。执行不经通用代理：权限、快照、图像与回放均绑定原生工具名。

`selectMCP` 在本地检索名称和描述，按原生名称排序。偏移后剩余 $n$ 项；$t_j$ 为按注册权限呈现的规格，$P$ 为换页前实际发送的 MCP 规格，$R_k$ 为前 $k$ 项名称及有后页时游标的 JSON 回执字符串，$S$ 为 `Loop.Run` 扣除预留后的单调用份额。$E(x)$ 为 `window.Estimate(x)`，单位是本地估算值而非上游 BPE。`stepRoom` 已扣除旧页：

$$G_k=\max\left(0,\sum_{j=1}^k E(t_j)-\sum_{p\in P} E(p)\right),\qquad k^*=\max\big(\{0\}\cup\{1\le k\le\min(6,n):G_k+E(R_k)\le S\}\big).$$

零表示工具报错，保留原页。仅从同批份额预留净增长 $G_{k^*}$。每步最多一次成功选页，**下一步**替换本次运行的选择。`stepOffer` 重新检查可见性；Resume 不从历史恢复授权。`projectRows` 按实际候选工具切片计 $B_{tools}=E(\text{presentStepTools}(\ldots))$。换页付出一轮发现和前缀复用代价，换取有限的空闲开销；不换页时无需重复选择。

## 实现原理
Capability Registry 描述工具，不替代权限系统。MCP Manager 管理按需启动、并发、超时、空闲关闭和错误状态；调用仍经过统一权限门禁。
