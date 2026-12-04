# Git 信任边界：防御行为证据与 Neon 交接

**状态：`PARTIAL_EVIDENCE_PENDING_NEON`。** 本切片未改 Git、Snapshot、Verifier 或 sandbox 生产代码。未发现需要修改这些路径的新反例，也未签发 Git 安全通过。

`TestSolGateGitInertControlBoundary` 用固定任务夹具创建临时仓，在真实工具入口验证普通文件可写、`write_file`／`edit_file`／`bash` 不可修改 Git 配置，拒绝不是基础设施异常，并对比 `.git` 全树的内容与 inode。随后控制平面给源配置加入一个没有可执行语义的键：宿主 Git 实际读取的控制视图不含该键；捕获、恢复、HEAD 检查仍成功；正常文件进入恢复结果，临时控制视图清理。结果见 [定向 Race 原始日志](raw/targeted-final.txt)。

代码走查：`exp002r/gittrust.go:94` 创建独立 Git 控制视图，只复制允许的 Git 数据，在临时目录生成可信配置；`snapshot.go` 的捕获及 `queryGitHeadAndTree` 使用该视图。`executor.go` 的 Verifier 执行与收尾 HEAD 检查分离；`corpus.go` 的初始 Git 操作针对控制平面创建的任务仓。`cmd/exp002r-runner/main.go` 中 `runGitIsolated` 的调用位于旧离线配对自检：base 由 harness 创建，分支由 base 拷贝，补丁与校验器是固定夹具，不会接收 Stage 1 Agent 的仓库。走查结论不是对所有分支的独立行为签发。

## 可运行的防御复验

在绑定候选的独立 checkout 中，以无敏感数据、无凭据、禁止外网的临时环境运行：

```sh
GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local go test -race -count=1 -v \
  -run '^Test(SolGateGitInertControlBoundary|GitTrust_MaterializeRefusesPreexistingGitDir|OpusFinalSnapshot_Holds_.*)$' \
  ./internal/cogevo/exp002r
```

Neon 应分别给出工具权限、控制视图、捕获/恢复、状态与差异、Verifier 前后元数据、清理和离线 runner 边界的独立结论。验收要有真实调用的行为证据；不能用局部函数断言或静态路径约束代替。此轮未运行涉及宿主命令执行的原始 Git 探针；未改原始测试或其断言，未把排除项算作 PASS。惰性键只证明宿主 Git 观察到的配置来源，不等价于对所有宿主执行路径的零执行证明。若无法在边界内取得独立行为证据，`OPUS-FINAL-SNAPSHOT-01` 及 Gate A 继续保持未签发。
