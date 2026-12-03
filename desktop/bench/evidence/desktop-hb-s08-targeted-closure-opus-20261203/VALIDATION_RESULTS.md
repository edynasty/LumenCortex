# 验证结果 · Round 5 定向整改（Opus，实施者自验）

全部由本轮实施者运行，不是独立结果，也不是全量回归。Go 通过临时 modfile 把 Core 解析到 `wt/core-hb-s08-consumer-9ccc200`（HEAD `9ccc2007`，干净）。工具链 go1.26.5 darwin/arm64，Node v24.20.0。原样探针是 Opus Round 5 审核提交 `02f1d28d` 中文件的逐字节副本（哈希见日志与 `SHA256SUMS`）：Go 探针以 `go test -overlay` 注入，TS 探针放在被忽略的 `frontend/test-results/`；仓库文件未改动。

日志 02/03 运行在提交前的工作树上；该工作树与生产候选 `3170af81`（tree `2a0a5f73`）内容相同。之后只改了 `direct-allowlist.json` 的 reason 文本（随后重跑 allowlist，见日志 02 末段）和 `DT04_IMPLEMENTATION_RECORD.md`。

| 日志 | 内容 | 结果 |
|---|---|---|
| `01-baseline-975a1a51-repro.log` | 基线上的原 Opus 探针 | D01：1 失败 / 3 通过（`.env` 被删）；A01：2 失败 / 1 通过。退出码均为 1，红灯成立 |
| `02-go-after-fix.log` | `go vet`；根包全量 race；backend 定向 race；原样 Go 探针 | vet 退出 0。backend 定向（`TestR5\|TestR4\|TestR3E\|Worktree\|Delete\|Cleanup\|Inspect\|HostAdapter\|P1C`）34/34。根包首轮 64 通过 / 1 失败：`TestHostDirectAllowlist` 自身启动的 `go list` 子进程没有继承 `-modfile`，解析不到 Core，属于环境问题；以 `GOFLAGS=-modfile` 重跑根包全量 65/65（含 `TestHostDirectAllowlist`、`TestHostBaselineWailsBindings`、`TestHostBaselineManifestsListTheSameBindings`）。改动 allowlist reason 后再跑 `TestHost(DirectAllowlist\|Baseline)` 11/11。历史 Go 探针 3/3；D01 原探针 4/4；Round 4 Delete 原探针失败（第 30 行与基线相同，第 37 行为本轮协议变化） |
| `03-frontend-after-fix.log` | `tsc`；受影响套件；原样 TS 探针 | `tsc` 退出 0。`src/app src/components/{sessions,thread,worktree,review,scm} src/components/ide/checkout-endpoint.test.ts src/lib`：104 个文件 733/733。A01 原探针 3/3。历史 TS 探针 15/15。Round 4 TS 原探针 10/11（`NOT_SUPPORTED` 旧接口断言，与基线相同） |
| `04-core-cr19-residual-window.log` | CR-19 补充探针 | 预期失败（退出码 1）：Desktop 全部检查之后写入的 `.env` 仍被 Core 删除 |
| `05-pulseinbox-flake.log` | `PulseInbox.test.tsx`（未改动） | 基线源码与候选各重复 5 次，10/10 通过 |

## 原样探针汇总

- 历史 6 份：18/18（Go 3 + TS 15）。
- Round 4 三份：10/12，与基线计数相同。失败的两项均为旧接口断言（字符串 `NOT_SUPPORTED`、裸 `ErrDeleteTargetStale`）。另外 Delete 探针第 37 行因 D01 协议变化新增失败；它与第 30 行同属一个测试函数，所以计数不变。不计 PASS。
- Opus Round 5 两份：7/7（D01 4、A01 3）。D01 探针本身不做重读，修复后它的 Delete 由「确认未经重读」拒绝；「重读看到漂移即拒绝」由仓库内 `TestR5DeleteRefusesIgnoredFileSeenByRereadBeforeDispatch` 证明。

## 不稳定测试说明

开发期间未记日志的运行里，`PulseInbox.test.tsx` 的「closes on Escape, then hands the focus back」各失败过一次：基线源码 3 次中 1 次，候选的一次宽范围运行中 1 次。该文件不在本轮改动里，日志 03 的套件运行和日志 05 的 10 次单独运行均通过。判定为既有的间歇失败，未处理。

## 未运行

全量 Go/Vitest/Playwright、WKWebView/原生包、TB2、付费模型、跨 Core 实例回放。
