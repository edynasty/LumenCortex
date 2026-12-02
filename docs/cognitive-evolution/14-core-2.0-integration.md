# 14 — Core 2.0 integration: dependencies and conflicts

- **Status:** PROPOSED. Date 2026-12-01, revised 2026-12-02 (HOOK-PROBE, ID-09, HP-P1C overlap). Baseline Core `main` `d0e631d`; Core 2.0 Host Platform per ADR-0026 (Accepted 2026-12-01; HP-P0/HP-P1 authorized, HP-P2..P5 not) on `feat/core-host-contract-v1` (`e1b169e` at first writing, `36ed3da` after HP-P1C on 2026-12-02) and the design package `wt/core-host-platform-design/docs/reports/host-platform-20261201/`.
- **Rule:** research code stays under `internal/cogevo/` and `docs/cognitive-evolution/` on `research/cognitive-evolution`. Nothing here is wired into a production path. Any production change to a shared authoritative module is raised as an Integration Dependency (ID) below and coordinated with the Core 2.0 owner before implementation.

## 1. Current overlap

| Parallel line | Files it changes (vs `main`) | Overlap with this branch |
|---|---|---|
| `feat/core-host-contract-v1` (HP-P1, HP-P1C) `36ed3da` | `hostapi/`, `host/`, `hostclient/`, `runtime/engine.go`, `runtime/supervisor.go`, `runtime/agent.go`, `runtime/checks.go`, `runtime/toolpolicy.go`, `runtime/workflow_approval.go` and other `runtime/` files, `internal/session/`, `internal/toolset/path.go`, `internal/agent/loop.go` (two run hooks `Prepare`, `BeforeFirstRequest`, 14 lines) | `internal/agent/loop.go`: both branches edit it, in different hunks (HP-P1C at the loop's start and first request; this branch at the post-hook Workflow observation, ID-09). See the merge check below |
| `feat/core-req-02-host-file-read` | `internal/toolset/host_read*.go`, `guard_test.go` | None |
| Host platform / desktop baseline design worktrees | `docs/reports/**` | None |

Outside `internal/cogevo/` and `docs/cognitive-evolution/`, this branch changes only the ID-09 fix (`internal/agent/loop.go`, `internal/agent/callback.go`) and adds its regression test (`runtime/hook_feedback_probe_test.go`). Everything else rebases on any Core 2.0 commit without conflict; ID-09 is not merged from here (§3).

**Merge check (2026-12-02).** `git merge-tree --write-tree feat/core-host-contract-v1 d07e6c9` (HP-P1C `36ed3da` with this branch through the ID-09 commit): no conflict, tree `64713a9`. On that tree: `go build ./...`, `go vet ./internal/agent ./runtime`, `go test ./internal/agent` and `go test -run TestHookFeedback ./runtime` pass. A trial merge only; nothing was merged or pushed.

## 2. What the Stable Host Contract v1 says about cognition

`hostapi/methods.go` lists `cognitive.v1` as **unsupported ("not in Host API v1")**; `hostapi/events_v11.go` classifies `cognition.finalized`, `cognition.maintained` and `cognition.inheritance.failed` as optional events. ADR-0026 states that it does not change ADR-0023 or the Cognitive Core goals, and that unimplemented capabilities are reported, not faked.

Consequences for this program:

- Nothing proposed in [04](04-target-architecture.md) or [05](05-memory-architecture.md) requires a Host API change. The evidence lane is a model-facing tool change; the attention push runs inside Core.
- If Desktop later needs to show evidence hits or pushed items, that is an **additive** capability within major 1 (ADR-0026 §5), negotiated by handshake. It is not proposed now; the frozen v1 contract is not touched.
- The optional `cognition.*` events remain as they are; no new event is proposed.

## 3. Integration Dependencies

Ordered by when the roadmap ([15](15-implementation-roadmap.md)) would need them. ID-01..ID-08 are not requested; each becomes a request only after its experiment supports it and the Owner accepts the decision named. ID-09 is different: it fixes a defect that exists on `main` now, so it is offered for independent review and Core 2.0 coordination without waiting for any experiment.

| ID | Production change | Shared authority touched | Trigger (evidence needed first) | Coordination |
|---|---|---|---|---|
| **ID-01** Evidence lane in `recall` | New optional `lane`/evidence section in the `recall` tool result; tool description change | `internal/toolset/threads.go`, `runtime/threads.go` (Engine read path); model-facing tool schema | EXP-006 storage + dev-split θ; decision D-01 | Changes the static tool prefix once per release (one cache miss per session at upgrade). Lands on a new Core SHA; formal TB2 cohorts bind to their own SHA and are unaffected. Not a Host API change |
| **ID-02** Evidence index storage | Either (a) derived postings tables in `lumencortex.db` via a new migration, or (b) an in-process index built lazily per workspace (no migration) | (a) production Migration, Session Store, `PurgeStep` derived-table list; (b) Engine memory budget | EXP-006 footprint and cold-build time; decision D-02 | (a) Runtime owner is the single implementer of session migrations (Core 2.0 plan §5); serial integration; migration only after upgrade-check/backup gates (plan §7). (b) Must fit the HP-P3 Engine resource budget |
| **ID-03** Per-unit time | Time per message for supersession and display | `session_messages` has no time column (`0001_v1.sql`) | EXP-006 intent rule shows recency is needed per unit, not per session | Prefer a join to existing `journal` / `agent_steps` times (no schema change); a column is a migration under ID-02 rules |
| **ID-04** Privacy and fences for derived index | Purge deletes the index rows of purged sessions; fenced sessions are excluded | Privacy deletion contract, source fences | With ID-02(a) | Join the existing purge derived list; (b) needs only invalidation on purge |
| **ID-05** Attention push | A trusted `runtime.LifecycleHook` on `AfterToolCall` returning bounded feedback, plus its push log | Agent Loop through **ID-09** (required before any session with a Workflow) and **ID-10** (required before a push copies any source text; a locator-only push does not need it); otherwise the existing hook seam ([04](04-target-architecture.md) §4.1); the Engine registers it. The first draft's "no Agent Loop change" is withdrawn ([HOOK-PROBE](experiments/HOOK-PROBE.md) §5) | EXP-008 offline rate, precision and cost; EXP-002 approved and positive. The repeated-failure monitor that shared this seam was rejected (EXP-003, decisions LD-09) | Registration point is host/Engine configuration. Must not be registered by default before D-04. Hook deadline 5 s, feedback ≤ 1,024 B are existing limits. The evidence index must drop pushed text from stored rows using the push log ([06](06-attention-architecture.md) §5.6) until ID-06 exists. Pushed text names each source id and is never built from a fenced source ([12](12-governance-and-safety.md) §3) |
| **ID-06** Structured notice (only if needed) | A distinct row origin or a structured field for pushed items | Agent Loop, Recovery Contract (ADR-0025), window projection | HOOK-PROBE H-HOOK-1: feedback is stored as plain text inside the tool row, so only a push log can separate it. Needed if the push log proves unreliable (for example, other hooks' feedback in the same row), or if EXP-002 shows `[hook]` text is not used or is confused with tool output | Highest-risk item; would need its own ADR. Not planned |
| **ID-07** Abstracted procedures | Changes to Experience records / validation | Cognition tables (`0014`–`0017` migrations), ADR-0023 | EXP-004 | Migration rules as ID-02(a); ADR-0023 amendment |
| **ID-08** Belief propagation | Failed check marks dependent notes / claims | Task State, claims, ADR-0023 | EXP-005 | Task State is in the Host contract's `TaskStateView`; marking must be additive and read-only through the host |
| **ID-09** Workflow observes the tool result, not hook feedback | `observeWorkflow` receives the result before `appendHookFeedback`: one captured value in the top-level call path (`loop.go`) and in Experience application actions (`callback.go`) | Agent Loop | **None: a P2 correctness defect on `main` `d0e631d` today**, independent of cognition (HOOK-WF-1: an `AfterToolCall`/`AfterEval` feedback makes a JSON result unparseable, so a result condition never holds; HOOK-WF-2: a content condition can match the feedback's words, completing a workflow for a failed command). Reproduced, red/green in [HOOK-PROBE](experiments/HOOK-PROBE.md) | Fix and regression on this branch (`d07e6c9`); not merged from here. **Independent review PASS** (2026-12-02, reviewer that did not write it, `gpt-6.2-sol`; HOOK-PROBE §4). Needs a Core 2.0 owner decision on which line carries it. Rebases on HP-P1C's `loop.go` (different hunks). Both call paths (`loop.go`, `callback.go`) have a red/green regression |
| **ID-10** Hook feedback provenance | A hook result may name the sessions its feedback was derived from; the Agent Loop stores them as edges of the tool row, as `resultSessions` does for `recall` (`internal/agent/provenance.go` `sessionSourceEdges`), refusing a fenced source as edges already are | Agent Loop, provenance edges (Session Store schema unchanged) | HOOK-PROBE H-HOOK-4: a revocation reaches a reader that recalled a source but not one that was pushed the same text; deletion reaches the push only through the id in its text. Needed only if a push copies source text (EXP-002 would decide between locator-only and content pushes) | Small change in the loop's edge path; the hook API (`LifecycleResult`) gains one optional field, which is host-facing if hooks are host-configured (HP-P4/P5). Not requested |

## 4. Boundaries this program will not cross

- No second agent loop, no second permission or approval system, no separate memory database (all derived storage lives in the workspace's existing `lumencortex.db` or in memory).
- No change to the Stable Host Contract v1, Recovery Contract, Supervisor, Daemon or IPC design.
- No automatic registration of research hooks in Desktop or CLI; a research host registers them explicitly for an approved experiment.
- No memory or lesson can create or raise a Hard Policy; enforcement stays with Workflow, Approval, Sandbox and Tool Policy.
- No change to formal TB2 runners, datasets, keys or Docker settings.

## 5. Sequencing relative to Core 2.0 phases

| Core 2.0 phase | What cognition can do in parallel | What must wait |
|---|---|---|
| HP-P1 (now) | All offline research; EXP-003 (done), EXP-005/006/008/009 | Any change to `runtime/engine.go` (HP-P1 edits it) |
| HP-P2 daemon | ID-01 (read path, tool schema) can land independently | ID-02(a) migration until the daemon's upgrade/backup gates exist |
| HP-P3 resource budget | ID-02(b) sized against the Engine budget | — |
| HP-P4/P5 | ID-05 hook registration through host configuration | — |

## 6. Conflict risks to watch

1. **Engine read path.** `runtime/threads.go` is not changed by HP-P1, but `runtime/engine.go` is; ID-01 must rebase on the merged HP-P1 Engine.
2. **Tool prefix and caching.** Any tool-description change resets prompt caches once; batch ID-01 with other tool changes of the same release.
3. **TB2 comparability.** A Core SHA with ID-01 or ID-05 is a different harness. Benchmark cohorts bind to their SHA; cognitive changes must not land in the middle of a frozen cohort's candidate.
4. **Hook feedback contention.** Other hooks may also return `AfterToolCall` feedback; the 1,024-byte truncation applies to the joined feedback. ID-05 must measure its share.
