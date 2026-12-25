# Runtime context and evidence

`Engine.GetContextGraph(ctx, sessionID)` exposes a bounded, read-time neighborhood of the existing Go session store. It does not create Node graph tables, copy repository contents, or add a second memory database. The global legacy Governor is not enabled by this API.

## Source contracts

- At most 64 newest relevant events are examined and at most 128 nodes/links are returned. `truncated` and `prunedThrough` disclose incomplete history.
- `tool.end` is emitted only after the tool result transaction commits. Side-effect candidates resolve their execution record and answered request, matching session/run/tool and checking lineage/projection. Read-only/denied candidates require a matching committed transcript tool pair. Raw tool content is not copied to the graph.
- Worker results resolve existing Hub assignments, session relations, and verification. They remain execution outcomes, not independent semantic truth. Cross-session sources are rechecked before return and carried into `read_thread` provenance, including workers outside its legacy child display limit.
- References honor exclusions and never auto-accept suggestions. Notes reuse source/freshness checking and hide missing/withdrawn sources.
- Workflow, claim, verification, and delivery observations are derived from Task State, not event-supplied assertions. A graph read does not write facts or settle a gate. Verification fingerprints are checked; historical delivery is explicitly historical, never a fresh check of the filesystem.
- Model statements and successful tool responses are not verification evidence. `record_checked` describes the existence/identity of an authoritative record, not the truth of arbitrary prose.
- No raw logs, arguments, code, provider-private reasoning, or secret-bearing bodies are stored by this layer.

## Validity index

`Engine.ValidityIndex(ctx, sessionID)` derives which of a session's obligations and conclusions still hold. The full index is a Go host diagnostic, not part of the Host API. Main runs share its reader for a smaller observation, not the full index. It has no table; every call reads Task State, check results and approvals, execution records, child relations and the workspace, runs no check and writes nothing.

It answers three questions:

| List | Entries |
|---|---|
| `owed` | work units that are open, wait for a dependency (`blockedBy`) or whose proof no longer holds; required checks and claims that are not valid now; an unmet delivery contract |
| `invalidated` | check results, claims, cited notes, the last verification and the delivery that held once and do not hold now, each with the nodes that rest on it (`affects`, nearest first) |
| `joins` | finished child sessions and where their product stands in the parent's current workspace; `open` ones still have to be applied or verified |

Nodes are obligations, claims, artifact versions and evidence; edges are `requires`, `supports`, `reads` and `supersedes`. They carry ids, reason codes and digests, and for a cited file its path; never a goal, statement, note text or error. Work unit, check and claim ids are shown as Task State holds them.

A node has three independent states:

- `execution` is what was recorded (`completed`, `passed`, `failed`) and never changes afterwards.
- `validity` is whether that still applies. `valid` needs a runtime verdict or a person's decision on the current version. `stale` means the workspace, the cited file, the check definition or its approval changed. `refuted` means it failed or was rejected on the current version. `unknown` means it was decided but cannot be compared: no fingerprint (a check outside Git), work of the session with an unknown effect since a runtime pass (any shell command, background job or eval cell, and a file edit that was not read whole), a gone worktree, or a dependency, requirement or evidence that does not hold itself. `unverified` means nothing independent decided it. A unit completed without checks is `unverified` whatever evidence text it holds, and a note is never `valid`.
- `visibility` is `withheld` for a note when its source, or the source of a file version it cites, was withdrawn: it keeps its id only. A withdrawn child session is absent: no node, edge, count or path. A unit whose source was withdrawn is `withheld` too: it is still owed, under an id that only gives its place (`withheld-unit:1`). A session with a fence that no Start has projected is refused.

Recording a settled `search_text`, `find_files`, `read_file` or `list_dir` for Experience does not invalidate a prior pass when coverage is complete and no file effect was recorded. A pending or interrupted execution remains unknown. A shell command still has unknown effects, even if its text looks like a search.

A `join` compares the files the child committed, by content and mode, with the parent's working tree, so a squashed or copied product counts as applied and a merged one that was reverted does not. States:

| State | Product in the parent's workspace |
|---|---|
| `report_only`, `no_product` | none to apply |
| `unapplied` | missing in part or whole, or not committed by the child |
| `unverified` | as the child left it; no parent check holds now |
| `verified` | as the child left it; the parent's checks hold now |
| `diverged` | applied, then changed; no parent check holds now |
| `replaced` | applied, then changed; the parent's checks hold for what replaced it, which proves nothing about the child's version |
| `unknown` | cannot be told, for example a gone worktree or a child that wrote only ignored files |

The child's own passing checks prove its worktree only; `verified` needs the parent's required checks, and those of the unit the child was assigned, to be valid now.

`valid` is not permission to skip a check: the completion gate still decides a runtime check again in each run (ADR-0017). `cut` names the Task State version, number of ended check results, approval epoch, unknown-effect time and workspace digest the index was read at. Two reads at the same cut with the same children are equal; a source that moves during the read returns `ErrContextObservationDrift`. The index returns at most 512 nodes, 1024 edges, 256 entries per list and 64 `affects` per entry, and inspects the 64 newest child worktrees. `truncated` says that a list was cut; `totals` always count everything.

### What survives a window cut

A live completion correction has priority. It carries the new gate verdict itself, so it does not start a second explanation. If a cut or an older observation requires an update, insert it immediately **before** the correction. The gate keeps the last word.

Task State still owns the open work; a `ContextDelta` still amends the run's fixed block. A main request can also show a **partial observation as of a particular workspace**: e.g. `eval:1 runtime stale (workspace_changed) affects check:api,unit:a`, a deciding failed check and its locator, or where a child product stands in the parent. An old failure on different inputs is historical, not a reason to forbid a retry. A later pass retires it. Tool errors and model summaries are not verdicts. Checks covering a replacement do not verify the child's original work.

- Read on a new run of an existing thread, a real window roll (not a repeated dropped count), a new terminal frontier or verdict, and when a state edit may retire a visible finding. A fresh observation of current evidence arms **one** more read on a possible mutation, not a Git poll on every repair step. No read in candidate previews. An empty evidence preflight skips fingerprinting. The request reader has a two-second deadline, bounded Task State, at most 256 check definitions and units each, and at most four recent, non-withdrawn execution children. Drift, timeout or oversized input omits the observation; a consumer fence stops the run.
- A request reads the checkout binding, not a child's answer. Each Git listing is limited to 1 MiB and 8192 paths; binary diff and combined untracked/ignored content each have a 16 MiB limit per fingerprint. A partial hash never counts as a version. These limits do not change check execution or approval.
- Select the contiguous physical window first, including whole tool groups, repair floors and required receipts. Observations (up to 1280 bytes each) share a budget of `max(1536, UsableInput / 50)` estimated message tokens, subject to actual space, spend and reference limits. They count as history and input. Keep their positions after the original groups while the window holds. Append changes, never rewrite the fixed block. The latest observation supersedes earlier ones, not the underlying evidence. Reserve space for a final retirement notice: if the observation budget fills, retire the snapshots in place and wait for the next cut. Hard capacity or safety constraints can still remove optional text and invalidate prefix-bound echoes. Provider capacity retries shrink real history without the optional text.
- Format 26 prefix telemetry stores ordered, short digests of observation positions and text, not the text itself. A tail append preserves the prefix; removal, replacement or reordering at the same window start reports `view_reset`. A natural cut reports the window change instead. An empty sequence is omitted so earlier rows retain their exact encoding. These are local shape changes, not provider cache measurements.
- No synthetic transcript row, task notice, new model call, production experiment switch or history pruning. Removing interior rows would break contiguous exposure and tool pairing. A projection-v5 request records printed locators, cut and text digests and insertion seqs after existing refs. Only physically visible notice rows can be acknowledged. Admission compares the fence cursor and links cited children to the request in the same transaction. Proven non-delivery removes those links; uncertain delivery retains them. Revocation after a stored answer isolates the consumer; an unanswered observation is not a row to replay or withhold.

## Attention

Deterministic selection prioritizes unresolved verification/delivery, recent tool failures, accepted references, worker results and workflow constraints. Each item includes its selection reason, source reference, validation and freshness. At most eight items and 4096 serialized bytes are selected. There is no automatic full-log injection, propagation algorithm, or model call.

The existing `read_thread` tool includes only this bounded attention view, not the full graph. Retrieval emits `context.retrieval.started/completed/failed` and `attention.updated` metadata. Context is retrieved explicitly; existing request envelopes and derived edges remain the recovery/withdrawal authority.

## Verification

`internal/validity/validity_test.go` covers propagation, cycles, bounds and determinism of the validity index; `runtime/validity_test.go` covers edits, approvals, unknown effects, workspaces outside Git, notes, delivery, child joins and withdrawal through a real Engine.

`TestValidityLongRun` and `TestValidityParentRequests` inspect actual provider requests after old tool results leave the window. `TestValidityHeldWindowControl` compares the same trace with and without the reader, including signed echoes and physical boundaries. `TestValidityExposure` and `TestValidityJoinIsNotDeliveryOfAnEvictedNotice` exercise the SQLite send, answer, withdrawal and acknowledgement boundaries.

`runtime/context_graph_test.go` covers real Engine tool success/denial, forged candidates, stale verification, excluded/suggested references, bounds, state non-mutation and revocation. `internal/agent/context_provenance_test.go` covers source tracking for evidence workers outside the display window. Workspace evidence `raw/cognitive-public-smoke.*` exercises public APIs, actual file output, Engine close/reopen and grounded execution identity with a deterministic local provider (zero external model requests).

This is capability evidence, not a measured improvement in LLM task success or the deferred model-based ADR-0007 continuity evaluation.
