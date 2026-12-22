# 独立复验交接 · Round 5 定向整改（Opus 实施）

交给 GPT-6.2 Sol 与 Gemini Neon 做定向独立复验。实施者（Opus）不签署独立 PASS。

| 对象 | 值 |
|---|---|
| 仓库 / 分支 | `edynasty/LumenCortex-Desktop` / `feat/desktop-2.0-hb-s08-targeted-closure-opus` |
| 生产候选 | `3170af81d405e6759393d28a1433185f511e779c`（tree `2a0a5f732fc0933d363223be7a20c203cf4545d2`） |
| 复验范围 | `975a1a51..3170af81`（3 笔提交，14 个文件） |
| Core | `9ccc20075de0f07d472e2d250348a4cb66df616c`（既有独立 PASS 保持） |
| 证据 | 本目录，生产候选之后单独提交 |

## 请重点核对

**D01（`92658142`）。** 调用链：`WorktreeCleanupDialog.run` → `bridge.inspectSessionWorktree` → `Runtime.InspectSessionWorktree` → `bindWorktreeInspection`；然后 `bridge.deleteSession` → `App.DeleteSession` → `DeleteSessionBound` → `deleteSession` → `rereadConfirmation`。
- 观察标记（`worktreeObservationMark`）取于 Core 读取之前；只有签发序号不大于标记的记录才会被比较。一次早于确认的读取既不能验证、也不能作废该确认。
- 漂移删除记录后，后续重读不能让它复活。
- 跨 owner 记录保留 R3-SOL-07 规则（path 不同即作废）。
- 合法流程（检查 → 重读 → 删除）仍恰好一次派发；Delete 仍不直连 Engine（allowlist）。
- 已知不足：重读与 Core 加锁之间的窗口（`CORE_CR19_SUPPLEMENTAL_EVIDENCE.md`）。请不要把它当作 Desktop 缺陷回退，也不要据此认定 CR-19 关闭。

**A01（`87379aea`）。** `useWorkspaceController` 的 `install` / `patch` / `capture`。
- 值写入（快照）与函数写入（补丁）的划分：全部生产写入方已核对（`readWorkspace`、`openSession`、`completeWorktreeCleanup` 的 `bridge.state()` 为值；行补丁、删除剪除、新建会话为函数）。
- 迟到快照重新叠加 `stamp >= seq` 的补丁；`stamp` 取补丁提交时的时钟。
- `keepNewerRows` 按 Core `updatedAt` 解决行冲突；版本未知时沿用补丁。
- 64 个补丁上限与 `snapshotFloor`；owner 切换清空补丁。
- `useAllSessions` 的墓碑与 `liveRevision` 语义：迟到快照不推进 `liveRevision`，删除剪除作为补丁被重新叠加。

## 复现命令

见 `VALIDATION_RESULTS.md` 与各日志开头的命令行。Go 需用临时 modfile 指向 Core `9ccc2007`；根包里的 `TestHostDirectAllowlist` 要用 `GOFLAGS=-modfile=<tmp>`，否则它的 `go list` 子进程解析不到 Core。

## 不应签署

不是 HB-S08 PASS。Gate A 仍为 `PARTIAL_BLOCKED_BY_CORE_DT04_CR19`；Gate B 仍为 `HB_S08_FINAL_GATE_BLOCKED_BY_CORE_DT04_CR18`。未合并 main，未发布，未开启 Round 6，HP-P2 授权不变。
