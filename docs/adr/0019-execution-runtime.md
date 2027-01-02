# ADR-0019: Execution runtime — tool timeouts, run deadlines, background jobs, timers, diagnostics, run budgets (schema v8)

> Current amendment: Managed agent commands yield after 60 s by default (`yield_sec` selects 1–300 s); the original process may continue under a renewable 3600 s lease. Supersedes the implicit foreground kill timeout for renewable jobs. Explicit hard timeouts, run deadlines, cancellation and withdrawal take priority. At expiry a local check may renew on fresh noninteractive progress. Otherwise notify the owner and allow a grace period. Silence alone never proves a deadlock. See [job controls](../reference/agent-runtime.md).

[ADR-0025](0025-subagent-recovery-contract.md) specifies the successor lifecycle: an ordinary
turn and an explicit Run stop are different events. Run epochs fence terminal writes; a later
execution never acquires authority to kill a process from a stored PID. The descriptions of
unconditional end-of-Run cleanup below describe the E1 baseline, not the target contract.

- **Status:** Proposed (implemented on `rt/execution-runtime`)
- **Date:** 2026-11-01
- **Owners:** project maintainers
- **Supersedes:** none
- **Superseded by:** none

**2026-11-04 execution-lifecycle amendment (isolated candidate, not merged):** `MaxSteps=-1` is the
default unlimited execution policy; positive step/tool-batch limits are explicit host controls. No
global Deadline is implicit. Deadline/cancellation cover preparation (including the auto-effort request),
Loop, recovery waits, tools and owned children; Engine close waits for tracked preparation before
closing storage. Operation-level timeouts, explicit budgets and finite provider recovery remain.
The availability allowance is shared across steps and same-contract Resume (ADR-0025); it is not a fee cap.
No inferred progress/repetition detector or delivery-correction count decides when work ends. See the
[current contract](../reference/agent-runtime.md#runtime-loop) and [verification report](../reports/execution-retry-review-2026-11-03.md).

## Context

A run executes its tool calls one at a time, and the `shell` tool waits for its command to exit with no
timeout of its own (`internal/shell.Runner.Run` stops only on cancellation). Nothing tells a run how much
time it has: in TB2 W13 runs spent their budget inside one command or in exploration and were killed by
the harness (`AgentTimeoutError`) without delivering. There is no way to start a long build or test and keep
working, no durable record of commands that outlive one tool call, no timers, and the only trace is the
SQLite `journal` table (content-free by projection) plus the lossy in-process event bus.

This ADR adds the smallest set of runtime capabilities that closes those gaps, reusing what exists: the
shell runner and its process groups, the session store and its migration runner, the event bus, the
journal's content policy, `RunSupervisor`, and the configuration loader.

## Decision

### Overview

```mermaid
flowchart LR
  Loop[agent.Loop] -- tool call + ToolDeadline --> Toolset
  Toolset -- foreground --> Shell[shell.Runner\nprocess group, timeout]
  Toolset -- mode=background / job_* --> Jobs[jobs.Manager\nworkers, bounded queue]
  Scheduler[schedule.Scheduler\none timer] -- shell kind --> Jobs
  Scheduler -- agent kind --> Supervisor[RunSupervisor.Start]
  Jobs -- rows --> DB[(SQLite: jobs, scheduled_tasks)]
  Scheduler -- rows --> DB
  Jobs -- output files --> Files[(state/jobs/ID/*)]
  Shell -- output a result cuts --> Outputs[(state/outputs/*)]
  Toolset -- read_output --> Outputs
  Jobs & Scheduler & Loop -- events --> Bus[event bus]
  Bus --> Diag[diag.Log\nredacting, async JSONL, rotation]
  Jobs & Scheduler -- slog --> Diag
  Desktop -- Engine API --> Jobs & Scheduler & Diag
```

Packages: `internal/jobs` (queue and workers), `internal/schedule` (timers), `internal/diag` (diagnostics
log). SQL stays in `internal/session` (`jobs.go`, `schedules.go`), as for every other table. The runtime
binds them in `runtime/jobs.go`, `runtime/schedules.go`, `runtime/diagnostics.go`. Limits come from the
global configuration's `execution` object (`config.Execution`, global file only, like `concurrency`).

### 0. The command tool is `bash`; the agent has no Git tools

The model-visible command tool is `bash` (`protocol.ToolBash`), and it really runs bash: `/bin/bash -lc`,
else `bash -lc` from `PATH`; on Windows Git Bash (`%ProgramFiles%\Git\bin\bash.exe`), else a `bash.exe` on
`PATH` that is not the WSL launcher (`%SystemRoot%\System32\bash.exe` runs in a Linux distribution, not the
workspace). Without bash it falls back to `/bin/sh -lc` (`cmd.exe /C` on Windows) and the tool description
says so instead of claiming bash (`shell.Bash`, resolved once per process; the description names the exact
invocation). Configured checks and the host's `SessionHandle.RunShell` keep `/bin/sh -lc` (`shell.System`): an approved
check keeps the meaning it was approved with. The toolset runs the bash tool on a copy of the host's
runner, so the shared runner's interpreter never changes.

The tool was called `shell`. `protocol.CanonicalToolName` maps the old name for every host-written list:
allowlists and denylists (`agent.Loop`, the prompt report), and workflow `allowedTools` and `tool`
conditions (`internal/workflow`), so a denylist or workflow that names `shell` keeps its meaning without an
edit. A model call to `shell` (a resumed history still shows it) runs nothing; its result names `bash` when
the run offers it, else it is the plain refusal.

`git_status` and `git_diff` are no longer agent tools: a run with `bash` runs `git` itself, with the full
command line instead of two fixed views. The host Git API (`repository.Service`, `Engine.GitStatus`/
`GitDiff`, Desktop's Git panel) is unchanged. Consequence: a run without `bash` (`read-only` and
`workspace` policy, the explore child) cannot read Git state; it reads the working tree as it is, and a host
or parent that wants a change reviewed states it in the goal.

### 1. Foreground tool timeout (RUNTIME-001)

`shell` takes `timeout_sec` (1…86400). The effective timeout is `timeout_sec` when the call gives one, else
`execution.shellTimeoutSeconds` (default 120 s), clamped to `execution.shellMaxTimeoutSeconds` (default
1800 s), and in both cases at most the time left before the call's tool deadline (§2). A foreground shell
call is therefore never unbounded, and a lower maximum also lowers an absent or higher default. At the
timeout the runner sends SIGTERM to the command's process group, waits a 2 s grace, then SIGKILL; the pipes
are closed after the existing 2 s wait delay, so no orphaned process keeps the call open. The result keeps
the partial stdout/stderr (head and tail) and reports `timedOut: true`, `timeoutSec`, exit code -1, and an
error text telling the model that the group was terminated and the command's effects are unknown. A timeout
is a tool result (`ok: false`, `ToolResult.Interrupted`), not a run exit; cancellation of the run stays a
run exit (`cancelled`), so the two are distinguishable. A cancelled call keeps the output it read and
reports `cancelled: true` with an error naming the run's cancellation or deadline. The execution record of
the call (ADR-0018) ends `outcome_unknown` for a timed-out command: it may have changed the workspace. A
call whose tool deadline has already passed is not started.

The defaults exist so a command that hangs cannot hold the run forever: 120 s covers an ordinary command,
1800 s a long build. A deployment that needs other bounds sets `execution.shellTimeoutSeconds` and
`execution.shellMaxTimeoutSeconds` (both global file only, 1…86400); a run with a deadline is bounded by it
either way. Background jobs and the evaluator's checks are bounded separately and are not affected.

#### Output a result cuts, and `read_output`

A successful foreground Bash command may report the final pipeline's stage codes in `pipe` when a
non-final stage failed with a code other than 141. This does not change `exitCode` or `OK`. The EXIT trap
writes a private temporary file, not a pipe descriptor a detached process could inherit. Failure to collect
this hint, including replacement of the trap or promotion to a job, does not fail the command.

A result holds up to the first 8 KiB and the last 24 KiB of each stream. Reducible views, including job
output and child details, normally share half of the step's available transcript budget. One call may
use spare capacity up to 12,288 total tokens without displacing current history. Required status and
identity receipts remain intact. When a stream is longer than the foreground view, the runtime
keeps a copy of it and the result says where the middle is: `middle: {handle, from, to}` names the byte
range `read_output` can return, `lost: {from, to}` the range that was not kept. A stream the result holds
whole makes no file, and its result is unchanged.

- **Capture.** The copy starts at the write that would cut the stream. Nothing was dropped before it, so it
  begins at byte 0 and `head`, `middle` and `tail` join without a gap. It ends when the command does: at its
  exit, timeout or cancellation, or when it moves to the background. From there the job keeps its own output
  (§3), and the partial receipt's handle covers what was printed before.
- **Storage.** `<state>/outputs/<session>.<handle>.<total bytes>`, directory 0700, files 0600, written as
  `.part` and renamed when the command ends. The file name is the only index: no table and no migration. A
  handle is 128 random bits.
- **Limits.** The first 8 MiB of a stream; 64 MiB and 64 files per session; 512 files in the directory, which
  commands running at once can pass by the streams each is writing (the file tools refuse to work past 4096
  state files). The next cut output removes the session's oldest copies
  first, and `execution.jobRetentionDays` applies through the job sweep. These are safety bounds, not
  settings. A limit or a disk error shortens the copy, never the command: its exit code and state stand, the
  missing range is `lost`, and the cause goes to the diagnostics log.
- **`read_output {handle, offset, limit?, find?}`** returns `limit` bytes (default 16 KiB, at most 32 KiB)
  from `offset`, with `next` while more is kept. Offsets count the stream's own bytes. A text page ends
  between characters; a page with a NUL byte is base64; other invalid bytes become U+FFFD and are counted in
  `invalidBytes`. `find` moves to the line of the next literal match.
- **Access.** It has `bash`'s `exec` permission and is offered only with `bash`. A result names a handle only in
  a step that offers `read_output`, whatever leaves it out (host lists or the workflow). The handle is looked
  up under the run's own session, and only while that session may still see the `bash` result that issued it
  (ADR-0018 projection). A handle of another session, one never issued and one whose result was withdrawn get
  the same answer. The nested callbacks of `eval` cannot call it.
- **Not a source.** `recall` indexes the `bash` result and not the pages read from its copy, and another
  session's `read_thread` and cognitive maintenance see the call without its arguments or page. The copies are
  in no backup, diagnostics export or host API.

### 2. Run deadline (RUNTIME-001)

`AgentOptions.Deadline` (absolute time; CLI `LCX_DEADLINE` as a Go duration from process start or RFC 3339)
and `AgentOptions.DeadlineReserveSeconds` (default: a tenth of the budget, clamped to 30 s…120 s, at most
half the budget). The loop anchors the deadline on the monotonic clock when the run starts, so the time
left only decreases. It:

- passes every tool call `protocol.WithToolCallID` and `protocol.WithToolDeadline(ctx, deadline −
  margin)`. The answer margin is 1.5× the longest of the last three answered attempts, excluding retry
  waits, at least 10 s and capped by the reserve (a shorter reserve wins). This retains protection after
  a single quick answer but ages out isolated stalls. Faster answers cannot reopen a closed window.
  Foreground shell, `job_wait`, `wait_subagent` and model-dispatched children use this cutoff.
  A reader records it at spawn; parent-driven resume may tighten but never extend that deadline;
- for a non-interactive answer whose successful attempt started before that cutoff but arrived with
  no ordinary command window, already-generated foreground `bash` calls without `yield_sec` share a
  single deadline: the earlier of arrival + 5 s or run deadline − 10 s. It needs at least one whole
  second. Arrival precedes completion-event recording, which consumes the same allowance. Neither a
  retry wait nor another call renews it. No background submit, wait or child gets it.
  The shell still checks its absolute deadline before launching; interruption still leaves uncertain effects;
- adds a `deadline` member to each tool result (a trailing runtime line when the result is not a JSON
  object): `remainingSec`, `reserveSec` and `usedSec {model, tools, wait}` — time in model requests
  (retries included), in tools, and in `job_wait`. Results are new transcript rows, so the cached prefix is
  not disturbed: no dynamic text enters the fixed system prompt. The stall detector reads the result
  before the report is added. When one more request 1.5× as long as the slowest of the last three successful requests would leave no time
  for tools, the member also holds `toolWindowSec` (the time left before tools are stopped) and
  `longStepRisk: true`. Both only inform: they move no deadline and stop no work;
- appends a user row (origin `deadline`) at start, one early delivery warning if the rolling risk
  threshold is reached outside the reserve, and one delivery notice on entering the reserve. The warning
  uses the same recent peak as the answer margin. The notices change neither the prefix nor the deadline;
- ends the run `interrupted` with kind `deadline` when the deadline passes (a request or tool in flight is
  cancelled). External cancellation keeps kind `cancelled`.

No deadline: behaviour is unchanged.

### 3. Background jobs and the durable queue (RUNTIME-002/003)

`bash` takes `mode: "foreground" | "background"`. A background call submits a job and returns its ID.
With a managed queue a foreground call can shorten the 300 s handoff threshold via `yield_sec` (1–300).
Promotion transfers the original process and remaining timeout; it does not start another command.
`job_status`, `job_output`, `job_wait`, `job_cancel` and `job_list` require `exec` and session ownership.
`job_wait` blocks without model calls until one named job (or any active job of the run) finishes or its
timeout / tool deadline passes. It may read only that winner, through the ordinary disposition path, if
`job_status` or `job_output` is granted and no before-tool guard requires a separate call. Timeout is not
cancellation. A failed read does not imply successful consumption.

```mermaid
stateDiagram-v2
  [*] --> queued: Submit (row committed first)
  queued --> running: worker claims (UPDATE … WHERE state='queued')
  queued --> cancelled: Cancel / run ended / Engine closed
  running --> completed: exit 0
  running --> failed: exit ≠ 0 or start error
  running --> timed_out: job timeout
  running --> cancelled: Cancel (group killed)
  running --> outcome_unknown: owner process died (found at next open)
  completed --> [*]
  failed --> [*]
  timed_out --> [*]
  cancelled --> [*]
  outcome_unknown --> [*]
```

- Every transition is one `UPDATE … WHERE job_id = ? AND state = ?` (compare-and-set): two writers never
  both move a job. If a cancel reads `queued` but loses its transition to a worker's claim, it
  re-reads the row and cancels the running job through the normal stop-and-wait path; single-job,
  run-end and session-deletion cancellation do not silently drop that race.
- Running cancellation records `cancel_requested`, preserving the first reason. Only the owner stops its
  live managed handle and reaps it. A peer never signals a stored PID. If the owner does not respond,
  the peer reports a bounded error; an old binary may not observe the request at all.
- Start admission is the owner's read of the running, still-owned row under a per-job launch lock.
  Already-effective cancellation bars launch. The owner holds the lock through starting and publishing
  the handle; cancellation after admission is a stop request for that owner. SQLite and OS process
  creation are **not** one atomic operation.
- Shutdown (ADR-0019 §3, E6/Q14): `Engine.Close` is the synchronous resource finalizer and keeps its error.
  `Engine.Shutdown` is the user-facing normal close. With owned work and no confirmation it changes nothing and
  returns `confirmation_required` with the owned sessions and jobs (no command, output or pid). After confirmation,
  Unix sends TERM to the managed group, then KILL after the two-second grace if needed. Windows terminates the
  managed tree. The call reports `closed`, `draining` at its bound, or `unconfirmed` on a cleanup error.
  Other Engines' work is never inventoried or stopped. Non-UI: no Desktop caller is changed by this stage.
- A top-level run that waits at a gate, or an interactive Turn that completes without a workflow, keeps its
  session's jobs for the next explicit Run; every other ending cancels the run's jobs. Ending a Turn is not a
  hard check or a delivery: the completion gate does not certify the jobs.
- A queued or running job protects its workspace: a worktree removal or Apply that would change disk is refused
  with `ErrWorktreeBusy` while such a job uses it. Submissions hold the session's workspace lease through
  admission. A public `DeleteSession` cancels the session's jobs after its preflight and drains them before any
  disk change; the privacy transaction refuses (`ErrJobsStillActive`) only if a job is still queued or running then.
- Owner PID and terminal updates compare both running state and runner identity. A deleted, terminal,
  superseded or unreadable row stops the old live handle; a failed store operation is not cleanup
  confirmation. Unknown outcomes remain unknown. Waiters observe external writes as well as local wakes.
- Batch cancellation requests every eligible sibling, waits under a shared deadline and counts confirmed
  cancellations, not requests. Engine close drains local admissions and workers before closing storage,
  and reports persistence failures and remaining owner rows instead of claiming quiescence.
- `runner_id`/`runner_pid` name the owning manager. At open, a manager cancels the queued jobs of runners whose
  process is gone (`owner_exited_before_start`, never run) and marks their running jobs `outcome_unknown`; such a job is never re-run automatically. Unix jobs run under the shell crash guard, so their process group ends with its owner. The stored `pid` of a Unix job is that group's id, not the shell's pid. Jobs recorded before this change have no guard: their groups are not checked, not signalled from the stored pid, and need manual inspection (E6 remains open).
- Workers: `execution.maxConcurrentJobs` (default 2). Queue: `execution.maxQueuedJobs` (default 32); a
  submission beyond it is refused with a clear error, never dropped. At most 8 active jobs per run.
- Output: per stream at most `execution.jobOutputBytes` on disk (head + tail, middle cut) under
  `<state>/jobs/<job_id>/`, bounded memory per job, readable while the job runs. The database holds byte
  counts only. Retention: finished jobs older than `execution.jobRetentionDays` are deleted with their
  files; files whose row is gone (a deleted session) are removed.
- For a non-interactive run or an active workflow, the completion gate refuses a final answer while the run has
  queued or running jobs (the correction names the controls the step offers: wait, status or cancel). There
  is no two-refusal bypass: a job that never ends is bounded only by the host's step limit, the run deadline
  and cancellation. A job state that cannot be read is not a certificate that the run owns no jobs: the run
  fails with the lookup error (`storage`) and no correction is sent. When the run ends its remaining active
  jobs are cancelled (reason `run_ended`, event `jobs.run_ended`), except the session-keeping endings above:
  no job outlives the run that wanted it unobserved. Host and schedule jobs are not tied to a run and are
  never cancelled by a run's end. Engine close cancels the jobs it runs.
- `Loop.waitForReportJobs` waits locally before collecting inputs for a subsequent ready workflow step
  with `allowedTools: []`. All owned jobs share one 60 s window bounded by `runClock.toolDeadline`.
  Only terminal state matters; no output, acknowledgement, tool call or workflow fact is produced.
  `Loop.jobsCorrection` reads active jobs **before** `Store.PendingRunJobNotice`: removal from the active
  set and publication of the terminal mark commit together. A still-deliverable mark of this run blocks
  the stale answer, not the next answer after normal notice delivery. ADR-0025 delivery limits still apply.
- Resume: a run whose session has queued, running or `outcome_unknown` jobs gets one runtime user row
  (origin `jobs`, ≤ 600 bytes, ≤ 8 jobs: id, state, command head) written by its Start transaction, next to
  the notebook index (ADR-0020 §5), so it checks the runtime's state instead of its transcript's. A
  session without such jobs gets no row.
- Events: `job.state` `{jobId, sessionId, runId, scheduleId, source, state, exitCode}`.

### 4. Timers and scheduled tasks (RUNTIME-004)

In-run delays use `job_wait` (bounded, cancellable, no model calls). Durable scheduled tasks live in
`scheduled_tasks`: kind `shell` (submits a job, source `schedule`) or `agent` (starts a run on a session with
a prompt and an explicit policy, default read-only, via the host's `RunSupervisor`); trigger `once` (at a
time), `interval` (every N ≥ 60 s) or `cron` (a standard five-field expression, `*`, lists, ranges and
steps, read in an explicit IANA `timezone` — `UTC` unless the task names one; a local time the
spring-forward gap skips does not fire, and a wall time the fall-back hour repeats fires once);
`missed_policy` `skip` (default) or `run_once`, applied when a scheduler starts to the occurrences more
than two minutes overdue; a more recent one may be about to fire in another Engine on the same database,
so it goes through the normal claim. The expression and zone are columns of the row
(`cron_expr`, `timezone`), so a task means the same thing after a restart and in another process.

- One scheduler goroutine per Engine with one `time.Timer` set to the earliest due task; no per-task timers.
- A firing claims its slot by comparing both `next_run_at` and the row revision. The claim advances
  the schedule and marks the occurrence `outcome_unknown` until the scheduler can durably record its
  admission result. Only a proven non-admission may restore a claimed slot, and only if that claim
  remains current. Cancellation or loss of a response does not authorize replay. `fired` means a
  Job or Run was admitted, not that it completed; its identity is recorded in `last_ref`. While the
  outcome is unknown, any retained `last_ref` is from a prior firing and only supports overlap checks.
- Overlap: when the previous firing's job or run is still active, the occurrence is skipped
  (`skipped_overlap`), never run concurrently. An agent task whose session is running (the run lock is
  held, by this process or another), or whose Engine already runs `concurrency.maxAgents` agents, is the
  same case: the start is refused and the occurrence is recorded as a skip. A one-shot task has no later
  occurrence to wait for, so it is not skipped: it stays pending
  and is tried again a few seconds later, and a wake-up that comes due during the run that scheduled it
  fires once that run ended. A previous firing whose job no longer exists (job retention deleted it) is
  not active.
- Without an open `RunSupervisor`, normal due scans and the next timer consider only shell tasks.
  Startup still applies `skip`; a missed `run_once` agent stays due without a claim. Registration wakes
  the scheduler. If the runner disappears after the claim, only a proven refusal restores the slot.
- A task whose stored trigger yields no further slot (a corrupted expression, an unknown zone) is
  disabled with `last_status = failed` and the reason in `last_error`, so it cannot fail on every tick.
- An agent may schedule its own continuation: the tools `wakeup_schedule {delay_sec, message}` and
  `wakeup_cancel {wakeup_id}` create and remove a one-shot `agent` task on the calling session with the
  calling run's policy as its ceiling and the run's host tool filters (allowlist and denylist, by their
  current names, in the task's payload; a host update keeps them), so the woken run is offered no tool
  the calling run was not; at most three pending per session. `wakeup_cancel` reaches only wake-ups,
  never a host's agent task on the session. Both are `write` tools (they
  schedule future work) and exist only in a thread's run whose runtime bound a controller: a child run's
  lifecycle belongs to its parent, so a subagent or an execution task gets neither tool.
- Events: `schedule.changed`, `schedule.fired`.

### 5. Diagnostics log (OBS-001)

`internal/diag` writes JSON Lines to `<state>/logs/` through `log/slog`: an asynchronous, bounded queue
(a full queue drops the record and counts it; the agent path never waits on log I/O), size rotation (8 MiB
× 5 files) and 14-day retention. Level from `execution.logLevel`. The runtime feeds it the event bus
(lossy by design: durable state stays in SQLite) plus direct records from the job manager and scheduler.

Correlation fields, used where they apply: `session_id`, `run_id`, `step`, `tool_call_id`, `job_id`,
`schedule_id`, `provider`, `model`, `duration_ms`, `error_code`.

Redaction applies at every level, before a record is queued: secret-named keys (authorization, cookie,
api key, token, credential, `pwd`, and any key containing secret, password, passphrase, private key or
access key, such as `aws_secret_access_key`) are replaced; secret-shaped values (bearer
tokens, `sk-…`, GitHub/AWS keys, PEM blocks) are masked inside any string; content fields (prompts,
messages, reasoning, tool output, tool arguments, commands, session and work-unit goals, work-unit
descriptions and summaries, a failed check's output tail) are reduced to their byte length, except that
`debug` keeps a command or argument text truncated to 512 bytes after masking. Reasoning and tool output are
never logged. Export writes a zip of the (already redacted) logs, a manifest and job/schedule summaries
without commands or payloads.

#### Read-only resource observations

`Engine.DiagnosticStats().Resources` and `WorkspaceManager.ResourceSnapshot` sample on demand, never on admission or in a prompt. `resource.ObserveProcess` samples Go `HeapAlloc`, `HeapInuse` and `Sys` once per process, not once per workspace. They overlap RSS and Darwin `phys_footprint`; do not add them. On Linux RSS is resident pages × OS page size in bytes. `walkChildren` sums RSS once per distinct reachable PID from live LSP, ACP and background-job registrations, including pinned guards. Darwin also enumerates those private process groups; Linux follows the guard and command trees, not detached/reparented members. Shared pages can count in more than one PID. No platform provider means `unavailable`; churn, cancellation, incomplete reads or more than 512 processes mean `unknown`, not zero.

`resource.ObserveSQLite` reports file and WAL lengths independently of page counts and the live connection's configured cache target: for page size $p$ bytes and `cache_size` $c$, the nominal target is $cp$ bytes for $c\ge0$ or $-1024c$ bytes otherwise. It is **not** measured cache use: the driver does not expose `sqlite3_db_status`. No available connection means no page sample. `Manager.UsedBytes` counts outstanding explicit reservations only (default soft/hard thresholds 768 MiB / 1 GiB); daemon admission still estimates Go `HeapInuse`. Observations neither adjust these counters nor introduce new limits. See [runtime reference](../reference/agent-runtime.md#resource-diagnostics).

### 6. Run budget

`usage_status` is an on-demand observation, not a shared budget. `Store.UsageLedger` sums each reachable, non-withdrawn subagent or execution session once, separately from the caller. Per session, for upstream input, cache reads (part of input), output and total tokens use $X=\max(X_{session},\sum X_{step})+\sum X_{aux}$, with $T=\max(total,input+output)$ per receipt. For requests use $N=\max(N_{session},N_{steps},N_{main+review})+N_{aux}$, counting every envelope except proven unsent. `ExactUsagePrice` accepts only finite, nonnegative, exact `Cost.PriceUsage` results at answer time; $USD=\sum_{priced} USD_i$ and $unpricedTokens=T-\sum_{priced}T_i$. `WithCurrentStepPrice` includes the caller's accepted but still-open step in the priced set without adding its tokens again. No local estimates, inline hints or retroactive repricing. `Store.ActiveChildSlots` counts held child locks, not durable status rows; it does not reserve capacity.

`config.Budget` bounds one run: `maxToolCalls`, `maxModelRequests`, `tokenBudget`, `costWarningUsd`,
`costLimitUsd`; the run's deadline (§2) is its runtime limit. The global file's `execution.budget` bounds
every run (child runs included); a run's `AgentOptions.Budget` (CLI: `LCX_MAX_TOOL_CALLS`,
`LCX_MAX_MODEL_REQUESTS`, `LCX_TOKEN_BUDGET`, `LCX_COST_WARNING_USD`, `LCX_COST_LIMIT_USD`) overrides it field
by field. Prices are the model's `cost`: `input` and `output` in USD per million tokens and, for cached
input, the optional `cacheRead` and `cacheWrite` rates (`docs/reference/go-provider.md`). They are configured list
prices, never a bill, and a cache rate that is not configured is unknown, not zero (the cost model of
commits `0cf717f` and `4b7a354`, 2026-11-24; this section amended 2026-11-26).

The runtime controls admission, never the model:

- Before every request attempt (failover, capacity retries, and independent review/repair included),
  before its envelope exists: the request count, no earlier usage-uncertain request under an active
  `tokenBudget` or `costLimitUsd` (`uncertainUsageRequests > 0`), `spent tokens + the request's
  estimated input` against `tokenBudget`, and with a cost limit a price for the model at all, no
  earlier request of the run with an unknown cost (`unknownCostRequests > 0`), and `spent cost +
  estimated input cost` at the highest configured input rate (`input`, `cacheRead`, `cacheWrite`),
  never at an assumed cache hit. Usage uncertainty is triggered by any failed network-sent or
  delivery-ambiguous attempt without proven local pre-send non-transmission, or any response with
  `InputUsage == nil || CompleteInputs == 0 || CompleteOutputs == 0 || config.HasErrantUsage(InputUsage)`.
  Price-only uncertainty (missing model price, unpriced positive cache read/write,
  `WriteNotApplicable == 0 && (Write.Known == 0 || Write.Invalid > 0) && CacheWrite == nil`, or
  `Read.Known == 0 && CacheRead == nil`) blocks `costLimitUsd` (`budget:cost`) without manufacturing
  a `tokenBudget` stop. A refused request is not sent; the run ends `interrupted` with
  `budget:model_requests`, `budget:tokens` or `budget:cost`. Uncapped runs (`tokenBudget == 0 &&
  costLimitUsd == 0`) retain eligible failover, retries and repairs.
- Output of a legacy budget-encoded model (`docs/reference/go-provider.md`): what the run's token and cost limits
  leave after the request's input caps the `max_tokens` the request reserves. A request whose reasoning
  effort its own reserve holds (the run's `max_tokens`, else the model's output) and that cap does not is
  refused like any other request the budget refuses: it is not sent and the run ends `interrupted` with
  `budget:tokens` or `budget:cost`.
- Tool calls: let $L$ be `maxToolCalls` and $U$ be `Spend.ToolCalls`, both in calls per run, not tokens.
  `Spend.toolRoom` returns $R=\max(0,L-U)$ for $L>0$, otherwise $-1$ (unlimited). For $N$ calls after
  the per-step cap, `Loop.Run` stores the first $\min(N,R)$ if limited, otherwise all $N$. The tail is
  neither stored nor run (`tools.deferred`, reason `budget:tool_calls`). Storage does not reserve quota.
  `Loop.Run` and `callbackDispatcher.Call` share `Spend.reserveTool`: each top-level call and each nested
  `eval` or `apply_experience` action reserves one slot before effect admission. If $R\ne0$, set $U'=U+1$;
  otherwise refuse with $U'=U$. A later failure does not refund the slot. If a callback took the last
  slot, each already stored sibling refused for budget gets a paired `tool_not_started` error without
  admission or dispatch. Nested refusals stay in the callback journal. `Spend.admitTools` interrupts
  the run with `budget:tool_calls` before the next model request when $R=0$.

Spend is settled per sent request and split three ways (`agent.Spend`, returned in `AgentResult.spend`;
event `budget.spend` at the exit of a run that sent a request or started a tool call; event `budget.warning`
once, when a settled request, the run's own or its independent review, makes the cost warning due):

| | source |
|---|---|
| known | the provider's usage. Its cost is known when the usage is complete and every category it reports has a rate: ordinary input, cache read, cache write and output are each priced at the model's rate. Usage without a category split has a known cost only on a model with no cache rate, at its `input` and `output` rates |
| estimated | what the usage does not state, filled from the runtime's own token estimates of the request and its reply (or observed stream output on interrupted sends): a response with no usage, incomplete or errant usage, or a request that failed after it was sent (it may be billed). Its cost is a catalog estimate (Plane 3a, never upstream actual billing): non-errant categories the usage does state keep their configured rates, errant usage receives no cache discount (all input priced at `MaxInputRate`), half-reported or errant splits are floored by local estimates, and tokens reported only in a total at the higher of `MaxInputRate` and the output rate |
| unknown | a request to a model with no cost (its tokens are counted, its dollars are not); a response with unpriced cache read/write tokens or unreported/invalid cache buckets lacking a configured tariff (`DisablePromptCache` alone is not evidence of absent charges); and a custom/unpriced reviewer attempt. `unknownCostRequests` counts each and fences `costLimitUsd` (`budget:cost`). Separately, `uncertainUsageRequests` counts failed sent/ambiguous attempts and incomplete/errant usage and fences both `tokenBudget` (`budget:tokens`) and `costLimitUsd` (`budget:cost`); a cost warning reports either |

Sent is what the runtime can see: the request was admitted and the call that completes it was started.
Only a proven local pre-send refusal (`ProviderError.PreSend` before any network write, or a reviewer
returning `ReviewAttemptPreSendRefused` prior to dispatch) avoids fabricating request spend and
uncertainty. Every other error (including gateway HTTP 4xx/429/5xx statuses, transport drops, stream
cuts, and an ambiguous reviewer return with an empty `RequestID`) is settled once as a failed sent or
delivery-ambiguous attempt (one model request, local input plus any observed output estimate, and
`uncertainUsageRequests++`). Independent reviewer calls settle through the same `Spend` policy using
the actual resolved reviewer model/price evidence, preserving known usage from replies followed by
review parse, judgment, or storage errors rather than treating them as transport failures. A request
the runtime stops before dispatch (budget refusal or effort/output plan refusal) adds nothing to spend.

`prepareReview` prices the exact encoded request using `I = window.Estimate(request.Messages)`
(local estimator tokens, not billed BPE). It requires `0 < I <= C - O` for model context `C` and
output reserve `O = min(2048, configured output)` (2048 if unset). The same prepared bytes and
model pass `Loop.reviewAdmission` and dispatch once. Custom reviewers without a budgeter use
`max(1, window.Estimate(req))`. `Final` is split at UTF-8 boundaries into at most 16 KiB per segment.
Start with `b = min(answer bytes, 128 KiB)`; if context or the 256 KiB JSON limit is exceeded, try
`floor(b/2)` locally, refusing before dispatch if no candidate fits. A partial input keeps at most
`floor(b/2)` leading and `ceil(b/2)` trailing bytes, rounded inward. Missing byte intervals are
half-open. Only `full` or `chunked_full` can decide verification, never `partial_truncated`.

Overshoot: a request already sent is settled whatever its reply costs, and admission compares the limits
with the runtime's estimate of the request's input, not with the input or output the provider then
reports or bills. Neither local token estimates nor `max_tokens` guarantees an upper bound on upstream
provider accounting (for example hidden reasoning tokens, gateway/provider-side billing differences, or
internal retries inside one attempt are not bounded by client-side `max_tokens`). The last admitted
request may therefore take spend past `tokenBudget` or `costLimitUsd`; the limits govern **subsequent
admission**, not an invoice or a guarantee against an in-flight response exceeding a limit. Ordinary
runs start with a new allowance. Native `ChildResume` instead carries forward the original contract's
remaining budget across runs (ADR-0025). Proven unsent requests consume no allowance. Unknown delivery
or uncertain usage blocks further requests under either hard token or cost limit; missing prices alone
block only the cost limit.

A proposal records the effective limits of the run that proposed it, with its absolute time until approval. When the
user starts it, the child's budget is the tighter of the current child budget and the recorded limits, field by
field; zero is no limit. A proposal recorded before this format has no recorded policy and cannot start new work.
Approved host-only Hub jobs keep their existing admission.

### 7. Agent strategy

The default prompt (`agent.SystemPrompt`, a host prompt replaces it) states the run's purpose and a
general working method, never task-specific rules, and it names no tool (the prompt of commit `468df7e`,
2026-11-25; this section amended 2026-11-26). A task run works until the requested outcome is achieved and verified or
reports the blocker, and with a deadline puts a working, checked result before the reserve. A
conversation turn answers directly, changes the workspace only when asked, and ends the turn, not the
task (ADR-0006 D3). Both follow the user's intent within host policy and the active Workflow Contract;
inspect before editing; derive requirements from the task and observable evidence, with conventions and
past experience as hypotheses; choose among the offered tools for the next missing piece of evidence or
work and adjust after a failed call; check the actual deliverable against the acceptance criteria,
prefer an independent check, and say what passed and what remains unverified. Task runs are explicitly asked to deliver a working version early. Both purposes ask for a small probe before expensive operations. Notebook and background-job mechanics belong to the schemas of the tools actually offered, not unconditional prompt instructions. The runtime enforces what can be enforced (deadline, budget, the jobs gate, the
repeated-failure hint of the Task State, `max_steps`). No gate loops a run
without bound: the jobs gate refuses every final answer while a job is active and never lapses, so the
workflow, work-unit, check and job corrections are bounded by `max_steps`, the deadline, cancellation and the
budget.

### Engine API (consumed by Desktop)

`Jobs`, `Job`, `JobOutput`, `SubmitJob`, `CancelJob`; `Schedules`, `CreateSchedule`, `UpdateSchedule`,
`DeleteSchedule`; `DiagnosticLogs`, `DiagnosticStats`, `ExportDiagnostics`. JSON field names are camelCase.

## Consequences

- Schema v8 (`0007_jobs`, `0008_schedules`, both reversible). A v6 binary refuses a v8 database
  (`ErrSchemaTooNew`); `lcx db downgrade --to 6` drops jobs and schedules after a backup.
- Session deletion cancels the session's jobs, waits up to 10 s for every stopped one to end, and removes
  its jobs and scheduled tasks (`purgeTables`, cascade); the output files of those jobs are removed as soon
  as the rows are purged (a resumed deletion does the same; the sweep removes anything left), and
  `DeletionPreview` lists them (`jobOutput`).
- Session deletion removes the kept command output of every session it deletes before their rows, and with it
  any other session's copy that names one of them, as it empties the tool results that do. It fails if a file
  stays: the deletion is then pending and its resume tries again. `DeletionPreview` lists the deleted
  sessions' files (`commandOutput`).
- Background commands run concurrently with the run's foreground tools in the same workspace. The loop still
  executes tool calls one at a time; conflicting background commands are the model's responsibility, bounded
  by the per-run job limit.
- No new process, service or database. Memory: bounded queue and output buffers per job, one scheduler
  timer, one log writer goroutine.

## Alternatives considered

- A separate jobs database: avoids touching the session schema but splits deletion and backup; rejected.
- Logging through the journal table: synchronous SQLite writes on the agent path and no rotation; the
  journal stays the content-free durable trace and the diagnostics log is the bounded, lossy companion.
- A cost limit enforced by asking the model to stop: the model decides when to stop, so it cannot bound
  spend; rejected in favour of admission (§6).

## Planned amendments: verification, publication and explicit application (ADR-0030 v2.2)

[ADR-0030 v2.2](0030-verifiable-delegation-seats-and-merge-gates.md) is **Proposed**. All slices A–E are Planned; none changes current behavior here. Interactive humans, Personal assistants and Company PMs share verification primitives, not authority lifetimes. See §2.1–2.6 (D1–D6) for decisions, §3 for equations, §4.2 for staged migrations and §6 for the roadmap and acceptance gates.

- **A · Bound verification separately.** For one manually approved native order, `verifyMs` does not consume Worker `maxWallMs`; the parent deadline still caps both. Freeze read-only dependencies and preflight the baseline Guards in the verification sandbox before spending model budget. Give each check its own copy of the warmed cache. After revocation, cleanup and settlement use the limits frozen in the reservation, not the erasable order body.
- **A · Verify the actual candidate commit.** Target's `DispatchWitness` measures HEAD, index and disk together. Protect build configuration and `.gitattributes` at every depth. Use `H0` ignore rules: count but exclude new ignored files, never tracked changes. `SealCandidateTree` stages only the selected literal paths (`GIT_LITERAL_PATHSPECS=1`, `git add -f --`) in an isolated index. Match the exact path, mode and object delta, including deletions. Construct deterministic `C` before running each [approved check](0017-approved-checks-and-closed-episodes.md) at clean detached `HEAD=C` in a repository with independent Git metadata, OS-enforced read-only inputs and private scratch. Require fresh, closed verdicts; refuse if isolation is unavailable. Candidate-ref CAS is create-only: recover the same OID, never overwrite another. Only a bounded, path-free `VerificationCertificate` crosses stores as proof.
- **B · Publish to the delivery ref.** Pin batch `H0` from the latest delivery OID. Target serializes `Engine.VerifyAndPublishDeliveryRef` per ref under `mergeQueueLeaseID`. If `H_k = H0` and the proof remains valid, publish that exact `C` directly. Otherwise use `git merge-tree --write-tree` under isolated Git configuration, audit paths, protected areas and all `PinnedContracts`, construct `H_int` and repeat A's checks at detached `HEAD=H_int`. Human publication requires independent current approval, not a surviving execution grant. Recheck authority and lease, record `issuing` in Home's `bot_dispatch_merges`, then CAS `refs/lcx/delivery/<goalId>` without touching the user checkout. Recover by the intended OID (`C` or `H_int`): record success if included, reauthorize before retrying at `H_k`, or synthesize and verify again on `superseded_base`. An OID-only change does not reset stalls.
- **B · Apply to the workspace.** `worktrees.verifyAndApply` is a separate Target operation. Bind the delivery OID, branch, old HEAD and pre-apply index tree under current human authority (`CapWorktreesManage` + `CapGitWrite`). If mainline advances, synthesize and verify again. Check branch, index, disk and ignored collisions, disable hooks and use `--no-overwrite-ignore`. Even `--ff-only` is not atomic against external processes. Inspect the resulting state; `partial` / `outcome_unknown` prevents reapplication to that checkout until resolved. GC must retain unresolved application receipts without blocking cleanup of other eligible receipts. Allow explicit human reconciliation; never reset user files automatically.
- **C–D · Authority and exit.** Control turns and orders share `AvailableBudget`. Target fences the shared workspace in OMP's `issuing` transaction; an unconfirmed native checkout holds only itself. On broken shared assumptions, `report_contract_drift` terminates with `blocked_contract_drift`, releases `ChildSlot` and returns bounded facts bound to Core's `work_unit_id` and `contract_rev`. Separate authority epochs from scheduling revisions. Acknowledge only the contiguous prefix actually consumed; neither last-slot revocation nor merge cancellation may lose a wakeup. See the [planned amendments to ADR-0029](0029-managed-bots-and-continuous-goals.md) for pause reasons, accounting and recovery.
- **E · Facts, blind review and auxiliary routing.** Same-root `worker_messages` caps both events and total fan-out deliveries across the entire `RootID`; independent dispatches relay via the PM. Isolate `reviewer` / `security-reviewer` from sibling messages until their first verdict; acknowledge only injected rows via `seq IN (...)`. Unlike uncapped auxiliary `@commit` (15 s timeout, `@smol` fallback), managed `@vision` preflights the bounded batch using `window.Estimate(visionReq.Messages)`. For `N` images, admit and settle `N` vision requests plus one main request in the active Run, each once. Retraction of an `attachment_ref` propagates through `source_fences` and derivation lineage to descriptions and downstream artifacts.
