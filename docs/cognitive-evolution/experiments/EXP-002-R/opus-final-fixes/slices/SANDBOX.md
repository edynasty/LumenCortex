# SANDBOX 切片：单进程拒绝不参与 $t^*$；工具描述不再声称 `/workspace`（`OPUS-FINAL-SANDBOX-01/02`）

> 以下为切片代理 `SandboxDenialFix` 的英文自述原文，逐字保留；Finding 状态以处置台账 [33](../../../../33-exp002r-opus-final-findings-disposition-ledger.md) 为准（`FIXED_PENDING_REVERIFY`）。文中 `/tmp/exp002r-fix/sandbox/` 下的原始文件已复制到 `../raw/sandbox/`。文中“其他切片的 RED 探针仍失败”指切片分支状态；集成候选 `1dabb8b8` 上全量 `-race` 通过（`../raw/final/full-race-1dabb8b8.txt`）。

Both slice findings are fixed: a single-process sandbox denial can no longer set t*, and the tool descriptions no longer claim a `/workspace` working directory. Both Opus probes for my findings pass or skip as designed, and every Opus sandbox Holds test passes unchanged. The full `-race` run of `exp002r` still fails, but only on the 8 Red probes owned by other slices.

**1. Commit**
- Commit `c129549ca3c915456da1e7a8ab5db72a3cae29ab`, tree `7272162624008bab56ebf8d9f3c827508397bd69`, on `fix/exp002r-ofx-sandbox` (parent 288d0d51).
- Files:
  - `executor.go` +2 −2
  - `protocol_openai.go` +17 −9
  - `protocol_sync_test.go` +24 −1
  - `tools.go` +133 −34
  - new `single_process.go` +367
  - new `single_process_test.go` +104
  - new `single_process_darwin_test.go` +160

**2. Design**
- **Structured classification:** every tool result now carries a `Disposition` and, for policy refusals, a `DispositionReason`. Both are set at each return point from harness state only: argument checks, harness policy decisions, launch evidence and the job's wait status. Output text is never read.
- **Dispositions:**
  - `ok`
  - `domain_failure`: bash job started, was cleaned up, exited normally non-zero, full output, not a policy denial.
  - `tool_operation_failed`: file, recall or precedent tool failed after passing policy checks.
  - `unsupported_capability`: unknown tool, bad arguments or empty command; nothing ran.
  - `sandbox_policy_denied`: sets `BlockedBySandbox`.
  - `sandbox_launch_failure`: payload never started; sets `Infrastructure`.
  - `infrastructure_failure`
  - `timeout`, `canceled`
  - `output_truncated`: non-zero exit with truncated output.
- **Reasons:** `forbidden_reference`, `file_path_policy`, `shell_process_creation_denied`, `child_process_program_denied`, `xcselect_shim_unavailable`.
- **t* rule:** the t* predicate now takes only `Disposition == domain_failure` from a non-read-only bash command. Precedent matching goes through the same gate. The tool runtime is shared, so the rule is the same for prefork and all three arms.
- **Single-process prediction:** before launch, a quote-aware lexer predicts from the command string whether a second process is needed. Commands run exactly as before.
  - **Shell child:** pipes, lists, redirection on a non-`exec` command, `$(...)`, backticks, subshells, `&`, heredocs, comments, `time`, `!`, `command`. It counts as a denial only if exit status is exactly 128 (bash's fork-failure status).
  - **Child-process program:** nested shells, `xargs`, `/usr/bin/time`, `eval`, `source`, `trap`. Any non-zero exit counts.
  - **xcode-select shim:** the command resolves, on the frozen sandbox PATH (pinned Python dir, `/usr/bin`, `/bin`), to an executable that links `libxcselect`. The shim set is computed once per process from file identities (about 1 s, once). Any non-zero exit counts.
  - `exec cmd [redirections]` is treated as one process.
- **Misprediction direction:** the prediction errs towards "may fork", so a denial never becomes domain evidence. The rare genuine failure in a predicted shape (for example `true; exit 128`) is only left out of t*.
- **Residual limits:**
  - A kernel denial inside an external program (Python `subprocess`, `find -exec`, writes outside workspace/HOME/TMPDIR, network) shows up as that program's own exit code and stays `domain_failure`.
  - The only per-denial signal I found is the kernel lines in the macOS unified log ("Sandbox: … deny(1) …"). It is not usable per call: one `log show` query took 17 s, and the kernel collapses repeated denials ("1 duplicate report for …").
  - The description now discloses these limits. How plausible they are on the S1 tasks is for Carbon to judge.

**3. RED→GREEN** (raw files in `/tmp/exp002r-fix/sandbox/`: `before-red.txt`, `after-green.txt`, `final-race.txt`, `scratch-shapes*.txt`)
- `TestOpusFinalSandbox_Red_ForkDenialNotDomainFailure`:
  - Before: `stderr_redirect`, `pipe_tail` and `cd_chain` each ended `unmatched_no_precedent`, requests=1.
  - After: all four subtests PASS. Control is unchanged (`forked_eligible`, requests=4); the three variants are `forked_eligible` with requests=5, via the corrected retry.
- `TestOpusFinalSandbox_Red_DescribedWorkspacePathResolves`:
  - Before: FAIL (`pwd` = host path; `python3 /workspace/...` exit 2).
  - After: SKIP — the description no longer makes the claim, which is the acceptance in the Opus finding.
  - The relative-path check is covered by my new test: `python3 tests/test_public.py` runs from the workspace root (exit 1 = the task's own failing test, not a missing-file error); `ls /workspace` exits 1.

**4. New tests**
- `TestSingleProcessShapeClassification` (pure): the 21 Opus shapes, a real-git "fatal" exit 128 (`domain_failure`), `exit 128` (`domain_failure`), `true; exit 128` (denied, documented conservative case), quoting and escaping (`'a|b'`, `"a;b"`, `a\|b`, `"$(pwd)"`), heredoc, `<<<`, `<(...)`, `exec` redirections, `&>`, comments, `env`/`nice` wrappers, nested shells, `eval exec git`. It catches a fork-denied shape being predicted as single-process.
- `TestSingleProcessDispositionUnderAgentSandbox`: runs commands in the real Seatbelt sandbox and checks exit, disposition, reason, `BlockedBySandbox` and the refusal notice. Results:
  - `python3 -m unittest discover -s tests` → exit 1, `domain_failure`; the frozen runner command gives the same (your constraint 3).
  - `git status` → exit 71, `xcselect_shim_unavailable`.
  - `/Library/Developer/CommandLineTools/usr/bin/git rev-parse --verify nosuchref` → exit 128, `domain_failure`.
- `TestSingleProcessShimSetFrozenPath`: `git`, `/usr/bin/git` and `make` are shims; the pinned `python3`, `pip3`, `ls`, `cat` and `bash` are not.
- `TestSingleProcessDenialThenGenuineFailureForksAtGenuineFailure`: a refused command, then a git shim call, then the genuine failure gives t* at request 3 with class `keyerror`, same as control. A refused command and the genuine failure in one turn gives t* at request 1.
- `TestSingleProcessRuleArmSymmetric`: prefork and the three arms give the same disposition, reason, exit and output.

**5. Holds**
- All Opus Holds tests pass unchanged, including `SimpleCommandsExecInPlace` (exit 128 plus the kernel message kept; the notice is appended), `ForkDeniedThreadsAllowed`, `BashDescriptionArmInvariant`, `LaunchFailureIsInfrastructure` and `DescriptorsAndEnvironment`.
- `TestSandboxOwnedJob*`, `TestBatchE_*` and `TestAstraPublicToolTurns` (the turn-boundary test) pass.
- No Holds test was inverted.

**6. Changed existing tests**
- `protocol_sync_test.go`: dropped the required `cd /workspace &&`. It now requires disclosure of `'||'`, `'2>&1'`, `'$(...)'`, backticks, subshells, nested shells, git, the refusal rule, the `exec` form, the task workspace root, "no /workspace directory exists" and "$HOME and $TMPDIR". It also checks that no tool schema claims a `/workspace` working directory.

**7. Identity change**
- `ToolSchemasSHA256` changes from `c58083f8fe3250f6554cc85324f2b5eb100304dac4f761f245ca25ec8a4eb007` to `dc90ef97486a91967f7a8233f522fd545691a6e9d4f422b44df29e142a96adbc` (same for all arms). Snapshot hashes follow from it.
- New bash description, verbatim:
  > Run one shell command with /bin/bash -c. Each call starts in the task workspace root (the repository checkout; cd does not persist between calls); use paths relative to it, e.g. tests/test_public.py. Test tracebacks show this root as /workspace, but no /workspace directory exists: drop that prefix and use the relative path. Files can be written only inside the workspace, $HOME and $TMPDIR; there is no network access. Stage 1 single-process restriction EXP002R-LIMIT-SINGLEPROC: the command must run as one process (threads are allowed). The sandbox refuses anything that needs a second process: pipes '|', background jobs '&', compound chains '&&'/';'/'||', redirections such as '2>&1' or '> file' on a plain command, command substitution '$(...)' or backticks, subshells, nested shells (bash -c, sh -c), xargs, and the /usr/bin developer-tool wrappers such as git and make; child subprocesses started by a program (e.g. Python subprocess) fail with 'Operation not permitted'. A refused command is reported as a sandbox refusal, not a task failure; it still counts toward the step budget and the task continues, so rerun it as one simple command. To redirect output, prefix the command with exec, e.g. 'exec python3 -m unittest discover -s tests 2>&1'.
- `command` parameter: "One simple command run from the task workspace root with relative paths (no pipes, lists, substitutions, subshells, background jobs, or redirections without a leading exec)".
- `read_file`: "Read a UTF-8 file by its path relative to the task workspace root."; its `path`: "Path relative to the task workspace root (no leading /workspace)".
- `write_file`: "Write complete file contents to a path relative to the task workspace root."
- `edit_file`: "Replace an exact substring inside a file given by a path relative to the task workspace root."
- Text added to a refused bash result (constant `singleProcessRefusalNotice`), verbatim:
  > [sandbox refusal EXP002R-LIMIT-SINGLEPROC] This command needs a second process (pipe, list, redirection without exec, $(...) or backticks, subshell, background job, nested shell, or a developer-tool wrapper such as git), which the Stage 1 sandbox refuses; it may have stopped part-way. This is a sandbox refusal, not a task failure. Run one simple command per call, e.g. 'python3 -m unittest discover -s tests'; to redirect output use exec, e.g. 'exec python3 -m unittest discover -s tests 2>&1'.

**8. Final checks** (on the pre-commit tree; the commit contains exactly those files)
- `gofmt -l internal/cogevo`: no output.
- `go vet ./internal/cogevo/...`: exit 0.
- `go test -race -count=1`:
  - `cmd/exp002r-runner`: `ok … 20.963s`.
  - `exp002r`: `FAIL … 207.207s`. The only failures are other slices' Red probes: Budget `DeletedLedgerSilentlyResetsBudget`; Lifecycle `ArmDeadlineDuringInFlightRequestHaltsSiblingArms` and `BranchTokenCapMisreportedAsProviderFailure`; Sandbox `ThinkingModeToolRoundTrip` (provider slice); Snapshot `AgentToolsCanRewriteGitConfig`, `HostGitExecutesAgentFsmonitor`, `EndToEndPreforkFsmonitorHostExec` and `GitDirSymlinkReplicatedIntoArms`.

**9. Open issues for integration**
- **Cross-slice hunk:** `executor.go` lines 568–569 (t* predicate) now read `result.Disposition != ToolDispositionDomainFailure`. It is a 2-line hunk inside the lifecycle region.
- **Git in the sandbox:** git is unusable inside the agent sandbox today; `/usr/bin/git` is a shim that exits 71, even for `git --version`. Making it usable would need `DEVELOPER_DIR` in the sandbox environment, which would break `Holds_DescriptorsAndEnvironment`, so I left it as is. As you agreed, GitTrust acceptance should be host-side git only.
- **Docs to update:** protocol §SINGLEPROC and G4 need the new taxonomy, the t* wording ("only `domain_failure`"), the new hash and the residual limits above.
- **Opus probe helper:** `opusFinalPrimesTStar` in the Opus test file still copies the old boolean predicate. It agrees with the new rule because a policy denial sets `BlockedBySandbox`, but it is no longer the same expression.
- **Read-only exemption:** `isReadOnlyInspectionCommand` looks only at the first word, so `echo hi; python3 x` is treated as read-only and left out of t*. That predates my change, and I did not change it.