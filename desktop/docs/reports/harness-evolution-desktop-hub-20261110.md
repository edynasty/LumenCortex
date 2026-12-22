# Desktop Agent Hub on Core's Hub control plane — 2026-11-11

Slice: `feat/harness-evo-desktop-hub` (worktree `wt/desktop-harness-evo-hub`), branch base
`feat/harness-evolution-impl-ui` @ `feb7397`.

## 1. Scope and baseline

- Desktop candidate: `31f5297` (Inspector pages) on top of `feb7397`.
- Core under integration (read-only): `wt/core-harness-evo-hub`, branch `feat/harness-evo-hub`,
  `1f25712` (`feat(hub): steer inbox, hub command plane, task leases, push worker messages` + E5 port
  tests and the implementation report). Desktop `go.mod` still pins `github.com/edynasty/LumenCortex
  v0.1.4`; every build/test below ran through
  `LCX_CORE_SOURCE=../core-harness-evo-hub scripts/with-local-core.sh …`, which adds the local
  `replace` and restores `go.mod`/`go.sum` on exit. **No `replace` and no absolute path is committed**;
  `git diff go.mod go.sum` is empty at every commit.
- The Core Hub branch is not pushed to `origin`, so a pseudo-version pin cannot be resolved yet. The
  committed `v0.1.4` pin therefore does not compile standalone — it did not before this slice either
  (the base already referenced `HubSnapshot`, `AgentDebugSnapshot`, `SubscribeRuntimeEvents`… none of
  which exist in `v0.1.4`). This is the documented local-integration state; the pin moves to the next
  published Core release through the normal `scripts/bump-version.sh`-style pin bump, not by a replace.

## 2. Inventory: what existed vs Core's Hub API

| Capability | Desktop at `31f5297` | Core `feat/harness-evo-hub` |
|---|---|---|
| Agent state source | `GetHub` → `HubSnapshot{ Tasks, Workers []SubagentNode }`; workers were a subagent tree, not a live projection | `RunSupervisor.View(ctx, root) → HubView{ Agents []HubAgent, Tasks []HubTask, Leases, Cursor }` |
| Per-agent detail | state only, inferred from the subagent node | `HubAgent`: state, live, runId, revision, role, agent, model, boundary, currentTool, startedAt, spend, debug sessions, eval kernels, jobs, Task Lease holdings, retryOf, durable pause |
| Boundary / current tool | none in the Hub panel (only the separate debugger panel) | `HubAgent.Boundary` / `CurrentTool` from the run's DebugControl |
| Control | `ConfigureHub` + `startProposedTask`; pause/resume/step/cancel only through `ControlAgentDebug` in the debugger panel; no retry, no steer, no handoff | `RunSupervisor.Command(HubCommand)` with verbs start, pause, resume, step, cancel, retry, steer, handoff, attach, detach; CommandID idempotency; expected revision (`ErrHubStaleRevision`) |
| Steer | not available | `Engine.SteerAgent` queues free text; `agent.steer.queued` / `agent.steer.applied` events; applied inside the request window behind a pause (F-STEER-1) |
| Handoff | not available | `RunSupervisor.Handoff` (stop source, note into Task State, start target, move Task Leases) |
| Task leases | not shown | `HubTaskLease` per work unit; `HubView.Leases`, `HubAgent.Holdings` |
| Worker delivery | `WorkerMessages` read only (`receivedAt`) | `delivery` queued → delivered → acked with `deliveredRun`/`deliveredSeq`/`attempts` |
| Live events | global `runtime:event` firehose; no per-root cursor, no gap | `Engine.SubscribeRuntimeEvents` (subscribe before history), per-session cursors, `hub.events.gap{from,to,lost}` when the bounded buffer dropped deliveries |

## 3. What this slice implements

### Backend (`internal/backend`)

- `hub.go` — replaces the snapshot adapter:
  - `HubView(ctx, root)` → `RunSupervisor.View`.
  - `ControlHub(ctx, HubCommand) (HubCommandOutcome, error)` → `RunSupervisor.Command`, mapping a
    refusal into an explicit outcome code (`stale_revision`, `run_inactive`, `run_held`,
    `worktree_owned`, `invalid`, `rejected`, `duplicate`) with a **nil** bridge error, so the UI offers
    the right next step instead of showing a Go string. Only an unusable bridge (no workspace, closed
    supervisor, store failure, cancelled context) fails the call. A verb that starts a run (start, retry,
    handoff) runs detached from the call's cancellation, so the run outlives the Wails call and ends like
    any supervised run (corrected in remediation, [harness-review-remediation-desktop-20261111.md](harness-review-remediation-desktop-20261111.md)).
  - `HubCommandOutcome` re-exports the post-command agent and both revisions (expected / live).
  - `ConfigureHub`, `SendWorkerMessage`, `WorkerMessages` kept; `Hub`/`HubSnapshot` removed — no other
    caller, and a second agent projection would be a second source of truth.
- `hub_events.go` — `SubscribeHubEvents(ctx, root, after, buffer, deliver)`:
  subscribes **before** reading history, replays durable events from `after` in pages of
  `hubEventPageLimit` (200) until the history is exhausted, then forwards live events.
  `hub.events.gap` triggers a re-read of the durable cursor range the gap names (`Gap`, `Repaired` on
  the notice); duplicate cursors are skipped. A stream that ends without its caller stopping it (Core
  closed the subscription, a durable read failed) delivers a last notice with `Closed` and `Error`. The
  earlier eight-page replay bound, which let live events skip past unread history, was removed in
  remediation.
- `app_hub.go` — `GetHubView`, `ControlHub` (60 s context: handoff waits for the source run to settle;
  a run the command starts is not bound by it),
  `StartHubEvents`/`StopHubEvents` forwarding notices on the `hub:event` Wails event. The window holds
  one Hub stream (`app.go` field `hubMu`/`stopHubEvents`), closed in `shutdown`.

### Frontend (`frontend/src`)

- `lib/hub-types.ts` — `HubView`, `HubAgent`, `HubTask`, `HubTaskLease`, `HubCommand`,
  `HubCommandOutcome`, `HubEventNotice`/`HubEventGap`, worker `delivery` fields.
- `lib/bridge.ts` — typed `GetHubView`, `ControlHub`, `StartHubEvents`, `StopHubEvents`, and
  `onHubEvent` (the `hub:event` subscription); `GetHub` removed.
- `components/inspector/AgentHubPanel.tsx` (+ `AgentHubAgents.tsx`, `AgentHubActions.tsx`,
  `AgentHubTasks.tsx`, each < 350 lines for `src/test/architecture.test.ts`):
  - agent tree (bounded walk, 200 rows) with state icon, state · model · current tool/boundary, tokens
    and lease count; selecting a row shows Core's facts (state, boundary+step, tool, model, usage,
    startedAt, revision, jobs, DAP sessions, Eval kernels).
  - Pause / Resume / Cancel / Retry send one Hub command with `commandId = randomUUID()` and
    `expectedRevision = view agent revision`; the outcome's agent replaces the row (single projection,
    no second store).
  - Steer: free text (≤4096) → command; the row is shown queued and flips to applied **only** when
    `agent.steer.applied` arrives (bounded 20 rows).
  - Handoff: target session (or "this session, another agent") + optional agent + note.
  - Task leases table (`HubView.Leases`), task DAG table (worker, usage, lease holder, start/cancel),
    worker messages with delivery state (bounded 200).
  - Live stream (`useHubStream.ts`): subscribes after the first view, from that view's cursor; a repaired gap renders
    `hubStreamGap` + `hubStreamResumed`. A closed notice stops the live claim, re-reads the view, and
    reconnects from the last delivered cursor (a stream that ended without delivering anything waits
    1 s, doubling to 30 s, and resumes from the newer of its cursor and the view's); while it is down,
    or when the stream is unavailable, the pane says so and polls every 3 s. Run, session, tool,
    subagent, task, worker, job, debug and eval events re-read the view, as does every action outside
    the command plane. Bounded output ring (40 events of `*.output` / `llm.delta`).
  - Refusal copy is explicit per code; duplicate commands say the first result was replayed.
- Copy: 50 new keys in `zh-CN` and `en` (Chinese default); hub hint rewritten to state that Core owns
  the state and Desktop keeps none.

## 4. Tests actually run

Backend (real Engine, scripted `httptest` provider, no model request leaves the process):

```
LCX_CORE_SOURCE=../core-harness-evo-hub scripts/with-local-core.sh bash -c \
  'go build ./... && go vet ./internal/backend && go test -count=1 -timeout 300s ./internal/backend'
ok  github.com/edynasty/LumenCortex-Desktop/internal/backend  28.726s
```

`internal/backend/hub_test.go`:

- `TestHubControlPlaneDrivesARealRun` — pause-on-start run is listed by `HubView` (role main, live,
  `BeforeModelCall`, revision, runId, model, cursor > 0); steer while paused is `accepted`, the same
  CommandID returns `duplicate` and queues **one** steer; resume applies it — the first provider request
  body contains the steer text, and event cursors order `agent.steer.queued` < `agent.steer.applied` <
  `llm.request`; a stale revision returns `rejected`/`stale_revision` with no bridge error; cancel stops
  a live run (`live=false`); retry is accepted and the new run carries `retryOf`.
- `TestHubEventStreamResumesFromCursor` — replay from 0 delivers every durable event and stops at the
  high watermark; a second subscription past that cursor replays nothing and delivers the next command's
  event.
- `TestHubEventStreamRepairsAGapFromDurableHistory` — buffer 1 with a blocked consumer drops
  deliveries; Core's `hub.events.gap` is surfaced (`from`/`to`/`lost` > 0, `repaired` pages) and every
  durable cursor is still delivered.

Frontend:

```
cd frontend && npm run build   # tsc + vite, ok
npx vitest run                 # 79 files, 440 tests passed
```

`AgentHubPanel.test.tsx` (bridge stubbed, incl. `onHubEvent`): tree + leases + output channel; pause
sends `expectedRevision` 7; stale refusal copy; steer queued → applied from Core events; handoff target
and note; repaired gap notice; worker message delivery `acked`.

Raw evidence:

- `bench/evidence/agent-harness-implementation-20261110/raw/desktop/hub-backend.txt`
- `bench/evidence/agent-harness-implementation-20261110/raw/desktop/hub-frontend-build.txt`
- `bench/evidence/agent-harness-implementation-20261110/raw/desktop/hub-vitest.txt`

## 5. Desktop Integrated vs Partial

| Capability | Status | Evidence |
|---|---|---|
| View agents (tree, state, boundary, tool, model, startedAt, usage, jobs, DAP, Eval, leases, cursor) | **Integrated** | `HubView` adapter + backend test with a real paused run |
| Pause / Resume / Cancel / Retry | **Integrated** | real Core command plane in the backend test |
| Steer (queued → applied) | **Integrated** | applied before the guarded `llm.request`, asserted on the provider body and event cursors |
| Handoff | **Integrated (backend)**, Partial (UI live) | command routed and mapped; the backend test does not perform a cross-session handoff because a child session needs a worktree-owning execution task (out of this slice). UI sends the command and shows the refusal if Core refuses. |
| Task leases | **Integrated (read)** | `HubView.Leases` rendered; claim/renew/release is Core's worker path, not a Desktop action |
| Worker message delivery state | **Integrated (read + send)** | `delivery` rendered; send still goes through `SendWorkerMessage` |
| Gap / reconnect | **Integrated** | `hub.events.gap` surfaced in Go and rendered; cursor resume tested |
| Step (agent/model/tool/turn) | Not in this panel | stays in `AgentDebuggerControls` (DebugControl), which owns step granularity and breakpoints |

## 6. Decisions

- **No Desktop agent store.** Commands update exactly the agent row the outcome returned; everything else
  re-reads `HubView`. Steers keep only the user's typed text, keyed by command id, until Core's events
  say applied.
- **Refusals are outcomes.** Core's `rejected` result carries a nil bridge error and a code, because
  Wails turns a Go error into an opaque rejected promise and the UI must distinguish "refresh the view"
  from "start a run".
- **The live stream is repairable, not authoritative.** The durable read is complete; the gap notice
  reports that the live channel dropped deliveries and that history was read again.
- **Removed `GetHub`/`HubSnapshot`.** Kept only `ConfigureHub` (seed a DAG) and worker messages.

## 7. Limitations / next actions

- The Core pin is `v0.1.4`; building this branch requires the local Core worktree
  (`LCX_CORE_SOURCE=../core-harness-evo-hub`). Bump the pin when Core publishes the Hub release.
- Cross-session handoff (`args.target` = another session) needs a child session; the backend test covers
  same-session handoff eligibility rules only indirectly. Add an execution-task fixture in a follow-up.
- The Hub panel and `AgentDebuggerControls` both expose pause/resume today (Hub: lifecycle with revision;
  debugger: boundaries/steps). Consolidating them was out of scope.
- Attach/detach are accepted as pure observation by Core; the panel does not send them (subscribing is
  the real observation path).