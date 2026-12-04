# GITTRUST 切片：宿主 Git 控制平面隔离（`OPUS-FINAL-SNAPSHOT-01/02`）

> 以下第 1–9 节为切片代理 `GitTrustFix` 的英文自述原文，逐字保留；其中 `/tmp/...` 原始文件已复制到 `../raw/gittrust/`。第 10 节为集成方补注（中文）。

All four owned Opus Red probes now pass: host git never reads the agent's `.git` as configuration, and the agent can no longer write into `.git`. The full race run still fails, but only on the 6 Red probes owned by other slices, which also fail on the baseline.

## 1. Commit
- **Commit** `75292ccb03287cce181a5c109e47107fdf0c290b`, **tree** `a6cfa4f4d01ac18d7f4418a72f6f665f05dda20a`, on `fix/exp002r-ofx-gittrust`. 6 files, +840/−93.
- **Files:**
  - new `gittrust.go` +287
  - new `gittrust_test.go` +487
  - `snapshot.go` +19/−73
  - `corpus.go` +29/−16
  - `tools.go` +13/−4
  - `sandbox.go` +5

## 2. Design
- **L2, the primary boundary.**
  - Every host git process in `exp002r` goes through `runTrustedGit`. Its environment is fully pinned: PATH, a temp HOME/XDG, `GIT_CONFIG_GLOBAL=/dev/null`, system config off, `GIT_ATTR_NOSYSTEM=1`, no terminal prompt. Every call adds `--no-optional-locks -c core.fsmonitor=false -c core.hooksPath=/dev/null -c core.untrackedCache=false -c protocol.allow=never`.
  - Queries on any workspace the agent can write go through `openGitControlView`. It builds a fresh temp `GIT_DIR` with a constant harness config (hooks, fsmonitor, split index, sparse and submodule recursion all off). Only HEAD, index, refs, packed-refs, `objects` (not `objects/info`) and `info/exclude` are copied in. Git runs with `GIT_DIR`, `GIT_WORK_TREE` and `GIT_INDEX_FILE` set explicitly, plus `GIT_NO_REPLACE_OBJECTS=1`; status also uses `--ignore-submodules=all`.
  - The whole `.git` tree is walked without following links. Any symlink, hardlink (nlink>1), FIFO/device, `.git` that is a file or symlink, or a foreign control file fails closed. Control files are matched case-insensitively: `commondir`, `gitdir`, `config.worktree`, `sharedindex.*`, `objects/info/(http-)alternates`, `modules/`, `worktrees/`.
  - `ignorecase` is not read from the agent's config; it is probed by checking whether `.GIT` and `.git` are the same file.
- **SNAPSHOT-02.** The `.git` backup and the per-arm restore use the same fail-closed copy. Writes use `O_EXCL|O_NOFOLLOW`, and each source file is re-checked after opening it.
- **Materialize.** Refuses a destination that already has `.git`. Refuses symlinks, special files and `.git`-named entries in the corpus. Runs `git init` in place, then names the repo explicitly for every later call.
- **L1, defence in depth.**
  - `write_file` and `edit_file` refuse any path component that is `.git`, compared case-insensitively and with HFS+-ignorable code points removed. `read_file` still works.
  - Seatbelt adds `(deny file-write* (subpath "<wsReal>/.git"))` after the workspace allow rule.
  - I denied the whole `.git` rather than a list of control files, because your FYI said the agent has no usable git in the sandbox. That removes the reason to keep agent `git add/commit` working, and the whole-directory rule also blocks hardlinking any `.git` file.
- **Trust model.** Only these are trusted: harness code, the frozen corpus, system git and its templates, and the temp directories the harness creates. Everything under a workspace, including its `.git`, is untrusted data. The hard guarantee comes from L2 alone; the L2-only tests below prove it.
- **Residual limits:**
  - The `.git` backup is still not hash-bound (Opus §7 is unchanged).
  - Junk the agent leaves in `.git` makes capture fail closed, which aborts the run. This is the same behaviour as the existing worktree-symlink rule (S1-F07), and L1 now blocks the agent path to it.
  - Host git itself, from the host PATH, is trusted.

## 3. RED→GREEN
Raw logs are in `/tmp/exp002r-fix/gittrust/`: `red-before.txt`, `red-after.txt`, `opus-snapshot-after.txt`.

| Probe | Before | After |
|---|---|---|
| `Red_AgentToolsCanRewriteGitConfig` | `write_file ok=true`, bash append `exit=0` | write_file refused (policy violation); bash `exit=1`, ".git/config: Operation not permitted"; outside-workspace contrast still denied |
| `Red_HostGitExecutesAgentFsmonitor` | `capture=4 restore=2` | `capture=0 restore=0` |
| `Red_EndToEndPreforkFsmonitorHostExec` | forked_eligible, 3 arms, 16 host executions | forked_eligible, 3 arms, `requests=4`, 0 host executions |
| `Red_GitDirSymlinkReplicatedIntoArms` | both arms got the shared link | kernel denies `ln` (".git/opus_shared: Operation not permitted"); without that, capture would refuse the link |

## 4. New tests (`gittrust_test.go`)
- **`TestGitTrust_L2HostGitNeverExecutesAgentGitConfig`**, 21 vectors, all controls bypassed by writing straight into `.git` from the test.
  - **Vectors:** fsmonitor; include/includeIf; filter and diff drivers via attributes; hooks and hooksPath; other command-running keys plus a `core.worktree` redirect; a submodule gitlink whose nested config is hostile; commondir and `COMMONDIR`; gitdir; `config.worktree`; alternates and http-alternates; sharedindex; `modules/`; `worktrees/`; a symlink inside `.git`; a symlinked refs dir; a hardlink; a FIFO; `.git` replaced by a symlink; `.git` replaced by a gitfile.
  - **Phases:** each vector runs at prefork capture+restore, at the post-arm HEAD/tree query, and on restore from a tampered backup. The marker stays at 0 every time. Each vector is either ignored with correct HEAD/tree or refused fail-closed.
  - **Live canaries:** the 6 config vectors first run once under the old trust model, and the marker fires there. This proves each planted command really would have run.
- **`TestGitTrust_MaterializeRefusesPreexistingGitDir`**: a reused work root with a hostile `.git` is refused, marker 0.
- **`TestGitTrust_L1AgentToolsCannotReachGitControlPlane`**:
  - `write_file` and `edit_file` × 16 path variants, plus symlinked-dir, symlinked-file and hardlink aliases: all refused.
  - 34 sandboxed bash forms (builtins, a `cd` chain, `exec mv/ln/ln -s/chmod/rm/mkdir/cat`, `exec python3` open/rename/replace/symlink/link/unlink/mkfifo) and a write through a worktree symlink to `.git`: all kernel-denied with the target path in the error, never a fork error. The `.git` tree stays byte- and inode-identical throughout. Then capture, restore and query run with marker 0.
- **`TestGitTrust_EndToEndL2AloneHoldsWhenAgentConfigLands`**: on the real executor path the hostile config lands in the prefork `.git` mid-turn. Result: forked_eligible, 3 arms, every `FinalGitHead` set, 0 host executions.

## 5. Holds
All Opus `Holds_*` probes pass unchanged; I inverted none. `backup_git_dir_not_hash_bound` still holds because the copy is still verbatim for regular files. Arms vs backup: byte differences `[]`. The arm now has 66 objects instead of the 68 Opus recorded, because host `write-tree` no longer writes tree objects into the workspace `.git`.

## 6. Changed existing tests and docs
None. The corpus G3 test passes, so all 20 initial commit SHAs and the 123-file MANIFEST are unchanged.

## 7. Hash and identity changes
None. No tool descriptions, request fields or ModelConfig changed, so ToolSchemasSHA256 is unchanged.

## 8. Final checks (`final-checks.txt`)
- `gofmt -l internal/cogevo`: no output, exit 0.
- `go vet ./internal/cogevo/...`: exit 0.
- `go test -race -count=1`:
  - `cmd/exp002r-runner`: `ok … 19.588s`.
  - `exp002r`: `FAIL … 215.129s`. The failures are exactly the other slices' 6 Red probes, which also fail in `/tmp/exp002r-fix/red-baseline.txt`:
    - Budget: `DeletedLedgerSilentlyResetsBudget`.
    - Lifecycle: `ArmDeadline…` and `BranchTokenCap…`.
    - Sandbox: `DescribedWorkspacePath`, `ForkDenial` and `ThinkingModeRoundTrip`.

## 9. Host git and exec call sites, and open issues

| Site | Purpose | Input | Trust | Hardening |
|---|---|---|---|---|
| `corpus.go:178` | `git init -b main` | fresh destination, cwd | harness (destination must have no `.git`) | `runTrustedGit` + pinned env |
| `corpus.go:183` (config ×2, `add -A`, commit, rev-parse) | materialize | destination `.git` written by the harness | harness | explicit `GIT_DIR`/`GIT_WORK_TREE` + `runTrustedGit` |
| `snapshot.go:235-247` | capture HEAD, write-tree, branch, status | prefork workspace | agent | control view |
| `snapshot.go:254` / `:480` | backup / restore copy (no exec) | prefork `.git` / backup | agent / harness | fail-closed copy |
| `snapshot.go:562` → `:577` | restore HEAD/tree check | arm workspace | agent data | control view |
| `executor.go:926` → `queryGitHeadAndTree` | post-arm `FinalGitHead` | arm workspace after the run | agent | control view (I did not change the call site) |
| `gittrust.go:76` | the only `exec` of git in `exp002r` | — | — | — |
| `python_environment.go:105,111` | python version, `sw_vers` | fixed binaries | harness | not git |
| sandboxed bash and verifier (`posix_spawn`) | — | — | — | inside Seatbelt |
| `runner/main.go:1435` (`runGitIsolated`) and `:1455` (python verifier) | offline dry-run fixtures | repos the runner creates itself; no agent | harness only | not changed (outside my files) |

**Open issues for you to decide or integrate:**
- **Runner git (`main.go:1435`)** reaches no agent content, but it has no explicit `GIT_DIR`, so a missing `.git` would let git discover a parent repo. It could be switched to `runTrustedGit` if you want one code path; the runner is outside my files, so I left it.
- **Tool-error wording:** `write_file`/`edit_file` refusals now say ".git is read-only to agent tools". The tool descriptions are unchanged. If the sandbox slice is revising those descriptions anyway, it could mention that `.git` is read-only.
- **Seatbelt rule placement:** my deny line goes after the workspace allow block in `BuildAgentSeatbeltProfile`. If another slice edits that function, that line must stay after the allow, because the last matching rule wins.

**Observed Seatbelt behaviour (APFS, case-insensitive):**
- Literal and subpath rules also matched case variants, including names that did not exist yet: `.GIT/config`, `.Git/CONFIG`, `.git/COMMONDIR`.
- Under whole-`.git` deny, hardlinking any `.git` file into the worktree is denied (`ln .GIT/HEAD hl_alias`); earlier, with only specific files denied, linking an undenied `.git` file was allowed.
- Renaming `.git` (via `mv` or Python), replacing `config` by rename or symlink, chmod, unlink and `rm -rf .git` are all EPERM.
- Writing through a worktree symlink that points at `.git` is denied, because Seatbelt checks the resolved path.
- A plain `cat x >> .git/config` (without `exec`) fails with a fork denial rather than a file denial, which is why the test uses `exec` forms.

## 10. 集成方补注（2026-12-04）

- **第 9 节“Runner git”未改**：`cmd/exp002r-runner/main.go` 的 `runGitIsolated` 只操作 runner 自己为离线演练新建的仓库，不接触任何 Agent 内容；没有 Finding 要求改动它。记为非阻塞项，不在本轮处理。
- **金丝雀时序缺陷（已修，`1dabb8b8`）**：集成分支 `7d280dfb` 的全量 `-race` 运行中，`TestGitTrust_L2HostGitNeverExecutesAgentGitConfig/hooks_and_hooksPath` 失败一次（`canary not live`，`raw/gittrust/full-race-hooks-canary-flake.txt`）。原因：旧信任模型下的 `git status` 只有在索引条目的 stat 信息过期，或文件 mtime 不早于索引写入时间（racily clean）时，才重写索引并触发 `post-index-change` 钩子。物化时文件与索引通常几乎同时写入，条目处于 racy 状态，钩子触发；索引写入明显晚于文件时（推断为当时负载所致，未测量）条目不 racy，钩子不触发，存活性前置检查失败。这不是宿主执行了 Agent 命令（标记计数始终为 0）。
  - 修复：该向量在有工作区的阶段把一个未修改的已跟踪文件（`src/ledger.py`）的 mtime 前移 1 小时，使 `git status` 必然重写索引。
  - 定向探针（未提交，原文 `raw/gittrust/gt_hooks_canary_probe_test.go.txt`）：先把索引刷新为非 racy 状态再种植钩子；修复前 FAIL（`raw/gittrust/probe-red.txt`），修复后 PASS（`probe-green.txt`）。
  - `TestGitTrust_*` `-race -count=3` 全部通过（`raw/gittrust/gittrust-count3.txt`）；`1dabb8b8` 全量 `-race` 通过（`raw/final/full-race-1dabb8b8.txt`）。