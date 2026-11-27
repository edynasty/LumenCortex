# P3 · Agents workspace — Core/Adapter capability inventory

> 只读调查（2026-11-27，scout `P3CapabilityScout`），模块 2 设计（[DESIGN.md](DESIGN.md)）的事实底稿。路径别名：`COREv014/` = Go 模块缓存里 Desktop 钉住的 Core v0.1.4；`COREmain/` = 本机 Core 工作树，调查后由主实施负责人核对为 `b21049c`（`git log -1`），即 §8 第 2 条的未知已消除；`DESK/` = 本工作树。行号随代码变动会漂移，以符号名为准。

Version aliases used in citations:

- `COREv014/` = `/Users/tangxingpeng/go/pkg/mod/github.com/edynasty/!lumen!cortex@v0.1.4/` (the module Desktop pins: `wt/desktop-2.0-workbench/go.mod:5`; checksum `go.sum:9`).
- `COREmain/` = `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/LumenCortex-Core/` (working tree; no git CLI was available in this run, so "main" = the checked-out files, not a specific commit. `docs/desktop-2.0/DESIGN_DECISIONS.md:167` names `b21049c` as the intended pin).
- `DESK/` = `/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/desktop-2.0-workbench/`.

Rule applied throughout: a capability is "present" only if a public Go symbol/field/event exists in the pinned Core **and** (where the row says so) the Desktop adapter forwards it. Anything else is marked NOT IN CORE or UNKNOWN, never assumed.

Legend for the gaps table (§7): **A** = available in Core v0.1.4 *and* exposed by the adapter; **B** = available in Core v0.1.4 but not exposed; **C** = only at COREmain; **D** = not in Core at all.

---

## 1. Sessions in Core v0.1.4 public API

### 1.1 Session fields

| Field | Core v0.1.4 | Adapter | Frontend |
|---|---|---|---|
| `id`, `createdAt`, `updatedAt` | `COREv014/runtime/engine.go:125-127` (`SessionInfo`) | `GetState`, `ListSessions`, `GetSession` (`DESK/app.go:110,114,118`; `DESK/frontend/wailsjs/go/main/App.d.ts:98,134,86`) | `state.sessions` → sidebar groups `DESK/frontend/src/App.tsx:185`, `DESK/frontend/src/app/presentation-model.ts:51` |
| `status` | `engine.go:128`; written values below | same as above | status labels `DESK/frontend/src/app/presentation-model.ts:38-49` |
| `provider`, `model`, `modelRef` (pinned catalog ref) | `engine.go:129-141` | same | `DESK/frontend/src/types.ts:385-398` (`Session`) |
| `agent` (pinned catalog agent) | `engine.go:139-140` | same | composer shows pinned agent `DESK/frontend/src/app/hooks/useAgentSelection.ts:10-15` |
| `goal` | `engine.go:141` | same | title fallback `DESK/frontend/src/lib/session-ui.ts:30-43` |
| `metadata` (raw JSON; the carrier for everything else) | `engine.go:142` | same | parsed by `sessionUI` `DESK/frontend/src/lib/session-ui.ts:30-52` |
| `final`, `usage`, `error` (`{kind,message,at}`) | `engine.go:143-145`; cause shape `COREv014/internal/agent/types.go:214-218` | same | `DESK/frontend/src/lib/session-status.ts` (`sessionCause`) |
| **title / pinned / archived** | **not first-class fields**: host metadata key `ui` — `COREv014/runtime/session_ui.go:13-17` | `UpdateSessionUI` (`DESK/app.go:120` region; `App.d.ts:256`) | written from sidebar `DESK/frontend/src/App.tsx:298-299`; read `session-ui.ts:36-38` |
| project/workspace binding | not on the session; the Engine owns one workspace, and a local session reports it — `COREv014/runtime/worktree.go:31-50` | `GetSessionRuntime` (`DESK/app.go:138`; `App.d.ts:92`) | `DESK/frontend/src/types.ts:167-171` |
| worktree binding | `metadata.runtime` decoded into `SessionRuntime{kind,path,branch,base,head,owner}` — `COREv014/runtime/worktree.go:19-29`; created by `AttachWorktree` `worktree.go:68`; event `worktree.created` `worktree.go:122` | `CreateSessionWithRuntime` (`DESK/app.go:134`) → `AttachWorktree` (`DESK/internal/backend/worktree.go:46-53`) | runtime chip `DESK/frontend/src/components/runtime/RuntimeIdentity.tsx` |
| delegation grant (thread standing grant, presentation-only) | `SessionUIState.Delegation` `session_ui.go:17`; normalized values `COREv014/runtime/tasks.go:37-40` | `UpdateSessionUI` patch `App.d.ts:256`; Start passes `AgentConfig.Delegation` `DESK/internal/backend/runtime.go:56-77,404` | `DESK/frontend/src/components/thread/DelegationControl.tsx:37` |

### 1.2 Lifecycle states (exact strings)

`COREv014/internal/agent/types.go:172-177`:

```
StatusRunning     = "running"
StatusInterrupted = "interrupted"
StatusWaitingGate = "waiting_gate"
StatusFailed      = "failed"
StatusCompleted   = "completed"
```

Plus the creation state `status: "created"` written by `COREv014/runtime/engine.go:476`. Stale-run recovery rewrites a durable `running` row to `interrupted` with cause kind `stale_run_recovered` (`COREv014/internal/session/reconcile.go:15,29,131`). Cause kinds the loop writes: `COREv014/internal/agent/types.go:180-193`.

No other status exists in v0.1.4 (no `paused`, no `waiting_approval` — see §2.5).

### 1.3 List / query / paging

- `Engine.ListSessions(ctx, limit, offset)` — `COREv014/runtime/engine.go:507`; storage order `ORDER BY updated_at DESC` — `COREv014/internal/session/store.go:164,172`.
- `Engine.Session(ctx, id)` — `engine.go:499`. `SessionHandle.RecentMessages(limit)` — `engine.go:519`. `MessagePage(beforeSeq, limit)` — `COREv014/runtime/messages.go:11`.
- `Engine.Recall(ctx, query, limit, exclude)` — session ranking by query — `COREv014/runtime/threads.go:88`; `ReadThread` — `threads.go:82`; both **not exposed** (adapter has no `Recall`; `ReadThread` only indirectly through `ThreadNotes`, `App.d.ts:250`).
- **No filter parameters** (no status/title/pin/archive/agent filter) in `ListSessions`; grouping is client-side.
- Adapter also exposes `GetState` which internally lists the newest 100 (`DESK/internal/backend/runtime.go:166-190`); the frontend never calls `bridge.listSessions` except at `DESK/frontend/src/lib/bridge.ts:211` (no UI usage found).

### 1.4 Parent/child, sub-agent, delegation

| Thing | Evidence |
|---|---|
| Durable relation table: `Relation{ParentSessionID, ChildSessionID, Kind, CreatedAt, Metadata}`; `Kind` defaults "subagent" `COREv014/internal/session/relations.go:11-17,44-46` | adapter reads via tree only |
| Relation kinds `subagent` / `execution` `COREv014/runtime/tasks.go:33-36` | — |
| Child link also mirrored into `metadata.subagent{parentSessionId,mode}` `COREv014/runtime/subagents.go:86-92`; frontend reads it `DESK/frontend/src/lib/session-ui.ts:44-51` | — |
| `SubagentNode{sessionId,parentSessionId,kind,mode,agent,goal,status,final,active,createdAt,updatedAt,runtime,children}` `COREv014/runtime/subagents.go:24-42`; tree bounded to depth 4 / 100 nodes `subagents.go:18-21`, `:287-347` | `GetSubagentTree` `DESK/app.go:475`; `App.d.ts:100`; `bridge.ts:322` → `DESK/internal/backend/subagents.go:12` |
| Sub-agent tool: `spawn_subagent` (+ optional `agent` enum), `list_subagents`, `wait_subagent` (≤60s) `COREv014/internal/toolset/subagents.go:60-88` | none (agent-facing, not host API) |
| Execution-task delegation: `start_task` `COREv014/internal/agent/delegation.go:19,81`; host starts a proposal `RunSupervisor.StartProposedTask` `COREv014/runtime/tasks.go:161` | `StartProposedTask` `DESK/app.go:286`; `App.d.ts:234`; `bridge.ts:245` |
| `ExecutionTask{sessionId,parentSessionId,taskId,base,runtime,status}` `COREv014/runtime/tasks.go:54-65` | type alias `DESK/internal/backend/tasks.go:11` |
| `task_result` delivery rows for terminal children (completed/failed/interrupted/waiting_gate) `COREv014/runtime/tasks.go:521-563` | frontend renders via `TaskResultNotice` `DESK/frontend/src/components/thread/TaskResultNotice.tsx:26` |
| Child limit `concurrency.maxChildrenPerParent`, refuses a Start rather than queueing `COREv014/runtime/supervisor.go:191-199`; error `ErrSubagentLimitExceeded` `subagents.go:18` | surfaced as text only |

### 1.5 Copy / fork sessions

**NOT IN CORE (v0.1.4).** I enumerated every exported `*Engine` / `*RunSupervisor` / `SessionHandle` method in `COREv014/runtime/*.go` (resulting list spans `engine.go:444,499,507,519`, `tasks.go:161,496`, `taskstate.go:49,76,116,123`, `threads.go:82,88`, `worktree_handoff.go:40,124`, `checks.go:193,224,244,254`, `subagents.go:287,349`, `session_ui.go:28`); none is a fork/duplicate. A case-insensitive search for `Fold|Fork|Duplicate|CopySession|Clone` over the module returns only `slices.Clone` in `COREv014/config/agents.go:381` and similar. The only way to produce a new session is `NewSession` (`engine.go:444`), `ImportSession` (`COREv014/runtime/session_import.go:241`, a new imported session) or a child spawn. Desktop's own gap matrix records this: `DESK/docs/desktop-2.0/LC_DESKTOP_FEATURE_GAP_MATRIX.md:198` (`CORE-REQ-09`); `DESIGN_MASTER.md:72`.

---

## 2. Runs and events

### 2.1 Event envelope

`Event{Seq, At, Type, SessionID, Data json.RawMessage}` — `COREv014/pluginapi/pluginapi.go:79-85`; `runtime.Event` is an alias `COREv014/runtime/events.go:10`. Published by `eventBus.publish` `COREv014/runtime/events.go:79-120`.

Adapter: one Wails channel — `DESK/app.go:61-79` (`Events(256)`, `EventsEmit(ctx,"runtime:event",event)`). Frontend: `onRuntimeEvent` `DESK/frontend/src/lib/bridge.ts:371-383`; collected in `useRuntimeEvents` `DESK/frontend/src/app/hooks/useRuntimeEvents.ts:20-46` (keeps last 180, `:7`).

Delivery is **best-effort**: a full buffer drops the subscriber's oldest event and increments `Dropped` (`events.go:88-118`); `EventStats` exists (`engine.go:430`) but is **not exposed** by the adapter. Events are *not* durable — the durable record is the transcript + Task State + checkpoints.

### 2.2 Event catalogue emitted by Core v0.1.4 (and forwarded verbatim)

| Type | Emitter (file:line) | `data` fields |
|---|---|---|
| `session.start` | `COREv014/runtime/engine.go:486` | `goal` |
| `run.started` | `COREv014/runtime/supervisor.go:154` | `startedAt` |
| `run.stopped` | `supervisor.go:179` | `error?` |
| `session.message` | `COREv014/runtime/agent.go:342-346` | `seq, role, origin?` (`origin` ∈ task_result/resume/imported notices, `COREv014/runtime/session_import.go:461-466`) |
| `session.complete` | `COREv014/internal/agent/loop.go:330` | `step` |
| `session.interrupted` / `session.failed` | `loop.go:604-610`; panic path `:627` | `kind, error` (`stack` on panic) |
| `tool.start` | `loop.go:348` (agent tools); `engine.go:546` (host shell) | `step, toolCallId, name, args`; shell: `name:"shell", command` |
| `tool.output` | `loop.go:366`; `engine.go:557` | `step, toolCallId, name, stream, chunk`; shell: `name, stream, chunk` |
| `tool.end` | `loop.go:384`; `engine.go:569` | `step, toolCallId, name, ok, denied`; shell: `name, command, exitCode, stdoutBytes, stderrBytes` (`engine.go:562-569`) |
| `llm.request` | **not found in v0.1.4** (absent from every `publish("…")`/`emit`); present at `COREmain/runtime/diagnostics_test.go:345` — UNKNOWN whether an unlisted emit exists | — |
| `workflow.gate_waiting` | `loop.go:183` | `step, gates` |
| `workflow.transition` | `loop.go:395` | `step, from, to, reason` |
| `workflow.facts` | `loop.go:392` | `step, facts` |
| `workflow.blocked_final` | `loop.go:274` | `step, reason` |
| `workflow.approved` | `COREv014/runtime/agent.go:444` | `gate, actor, transition, workflow` |
| `tools.deferred` | `loop.go:237` | `step, requested, executing` |
| `work_unit.blocked_final` | `loop.go:290` | `step, remaining` |
| `checks.blocked_final` | `loop.go:299` | `step, checks` |
| `task_state.changed` | `loop.go:519,552`; `taskstate.go:186` | `version, reason` |
| `task_state.edits_applied` | `loop.go:461` | `version, edits` |
| `task_state.edit_queued` | `taskstate.go:110` | `seq` |
| `task_state.resolved` | `loop.go:481`; `taskstate.go:258` | `state, by` |
| `task_state.evidence_unavailable` | `loop.go:473`; `taskstate.go:229` | `error` / `reason, error` |
| `context.reset` | `taskstate.go:143` | `windowStartSeq` |
| `checkpoint.saved` / `checkpoint.error` | `loop.go:557-566` | `reason` / `reason, error` |
| `subagent.spawned` | `subagents.go:146` | `childSessionId, goal, agent` |
| `subagent.stopped` | `subagents.go:368` | `childSessionId, status?, final?, error?` |
| `subagent.event` | `agent.go:374` | `childSessionId, eventType, data` (`subagents.go:380-387`) |
| `task.started` | `tasks.go:323` | task payload |
| `task.delivered` | `agent.go:350` | `count` |
| `check.accepted` | `checks.go:271` | `check, seq, provenance` |
| `worktree.created` / `.applied` / `.removed` | `worktree.go:122`; `worktree_handoff.go:178`; `worktree_safety.go:525` | `branch/path…`; `branch, commits, targetHead`; cleanup plan data |
| `skills.loaded` / `skills.error` | `agent.go:318,310` | skills payload / `error` |
| `lsp.started` / `.stopped` | `COREv014/runtime/lsp.go:27,51` | `…`/`workspace` |
| `mcp.started` / `.stopped` | `COREv014/runtime/mcp.go:65,86` | `…` |
| `plugin.failed` / `plugin.hook.failed` | `COREv014/runtime/plugins.go:387,693` | `pluginId, error` |
| `session.imported` | `COREv014/runtime/session_import.go:267` | import result payload |

Frontend consumption of these is selective: `run.started/run.stopped/session.complete/session.interrupted/workflow.*` trigger a workspace re-read (`DESK/frontend/src/app/hooks/useRuntimeEvents.ts:26-37`); `subagent.*` re-reads tree+checkpoints, `session.*`/`tool.end`/`workflow.*` re-reads transcript (`DESK/frontend/src/app/hooks/useSessionRuntimeState.ts:166-190`); `task_state.*`/`run.*`/`worktree.*`/`task.*`/`subagent.event` re-read Task State (`DESK/frontend/src/components/inspector/useTaskState.ts:8-25`).

### 2.3 Run lifecycle / active-run source of truth

`RunSupervisor` is process-local: `ActiveRun{sessionId,startedAt,cancelRequested}` `COREv014/runtime/supervisor.go:19-23`; `Active/ Runs` `:230,237`. Desktop merges `supervisor.Runs()` into `WorkspaceState.activeRuns` (`DESK/internal/backend/runtime.go:166-190`); frontend derives `activeRunIds` and "running elsewhere" (`DESK/frontend/src/lib/session-status.ts:25-27`). A session whose durable status is `running` but is not in `activeRuns` is shown as "running elsewhere" (`DESK/frontend/src/app/presentation-model.ts:38-49`). Starting a session already running (in any process) fails `ErrRunHeld` (`COREv014/runtime/engine.go:44-46`; adapter maps sentinel `DESK/internal/backend/runtime.go:19`).

### 2.4 Tool invocation events

Emitted per tool call, in order, with stable `toolCallId` (agent loop) — `loop.go:348,366,384`; the tool result row (`ok`, `denied`) is also committed to the transcript. `denied: true` is how a policy refusal appears (`COREv014/internal/toolset/toolset.go:222` spec permission tiers; denial path `COREv014/internal/agent/delegation.go:88`). Shell commands the *host* runs emit the same three names without `toolCallId` (`engine.go:546-569`).

Frontend renders tool activity from the transcript tool rows (`DESK/frontend/src/components/thread/WorkGroup.tsx:107`, metadata parse `:25-52`) and the event-derived milestone list (`DESK/frontend/src/components/inspector/milestones.ts:46-80`, `tool.end` at `:58`).

### 2.5 Approval / permission requests

- **Only mechanism in v0.1.4: workflow human gates.** A pending gate makes the run end with `waiting_gate` (`COREv014/internal/agent/loop.go:174-183`; cause kind `workflow_gate`, `internal/agent/types.go:189`); the run lock is released. The host answers with `Engine.ApproveWorkflowGate(ctx, sessionID, gateID, actor)` (`COREv014/runtime/agent.go:419-444`), which writes a Task State version (reason `user`) and publishes `workflow.approved`; the status stays `waiting_gate`, and **the host must then Start the session again** (`agent.go:427-431` comment; `docs/adr/0014-per-call-approval-above-the-ceiling.md:23-25`).
- Payload: gate list is in the workflow summary (`WorkflowSummary` `COREv014/runtime/agent.go:400-416`; `pendingGates[{id,type,title,description}]` typed in `DESK/frontend/src/types.ts:412-426`).
- Adapter: `ApproveWorkflowGate` (`App.d.ts:20`; `DESK/app.go:298`; `bridge.ts:248`). Frontend: inline card `DESK/frontend/src/components/thread/ApprovalCard.tsx:16-17` (filters `type === "human"`); action approves then, if no human gate remains, starts a run — `DESK/frontend/src/app/hooks/useAgentActions.ts:153-171`.
- **Scopes ("once" / "always") do not exist.** Policy is a per-Start tier (`read-only|workspace|full`, validated `DESK/internal/backend/runtime.go:472-481`) intersected with the agent ceiling; a tool above the tier is hidden/denied, never prompted (`COREv014/docs/adr/0014-per-call-approval-above-the-ceiling.md:6` — **Status: Proposed (design only; implementation waits for owner acceptance)**; no `waiting_approval`, no `approval.requested`, no approval store in v0.1.4 code — searched `waiting_approval|Askable|PendingApprovals|approval.requested` over the whole module: only the ADR doc matches). Same at COREmain: `approvals.go` there is **check-set approval** (ADR-0017), not per-tool-call (`COREmain/runtime/approvals.go:175,218,256,294`), and `waiting_approval` still appears only in docs.

### 2.6 Interruption / cancel

- `RunSupervisor.Cancel(sessionID)` sets `cancelRequested` and cancels the context (`COREv014/runtime/supervisor.go:215-228`).
- `RunSupervisor.CancelSubtree` cancels the session and every descendant this process runs, returning the ids (`COREv014/runtime/tasks.go:496-521`); runs in another process are unreachable.
- Terminal outcome is `interrupted` with kind `cancelled` (`internal/agent/types.go:29`; `loop.go:606-610`), event `session.interrupted`.
- Adapter: `CancelSubtree` only (`App.d.ts:22`; `DESK/app.go:290`; `backend/tasks.go:28`); `bridge.ts:246`; UI Stop in `DESK/frontend/src/app/hooks/useAgentActions.ts:140-151` and per-child stop `DESK/frontend/src/app/hooks/useThreadTasks.ts:62-83`.

### 2.7 Queued messages

**NOT IN CORE (v0.1.4).** Checked all of `COREv014/runtime/*`: no message queue, no steer/interject. What exists is the **Task State edit inbox** (host edits queued and applied at the next step/Start): queue + `PendingEdits` (`COREv014/runtime/taskstate.go:33-42,99-110`; `COREv014/internal/session` inbox rows), event `task_state.edit_queued`. Desktop surfaces it as a notice (`DESK/frontend/src/components/inspector/TaskStatePanel.tsx:192-193`). Follow-ups are simply a new Start with `Input` (`ContinueAgent` → `startAgent(input)` `DESK/internal/backend/runtime.go:372-404,429`). At COREmain a steer queue exists: `agent.steer.queued` (`COREmain/runtime/hub_control.go:663`), `SteerAgent` (`:652`).

---

## 3. Tasks / plans / todos / timeline

### 3.1 What Core exposes per session

`TaskStateInfo{sessionId, version, pendingEdits, state, obligations, readyForReview, evidenceError}` — `COREv014/runtime/taskstate.go:33-47`. `state` is `taskstate.State` (`COREv014/internal/taskstate/state.go:35-58`):

| Field | Meaning | Evidence |
|---|---|---|
| `brief` | replaces the goal in the Task State block (≤4096 B) | `state.go:43,26` |
| `references[]` (`kind path|thread, target, note, state included|excluded|suggested, by, at`) | context refs | `internal/taskstate/references.go:45` |
| `resolution` (`open|done|dropped`, by `user|evidence|reopen`, actor, at, refs, cancelledUnits) | "is the objective finished", independent of run status | `internal/taskstate/resolution.go:12-36` |
| `workUnits` (`version, order, items, activeId`) → `WorkUnit{id,goal,description,status,risk,requiredEvidence,checks,dependsOn,evidence,checkResults,summary,createdAt,updatedAt,completedAt}`, statuses `pending|active|blocked|verifying|completed|failed|cancelled` | the "todos"/plan | `internal/taskstate/workunit.go:20-63` |
| `workflow` (snapshot: definition, currentAction, facts, status, history) | host workflow | `state.go:47`; `WorkflowSummary` `runtime/agent.go:400` |
| `progress` (`sameFailureCount,maxRepeatedFailure,noProgressSteps,lastFailure,failures`) | stall detection | `internal/taskstate/progress.go:12-18` |
| `windowStartSeq` | context window start | `state.go:53-55` |
| `tasks[]` → `Task{id,objective,state proposed|started,agent,sessionId,proposedAt,startedAt,bounds}` | execution-task proposals | `internal/taskstate/tasks.go:19-45` |
| `taskResults` map `childSessionId → TaskMark{seq,status}` | delivery cursor | `tasks.go:58-63` |
| `notes[]` (`id,text,by agent|user,cites[{path,blob}],at`), `noteSeq` | thread notes | `internal/taskstate/notes.go:37` |

Derived, not stored: `obligations` (`work_units|gate|workflow|checks|pending_application|tasks`) `COREv014/internal/taskstate/resolution.go:38-50,109-133`; `readyForReview` (`:170-172`); auto-`done` by evidence (`:152-168`).

### 3.2 Events / API for tasks

- Read: `Engine.TaskState` (`taskstate.go:49`; no lock, works during a run). Edit: `EditTaskState` (`:76`) with `Brief|Reference|Resolve|Note`; `ResolveThread` (`:116`); `ResetContext` (`:123`). Companion `WorkflowSummary`/`ApproveWorkflowGate` (`runtime/agent.go:400,419`).
- Events listed in §2.2: `task_state.*`, `context.reset`, `workflow.*`, `work_unit.blocked_final`, `checks.blocked_final`, `task.started`, `task.delivered`.
- Durable milestone record besides Task State: **checkpoints** `Checkpoint{sessionId,seq,at,reason,json}` (`COREv014/internal/session/relations.go:18-24`; append `:127`), written by the loop with reasons `agent.resume`, `agent.safe` (`loop.go:158,178,408,430`), and by Core with `subagent.spawn`, `subagent.start_failed`, `subagent.stopped`, `task.started` (`subagents.go:122,139,367`; `tasks.go:322`).

### 3.3 What Desktop actually has

- Inspector **Task** pane: brief/references/notes/resolution/obligations/execution tasks — `DESK/frontend/src/components/inspector/TaskStatePanel.tsx:134-143`; data `bridge.taskState`/edits `:249-259`.
- Thread resolution chip + execution task cards + delegation + `task_result` rows — `DESK/frontend/src/app/ThreadTasksLayer.tsx:44-110`; tasks from `state.tasks` `DESK/frontend/src/app/hooks/useThreadTasks.ts:89`.
- Context page (module 5) reads Task State for every bound thread to build its thread→file/thread→thread graph: `DESK/frontend/src/components/context/useContextPage.tsx:51-100` (load at `:83`). It is *not* a task timeline; it consumes `brief/references/notes/resolution` + subagent parent links.
- **Timeline**: no durable task timeline API. The thread's "activity/milestones" list is derived purely from the in-memory event stream (`DESK/frontend/src/components/inspector/milestones.ts:46-80`, rendered `MilestoneList.tsx:35`), so it is lost on reload and truncated (180 events). Durable history available: transcript rows, checkpoints, check results, Task State versions. There is no `timeline` endpoint in Core v0.1.4 or COREmain.

---

## 4. Changes and delivery evidence

### 4.1 Present in v0.1.4 (and what the adapter does with it)

| Capability | Core v0.1.4 | Adapter | Frontend |
|---|---|---|---|
| per-session working-tree status/diff + stage/unstage/revert/commit/push | `Engine.SessionGitStatus/SessionGitDiff/SessionGitStage/SessionGitUnstage/SessionGitRevert/SessionGitCommit/SessionGitPush` — `COREv014/runtime/repository.go:19-56` (session variants); engine delegates to the session's worktree `worktree.go:80-120` | `DESK/internal/backend/worktree.go:193-250`; `App.d.ts` SessionGit* | Review page: `DESK/frontend/src/components/review/useReviewState.ts:22-38,54`; GitHub-style diff `ReviewDiffViewer.tsx` |
| worktree inspection (role owner/borrower/uncertain, dirty, ignored, unapplied commits, head, digest) | `WorktreeInspection` `COREv014/runtime/worktree_safety.go:56`; `InspectSessionWorktree` | `DESK/internal/backend/worktree.go:143` |
| **handoff plan** (`targetBranch/targetHead/sourceHead/commits/sourceFiles/targetFiles/overlappingFiles/sourceDirty/targetDirty/canApply/blockedReason`) | `WorktreeHandoffPlan` `COREv014/runtime/worktree_handoff.go:18-32`; `Engine.WorktreeHandoffPlan` `:40` | `App.d.ts:260`; `DESK/app.go:160`; `backend/worktree.go:275` | `useWorktreeHandoff` `DESK/frontend/src/components/review/useWorktreeHandoff.ts:36`; card `WorktreeHandoffCard.tsx:32-60` |
| **apply** (cherry-pick commits onto main checkout) + `worktree.applied` | `ApplySessionWorktree` `worktree_handoff.go:124-191`; `WorktreeApplyResult` `:34-38` | `App.d.ts:18`; `DESK/app.go:164` | `useWorktreeHandoff.apply` `:44-60` |
| **conflicts** (same path owned by several worktrees) `WorktreeConflict{path,owners}` | `COREv014/runtime/worktree_conflicts.go:18-23` | `App.d.ts:258` | `useReviewState.ts:80` |
| **checks** (`CheckSpec{id,kind,command,schema,files,timeout,required,source}`, `CheckInfo{spec,satisfied,deciding,newest}`, `ChecksInfo{sessionId,env,checks,warnings}`) | `COREv014/runtime/checks.go:174-190`; specs from config `COREv014/config/types.go:278-299` | `GetSessionChecks` `App.d.ts:90`, `GetCheckResults` `:60`, `GetCheckArtifact` `:58`, `AcceptCheck` `:16`; `backend/checks.go:29,38,47,61` | Checks tab `DESK/frontend/src/components/inspector/ChecksPanel.tsx:37-120`; `useChecks.ts:45,97,117`; review strip `CheckSummary.tsx:25-33` |
| check evidence in the completion rule | `checkEvidence` `COREv014/runtime/checks.go:75-92`; `Evidence.Checks` `internal/taskstate/resolution.go:54-58` | via `TaskStateInfo.obligations/readyForReview` | `ThreadTasksLayer.tsx:69-88` |
| **worktree cleanup / delete-session** matrix + typed refusals | `COREv014/runtime/worktree_safety.go` (`ErrWorktreeDirty/…`), `WorktreeRefusal` classification adapter-side `DESK/internal/backend/worktree.go:74-140` | `App.d.ts` RemoveSessionWorktree/DeleteSession | `WorktreeCleanupDialog.tsx` |

Names checked: `WorktreeHandoff`→`WorktreeHandoffPlan` ✓ v0.1.4; `VerifyDelivery` ✗ v0.1.4; `DeliveryPlan` ✗ (does not exist even at main — see below).

### 4.2 Only at Core main (COREmain)

| Capability | Evidence | Adapter? |
|---|---|---|
| **Delivery contract + verification**: `DeliveryContract{files{branch,commit,baseHead,baselineIssues}, …}`, `DeliverySnapshot`, `DeliveryResult{status,runId,files,missing,issues}`, statuses `pending|verified|failed|verification_unavailable` | `COREmain/internal/taskstate/delivery.go:13,31,40-45,60-75` | no |
| `Engine.VerifyDelivery` (read-only re-verification of a **completed** execution) + `delivery.result` event | `COREmain/runtime/delivery.go:35-88`; event `:88` | no |
| **Check-set approval (ADR-0017)**: `CheckApprovalState`, `ApproveChecks`, `ApproveConstraintBinding`, `RevokeApproval`; events `checks.approved/binding_approved/revoked` | `COREmain/runtime/approvals.go:175,218,256,294,235,285,314` | no |
| **Verification/claims/review surface**: `LifecycleRequest/Result/Outcome`, `DispatchExecutionHook`, `SessionClaims/AddSessionClaim/SettleSessionClaim`, `SessionVerification`, `VerificationView/AttemptView/ReviewView/CoverageView` | `COREmain/runtime/verification.go:105-145,257,628-739` | no |
| **Capability catalog** (`Capabilities`, `SetCapabilityEnabled`, `ToolSchemaCost`, `capability.changed`) | `COREmain/runtime/capabilities.go:128,502,664,610` | no |
| **Session locator/catalog** (`LocatorCatalog`) | `COREmain/runtime/catalog.go:26` | no |
| **Multi-agent hub**: `HubSnapshot`, `ConfigureHub`, `Hub()`, `SteerAgent`, `agent.steer.queued`, task leases, worker messages | `COREmain/runtime/hub.go:35,43,214`; `hub_control.go:652,663,755,771`; `hub_leases.go:100`; `hub_messages.go:19` | no |
| **Attention signal** `attention.updated{targetSessionId,count,truncated}` | `COREmain/runtime/threads.go:331` | no |
| **Jobs/schedules** (`job.state{jobId,sessionId,runId,scheduleId,source,state,exitCode}`) | `COREmain/runtime/jobs.go:133`; `docs/adr/0019-execution-runtime.md:170` | no |
| **Notebooks** (`execution_notebook.cell`, `execution_notebook.artifact`) | `COREmain/runtime/execution_notebooks_run.go:757`; `internal/session/notebooks.go:46-79` | no |
| **Write leases / file revisions / edit diff** | `COREmain/runtime/editing.go:35,47,60,73,134,146` | no |
| **Context graph** `GetContextGraph` | `COREmain/runtime/context_graph.go:67` | no |
| **Agent debugger** (`AgentDebugSnapshot`, `ControlAgentDebug`, `debug.agent.state`, DAP) | `COREmain/runtime/agent_debugger.go:24,40,382` | no |
| **Diagnostics** (`DiagnosticLogs/Stats/Trace/Export`) | `COREmain/runtime/diagnostics.go:357,431`; `diagnostics_trace.go:67` | no |
| `Message.Withheld` flag (privacy projection) | `COREmain/runtime/engine.go:223-226` | no |

Note: `SessionInfo` is **identical** at main (`COREmain/runtime/engine.go:197-220` vs `COREv014/runtime/engine.go:124-145`) and status strings are unchanged (`COREmain/internal/agent/types.go:260-264`), so nothing in §1 changes if the pin moves.

---

## 5. Notifications / attention

### 5.1 What Core v0.1.4 emits that means "needs you"

There is **no dedicated needs-you / attention / inbox API or event** in v0.1.4. Verifiable signals are:

| Signal | Evidence | Notes |
|---|---|---|
| durable `status = waiting_gate` | `COREv014/internal/agent/types.go:175`; set `loop.go:174` | approval pending; run lock released; needs a Start after `ApproveWorkflowGate` |
| durable `status = failed` / `interrupted` + `error{kind,message,at}` | `types.go:173,174,177,214-218` | terminal, needs a decision |
| `run.stopped` with `error` | `supervisor.go:179` | per-run end |
| `session.interrupted` / `session.failed` | `loop.go:604-610` | cause kind |
| `workflow.gate_waiting` / `workflow.blocked_final` | `loop.go:183,274` | in-run blocking |
| `task_state.evidence_unavailable` | `loop.go:473`; `taskstate.go:229` | evidence could not be read — cannot be presented as "verified" |
| `checks.blocked_final` / `work_unit.blocked_final` | `loop.go:299,290` | completion refused |
| child `waiting_gate` / `failed` reaching the parent as `subagent.event` / `task_result` | `agent.go:374`; `tasks.go:521-563` | parent must surface it |
| `TASK_STATE` obligations + `readyForReview` | `taskstate.go:33-47`; `resolution.go:38-50,170` | derived "ready for review", no evidence |

At COREmain there is additionally `attention.updated` (`COREmain/runtime/threads.go:331`) and hub blocking events `worker.task.blocked` (`COREmain/runtime/hub.go:270`) — not in v0.1.4.

### 5.2 Desktop's existing attention surfaces (where their data comes from)

| Surface | File | Source |
|---|---|---|
| Sidebar groups **needs you / running / pinned / recent / archived** | built in `DESK/frontend/src/app/presentation-model.ts:51-107`; keys at `:99-103` ("attention" = 需要你 `:99`, i18n `DESK/frontend/src/lib/i18n/app-copy.ts:15,1107`) | `WorkspaceState.sessions` (`GetState`) + `activeRuns`; classification: `archived` → archived (`:85`), active/elsewhere → running (`:78-83`), `waiting_gate|failed|interrupted` → attention (`:70-77`), `pinned` → pinned, else recent. Child sessions are skipped (`:65`). |
| status label incl. "running elsewhere" | `presentation-model.ts:38-49`; `session-status.ts:25-27` | durable status + `ActiveRun` presence |
| **Focus Pulse** | `DESK/frontend/src/workbench/pulse/focus-pulse.ts:6,37-53,57-70` | `agentPulseItems` maps only `waiting_gate→approval`, `failed→failed`, `interrupted→blocked`; running threads excluded (`:60`). Wired at `DESK/frontend/src/app/WorkspaceChrome.tsx:117,146-148,291-297` (badge on the non-current mode segment). |
| a11y announcement (live region) | `DESK/frontend/src/app/hooks/useRunAnnouncement.ts:1-30`; used by shell | run start/stop snapshot diff |
| rail attention count | `DESK/frontend/src/app/WorkspaceChrome.tsx:158` | same attention group |

### 5.3 Notification inbox / OS notification

**Not implemented, and no Core support is needed or available for an inbox.** No bell, no inbox list, no unread state, no `Notification` API call in the Go adapter (searched `toast|Notification` in `DESK` — only CSS tokens and docs; `go-toast` is an indirect dependency in `go.mod:11` but unused). Docs: `DESK/docs/desktop-2.0/DESIGN_DECISIONS.md:185-197` (inbox goes into the Focus Pulse popover, no extra bell; OS notification is PROTOTYPE_REQUIRED), `CARBON_RECOMMENDED_CHANGES.md:160-186`, gap matrix `LC_DESKTOP_FEATURE_GAP_MATRIX.md:92` ("事件有 / 有 attention.updated" = only Core HEAD).

---

## 6. Inspector

Tabs are exactly `"task" | "files" | "window" | "checks" | "run"` — `DESK/frontend/src/components/inspector/inspector-types.ts:12`; strip built in `Inspector.tsx:58-105`; body wiring `WorkspaceInspector.tsx:70-160`; the Agents workspace mounts it with the currently selected session (`DESK/frontend/src/app/AgentsInspector.tsx:20-70`).

| Tab | What it reads | Adapter call | Evidence |
|---|---|---|---|
| **Task** | brief, references (include/exclude/remove), notes, resolution, obligations, pending edits, evidence error, execution tasks (proposed/started, start/stop, open child) | `GetTaskState`, `SetTaskBrief`, `EditTaskReference`, `EditTaskNote`, `ResolveThread`, `ResetContext`, `StartProposedTask`, `CancelSubtree` | panel `TaskStatePanel.tsx:134-341`; calls `useTaskState.ts:41-95`; `bridge.ts:249-259,245-246` |
| **Files** | lazily loaded directory tree of the open workspace (one Core listing per expanded dir; reveal in Finder) | `ListDir` (and `SessionListDir` exists) | `FilesPanel.tsx:38-63`; `useDirTree.ts:31-60`; `bridge.listDir` `App.d.ts` ListDir |
| **Window** | Task State context window + `ResetContext`; working memory/pressure from Health; recent checkpoints (last 10) | `GetTaskState`, `ResetContext`, `GetState` (health), `GetSessionCheckpoints` | `WindowPane.tsx:27-80` |
| **Checks** | configured checks, satisfaction at current fingerprint, result history (logs/diffs via artifacts), accept a check | `GetSessionChecks`, `GetCheckResults(beforeSeq,limit)`, `GetCheckArtifact`, `AcceptCheck` | `ChecksPanel.tsx:37-123`; `useChecks.ts:45,82,97,117` |
| **Run** | model/policy/maxSteps controls; **subagent tree** (opens child); **LSP** start/stop/status/diagnostics; **shell** action; bounded **activity/milestone** list (from events) | `StartAgent`/`ContinueAgent` indirectly via composer; `GetSubagentTree`; `StartLSP/StopLSP/GetLSPStatus/GetLSPDiagnostics`; `RunShell` | `RunSettingsPanel.tsx:114-292`; subagent table `SubagentTreePanel.tsx:61-82`; milestones `MilestoneList.tsx:35`, `milestones.ts:46-80` |

Notes:
- **Checkpoints** are shown only in the Window pane as a list (`WindowPane.tsx:58-80`); there is no checkpoint-resume action exposed (Core has resume internally via `agent.resume` checkpoint `loop.go:158`, but no host API).
- **LSP** host API in v0.1.4 is much larger than the adapter (`LSPHover/Definition/References/DocumentSymbols/WorkspaceSymbols/Rename` — `COREv014/runtime/lsp.go:70-118`); adapter exposes only Start/Stop/Status/Diagnostics (`App.d.ts` GetLSP*), so navigation is **available in Core, not exposed**.
- **Inspector subject protocol + pin (RC-ENH-02): NOT IMPLEMENTED.** No `InspectorSubject`, no pinned subject state in the layout; the inspector is hard-bound to `selectedSessionId` (`AgentsInspector.tsx:20-40`; `WorkspaceInspector.tsx:44-53`). A search for `subject|inspectorSubject|pinnedSubject` in `frontend/src` matches only an animation test (`DESK/frontend/src/test/architecture.test.ts:135`). Requirement text: `DESIGN_DECISIONS.md:169-179`; `CARBON_RECOMMENDED_CHANGES.md:138-160`. Core has no concept of a subject either (RUN-ONLY-ON-SESSION APIs above). This is **UI state only — no Core blocking**.

---

## 7. Gaps table (P3 features)

| # | Feature | Verdict | Evidence / what is actually available |
|---|---|---|---|
| 1 | **Home (input-first)** | **A** (already built in 1.x) | Route `{kind:"new-task"}` `DESK/frontend/src/app/workspace-route.ts:5-8`; entry `DESK/frontend/src/App.tsx:210-213`; composer `NewTaskComposer.tsx:56-73`; data it needs: `GetConfigState`, `GetAgents`, models — `bridge.ts`. Docs: `DESIGN_MASTER.md:70` ("1.x 已有输入优先首页；2.0 改版待设计"). No new Core capability required. |
| 2 | **Agent session page** | **A** | `ThreadWorkspace.tsx:127-349`; messages `MessagePage`/`RecentMessages` (`App.d.ts:136,170`); run `StartAgent/ContinueAgent` (`:228,24`); runtime events §2.2. |
| 3 | **All Sessions — List** | **A data / no UI**; Core has **no** list-query features | Data: `GetState`+`ListSessions` (`App.d.ts:98,134`; `backend/runtime.go:166-193`), ordered `updated_at DESC` (`store.go:172`). Current UI is only the 1.x sidebar (`ThreadsSidebar.tsx:1-100`); docs `DESIGN_MASTER.md:71` "未实现（侧栏列表是 1.x 的）". Filtering/search by status/title/agent must be client-side: no filter params in `ListSessions` (`engine.go:507`); session ranking exists but unexposed (`Recall` `threads.go:88`) → **B**. |
| 4 | **All Sessions — Board grouped by Core status** | **A data / no UI**; no board/drag in Core (**D**) | Columns can only be the six durable statuses (`internal/agent/types.go:172-177` + `"created"` `engine.go:476`). No grouping/ordering API; must be derived client-side from `GetState`. Drag-to-change-status is forbidden by design: `DESIGN_DECISIONS.md:198-205` (`RC-DEL-02`), `DESIGN_MASTER.md:71`. |
| 5 | **Parent/child sessions** | **A** for per-session tree; **A** for child metadata; workspace-wide child tree **B** | Tree: `GetSubagentTree` (`App.d.ts:100`; `COREv014/runtime/subagents.go:24-42,287`), UI `SubagentTreePanel.tsx:61`; link `COREv014/internal/session/relations.go:11-17` + `metadata.subagent` (`subagents.go:86-92`, read `session-ui.ts:30-52`). `ListSessions` returns children too but there is no "children of X" or global parent/child listing endpoint; the sidebar deliberately hides children (`presentation-model.ts:65`). Core has `ParentRelation` internally (`relations.go:63`) but no exported host query. |
| 6 | **Multi-agent** | **A (bounded)**; hub/swarm **C** | v0.1.4: read-only `spawn_subagent`/`list_subagents`/`wait_subagent` (`internal/toolset/subagents.go:60-88`), execution children via `start_task` + delegation grant (`internal/agent/delegation.go:19`; `runtime/tasks.go:33-40`), agent catalog (Desktop adapter `DESK/internal/backend/agents.go:14-30`; `GetAgents` `App.d.ts:74`), child cap (`supervisor.go:191-199`). Hub control plane, worker trees, steering, leases, worker messaging exist only at main (`COREmain/runtime/hub.go:35,43,214`; `hub_control.go:652,663`; `hub_leases.go:100`; `hub_messages.go:19`). |
| 7 | **Task timeline** | **A partial**; durable timeline API **D** | Task State is durable (`taskstate.go:33-58`), checkpoints durable (`relations.go:18-24`), transcript durable. But the "timeline" the UI shows is event-derived (`milestones.ts:46-80`) from a 180-event, in-memory, lossy stream (`useRuntimeEvents.ts:7`; bus drop rule `events.go:88-118`). There is no events-with-seq history endpoint in v0.1.4 or main. |
| 8 | **Tool activity** | **A** | `tool.start/tool.output/tool.end` (`loop.go:348,366,384`; shell variant `engine.go:546-569`); transcript tool rows rendered `WorkGroup.tsx:107` + `MessageItem`; milestones `tool.end` `milestones.ts:58`. |
| 9 | **Approvals inline** | **A** for workflow human gates; per-call tool approval / scopes **D** | Gate model + answer API: §2.5 (`runtime/agent.go:419-444`; UI `ApprovalCard.tsx:16-17`; flow `useAgentActions.ts:153-171`). ADR-0014 is **Proposed / design only** (`COREv014/docs/adr/0014-per-call-approval-above-the-ceiling.md:6`); no `waiting_approval`, no once/always scope in code (searched module; only docs). COREmain `approvals.go` is check-set approval, not tool approval (`COREmain/runtime/approvals.go:175-294`). |
| 10 | **Changes** | **A** | Per-session git read/write (§4.1), worktree conflicts, review page (`useReviewState.ts:54`; `WorkspaceReviewRoute`); `WorktreeHandoffCard` for delivery. |
| 11 | **Evidence-driven delivery** | **A partial** — must **not** show "verified"; `VerifyDelivery` **C** | v0.1.4 gives checks + satisfaction + obligations + `readyForReview` + handoff plan/apply/conflicts (§4.1). `DeliveryContract`/`VerifyDelivery`/`delivery.result` exist only at main (`COREmain/internal/taskstate/delivery.go:13-75`; `runtime/delivery.go:35-88`); design says "VerifyDelivery 钉住前不显示'已验证'" (`DESIGN_MASTER.md:91`; `FEATURE_TRACEABILITY_MATRIX.md:65`). "DeliveryPlan" as a named type does not exist anywhere (checked; the plan type is `WorktreeHandoffPlan`). |
| 12 | **Inspector subject protocol + pin** | **D** (no Core concept, no UI state) | Bound to `selectedSessionId` (`AgentsInspector.tsx:20-40`); no subject/pin symbols (§6 note). Requires only frontend layout state; `RC-ENH-02` `DESIGN_DECISIONS.md:169-179`. |
| 13 | **Notification inbox** | **D** (no Core inbox API, no UI); signals **A**; main attention **C** | Attention is derivable from statuses + `error` (§5.1) and already drives the sidebar + Focus Pulse (§5.2). No inbox storage/API in Core; no UI (`DESIGN_DECISIONS.md:185-197`; `CARBON_RECOMMENDED_CHANGES.md:160-186`). `attention.updated` only at main (`COREmain/runtime/threads.go:331`). |

### 7.1 Cross-cutting adapter gaps (Core v0.1.4 present, adapter does not expose)

| Core capability | Evidence | Why it matters for P3 |
|---|---|---|
| `Recall` (session ranking/search) | `COREv014/runtime/threads.go:88` | All Sessions / Home recall; currently must be client-side |
| `ReadThread` (full `ThreadView`: context, kind, parentId, status, agent, brief, resolution, notes, openUnits, tasks, children, final) | `threads.go:43-60,82`; adapter only forwards `ThreadNotes` (`App.d.ts:250`; `DESK/internal/backend/taskstate.go:80-95`) | parent/child + per-session summary without N calls |
| `EventStats` (published/dropped) | `engine.go:430`; `events.go:34-37` | honest "activity may be incomplete" |
| LSP navigation (`Hover/Definition/References/Symbols/Rename`) | `runtime/lsp.go:70-118` | inspector "LSP" beyond diagnostics |
| `RunSupervisor.HasActiveSubagents` | `subagents.go:269` | cheaper running-child count |
| `RunSupervisor.Cancel` (single session, without subtree) | `supervisor.go:215` | finer Stop than `CancelSubtree` |
| Governor / cognitive graph snapshot | `runtime/governor.go:24,109,116,134` | module-5 surfaces; not P3 |

---

## 8. What was checked, and the unknowns

- Core v0.1.4: full `runtime/` file list and every exported `*Engine`/`*RunSupervisor`/`SessionHandle` method; `internal/agent`, `internal/taskstate`, `internal/session`, `internal/toolset`, `config`, `pluginapi`; every `publish("…")` and `l.emit("…")` in the module (event catalogue §2.2); targeted searches for `waiting_approval|Askable|PendingApprovals|approval.requested`, `Fold|Fork|Duplicate|CopySession|Clone`, `queue|steer|interrupt`.
- COREmain: working-tree `runtime/` (278 Go files vs v0.1.4's ~90), `internal/taskstate/delivery.go`, `runtime/{delivery,approvals,verification,capabilities,catalog,hub,hub_control,hub_leases,hub_messages,jobs,editing,context_graph,agent_debugger,threads}.go`, `internal/session/{jobs,notebooks}.go`, docs `adr/0019`.
- Desktop: `App.d.ts`, `models.ts`, `bridge.ts`, `types.ts`, `internal/backend/*`, `app.go`, and the named frontend components/hooks.

**UNKNOWNs (marked, not guessed):**

1. Whether `llm.request` (and any other diagnostic event) is emitted by v0.1.4 — it appears in `COREv014/docs/validation.md:20` and `COREv014/tests`-adjacent reports, but no `publish`/`emit` for it exists in the Go sources; COREmain has it (`diagnostics_test.go:345`). Treat as not-available at the pin.
2. Whether `COREmain`'s working tree equals `b21049c`. No git CLI was available; `DESIGN_DECISIONS.md:167` names `b21049c` as the intended tag source, while the files read are newer (dates up to 2026-11). Difference could shift some §4.2 rows **earlier or later**, but nothing in §1–§3 changes.
3. Whether any *plugin* (built-in) publishes additional events not listed in §2.2 — `pluginapi.Host.SubscribeEvents` (`COREv014/pluginapi/pluginapi.go:92`) lets a plugin observe events, not emit them; no plugin-emitted event path was found.
4. Checkpoint retention/limit beyond `SessionCheckpoints(limit)` (`subagents.go:349`) → `store.Checkpoints` cap is enforced inside `internal/session` and was not read; the UI asks for 20 (`bridge.ts:323`, WindowPane shows 10).