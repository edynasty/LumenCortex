# EXP-002-R Stage 1 — Neon / Gemini Carbon 独立复审交接

**实现状态：`CANDIDATE_FIXED_PENDING_NEON_CARBON`；实验准入状态：`NOT_READY`。** 只在 `fix/exp002r-stage1-astra-findings`（`wt/exp002r-stage1-astra-fixes`）做本地提交，未推送。`AllowPaidNetwork=false`；`ID-10=PRODUCTION_BLOCKER_OPEN`；未改 Stage 2、共享生产 Core、正式 TB2、冻结题库、Neon 原始分支或历史 audit。没有发起真实 Provider 请求，没有读取 Key，没有申请真实运行。

## 精确复审对象

以下是可独立定位的 Git 对象。最后一行是实际验证的完整**代码候选**；随后只提交报告和证据。交付包的精确 Commit/Tree 由交付消息给出（Git 对象不能在自身正文中包含自己的最终哈希）。唯一独立裁决者是 Owner 指定的两条复审线；三个实现协作者的运行元数据均为 `local/combo/gpt-6.2-sol:high`，不属于独立复审。[冻结工具链、历史锚点和包清单](frozen-baseline.json)。

| 内容 | Commit | Tree |
|---|---|---|
| Neon 原始实施冻结点（只读） | `8abcf46944d1cfc4fd372c354323b6c90959cc7d` | `084f4ae527552e6549a0c168bb273119fe4ecd9c` |
| 原始 S1-F01–F07、14 子项与 57 项只读锚点 | `b735d830ae20d3f21634f2a77b5b24af7f84781f` | `494ade32ef53a6fca6a98f890478587f47368091` |
| C/D/G；硬预留、费用边界、恢复禁用 | `0ffd98cab8983ba0e56d3b566976b91fd838eb5b` | `8a71360aa695fed5f1de3c26724e86259401f49f` |
| E/F + H 的解释器依赖；FD、作业、判题与 ITT 控件 | `99109a228b880deab4e7767594ac0dad62146179` | `9ea7534cdb6a0ea74523fcb802442361a07fc10c` |
| A/B；白名单、协议和公开工具轮反例 | `df5e4c08ace38293feb3184f848a8919d14878fd` | `0b8b9f090406e9d541660069910686e99863a8ac` |
| A/F/H 最终接线、完整快照、模型可见历史、CLI 证据保护 | `13b8df5e68f84d139872cf047d7784207ef1faba` | `47d9c222330a355151e9c0c7bda251f03886b564` |

## 结论与证据索引

- [统一 Finding Register](../../../30-exp002r-stage1-astra-finding-register.md)：原始七个 ID 映射到十四个子项，给出严重性、基线触发、受影响模块、修复 SHA 和自验证。原始报告、失败探针和日志原地保留；[57 项历史 SHA 清单](original-audit.sha256)。
- [公开工具轮与协议 RED](wire-original-red.txt)、[八种反例、递归注入与实际发出请求的结果](wire-joint-green.txt)、[原有协议回归](wire-regression.txt)。两次正常调用不会假定同时执行；调用批次完整，所有臂看到同一个已完成轮。取消后保留真实部分执行记录，不造一条结果。
- [Token 与费用、恢复禁用](BUDGET-AND-RECOVERY.md)：预留、结算、未知和超报四种状态不混淆；只有本地合成计量上界，不存在已证实的供应商 $15 账单封顶。
- [文件描述符、作业隔离、判题和 ITT](PROCESS-AND-VERDICT.md)：分别核验私有启动记录、内核 exec、FD 对象和确切 PID 的退出/清空。有效判负与判题基础设施错误分开。只允许单进程，可使用线程；不把不能运行的多进程作业判成正常完成。
- [旧哈希碰撞与判题混淆 RED](red-snapshot-verdict.txt)、[固定解释器与旧冻结工件的逐题比较](interpreter-v1-comparison.json)。原始 SHA、逻辑 SHA、workspace SHA 和环境指纹分别导出；`read_file` 正文、调用参数、工具输出、任务状态、历史文本不做正则抹除。唯一公开 unittest 助手在产生结果时省略其自身耗时，并只投影结构化 traceback frame 的工作区文件名；不改用户正文。解释器、动态库与 1,900 个标准库源文件/原生扩展固定；不是跨平台可移植性证明。
- [全量竞态原始输出](race-all.txt) · [最终命令和退出码](verification.txt)。`go test -race -count=1 -timeout=420s -v ./internal/cogevo/...` 17 包：13 有测试且通过，4 无测试；未观察到跳过或竞态报告。`go vet ./internal/cogevo/...`、变更 Go 文件的 `gofmt -l`、Python 静态编译与 runner 构建通过。不声称验证整棵 Core 的生产实现。

## 20 题 Mock 与原始工件（不是模型实验）

[新工件 A](stage1-mock-e2e-v3-a.json) · [独立新工件 B](stage1-mock-e2e-v3-b.json) · [逐题原始/候选差分](historical-and-replay-diff.json) · [可执行比较器](compare_replays.py)。

| 指标 | 每一次新运行 |
|---|---:|
| 任务 / 合格分叉 / 未匹配先例 | 20 / 17 / 3 |
| 实验臂 / 有效判对 / 有效判错 | 51 / 45 / 6 |
| 请求（全部为 Mock） | 246 |
| 输入（含缓存） / 其中缓存 / 输出 | 278,125 / 247,865 / 15,744 |
| 总 Token | 293,869 |
| 真实费用 | UNKNOWN；没有供应商账单 |

两个 v3 工件逐题比较：17 个分叉的四种身份均一致，其他 3 题的未匹配状态一致；仅去掉测量的 `effectiveTimeMs`，整个 JSON 对象相等。与 v2 冻结工件逐题比较：题目初始 Git SHA、分叉状态、臂顺序、配对结果与总用量不变；**17/17 逻辑哈希改变**（新身份格式并绑定环境和真实输入），没有回写旧工件。旧实现单变量解释器比较仍为 3.11.9 匹配 17/17，3.14.6 仅匹配 3/17。123 个题库文件、9 个历史锚点与 57 项原审核材料逐项校验。结果不能解释为认知收益或真实模型正确率。

## 独立复审入口

- **Neon**：独立核对 C/D/G 的不变量与恢复拒绝、A/B 的一次完整轮、反例和报告/会话字段、E/F 的启动证据及判题边界。使用新临时 HOME、输出目录和 synthetic fixtures；保留所有负例。
- **Gemini Carbon**：独立核对原注册分母与 ITT，20/17/3、三臂配对和超时/不可判定的分开处理；复查公开文本身份、历史对照与费用界限。不得用两次 v3 相同代替对 v2 冻结工件的逐题核对。
- 两位分别独立署名、保留各自证据与结论，不合并 Finding。当前运行时没有可调度的 Neon 或 Gemini Carbon 身份；未派替代模型冒充，**双审均待执行**。此交接不关闭任何 Finding，不构成真实运行授权。
