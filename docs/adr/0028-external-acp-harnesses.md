# ADR-0028: External ACP harnesses are Core run executors

- **Status:** Accepted
- **Date:** 2026-12-28
- **Owners:** LumenCortex maintainers
- **Supersedes / superseded by:** none

## Context and evidence

On macOS arm64, `~/.bun/bin/omp` 19.8.15 exposes `omp acp` (stdio, no dedicated flags); `~/.local/bin/agy` 1.6.4 exposes `agy acp` (stdio by default; `--login`, `--sandbox`, `--process-per-session`, `--add-dir`, `--agent`, `--app-data-dir`, among others). Neither requires a server port. A clean directory and an allowlisted environment sufficed. No model prompt was sent.

Both advertised protocol 1, load, resume, list, fork, close, images, embedded context and HTTP MCP; OMP additionally advertised SSE, Antigravity audio. Both returned select `configOptions` on new, changing the current mode via `session/set_config_option`, and load in a second process. OMP: `model` (22), `thinking` (6), `mode` (2); Antigravity: `model` (8), `thought_level` (4), `mode` (4), plus legacy models/modes. These are observations, not defaults. With an empty HOME, `agy` initialized but new returned -32000 Authentication required; `omp` returned mode/thinking without a model. `authMethods` alone is not an error. Report missing executable, authentication, incomplete setup, trust, and protocol failures separately. The terminal runs `omp login` or `agy acp --login`, never an agent-supplied shell string.

## Decision and boundaries

`Composer → Wails → backend → UDS → host/hostapi → Engine/RunSupervisor → stdio ACP child`. Authority stops at Core, presentation at Desktop (DT-08, zero coreCalls). An external agent owns its model, policy, tools and context, **not** LCX history. It is not a Provider. `internal/acp` is the opposite direction: its dispatcher imports runtime, assumes server-owned sessions, and collapses callback errors. Reuse NDJSON conventions, raw IDs, bounded frames and single-writer discipline, not that dispatcher's ownership or its image-sized buffer. Use the existing process containment infrastructure where possible.

- The negotiated Host API 1.10 extension carries the harness, opaque selected values, setup probe, bounded live projection and one-shot permission decisions. Pinned source is fixed at creation; no cross-engine continuation. Missing legacy source means `lcx`. Ordinary creation with context, worktree provisioning, Start intent, command receipt, stop, paged messages, session rows and durable event cursor remain authoritative. On reconnect read the current live view and reconcile durable state; never append load replay to the transcript. A live view is neither a journal nor a second event store.
- Probe only by explicit selection/refresh. Negotiate before sending a prompt; read choices from the server, validate values, and consume replacement catalogs. Use `session/new` or load the stored agent session ID in the bound directory. Do not silently start an unrelated conversation on load failure or retry a prompt after an unknown outcome. A probe cannot send a turn.
- `created → admitted/running → completed | failed | interrupted`. Commit admission with the existing run lock, epoch, worktree lease and receipt. Only an accepted end-of-turn can commit assistant text and success. Unexpected EOF, malformed frames, failed setup or non-success stop fail closed. Cancellation/timeout sends `session/cancel`, then bounded termination and group reap even for blocked pipes; no partial answer becomes accepted. Keep a crash guard on the group. On daemon death the next open reconciles abandoned running owners as interrupted, never success. On macOS a descendant that deliberately leaves its process group is outside group containment.
- Hiding with ⌘W, WebView reload and Desktop restart do not own or cancel the daemon's child. Daemon shutdown cancels owned runs. No background ACP authority remains after a turn. A pending permission belongs to one session, run and callback; accept only a presented option, fail closed on cancellation or stale answers.

## Trust, persistence and capability limits

ADR-0005 and ADR-0013 apply before launch, including probes: verify global trust for the canonical project; use the leased session checkout as `cwd`, never an arbitrary UI path. Resolve only known tools or global overrides, including `execution.pathPrepend` and absolute GUI fallback directories. No shell interpolation, inherited provider credentials, raw stderr or error bodies. MCP is an explicit delegation: only opted-in enabled entries from the trusted `mcp.yaml` configuration, respecting negotiated transports (stdio name/command/args/env pairs; HTTP/SSE type/url/header pairs). Never implicitly forward vault or environment secrets. The external binary itself runs as the user, **not** in an LCX sandbox. Do not advertise client FS or terminal execution. Reject `fs/*` and `terminal/*` callbacks; constrain attachment paths under the checkout, including symlinks (`toolset.ErrPathEscape`). Quoted selections remain user-authored input.

SQLite format 36 stores the executor, remote session ID and initial attachment paths in dedicated `sessions` columns. Legacy rows default to `lcx` even if the host stored an arbitrary `metadata.harness` value. Downgrade refuses to orphan external sessions. The existing run checkpoint records provenance. Store only accepted display thoughts, when enabled, in `session_messages.reasoning_text` under the existing source fences. No thought in JSON, Echo, events, task state, compaction, memory, recovery or a later prompt. External activity, plans and diffs are bounded display data, not native tool execution or verification evidence. No synthetic AnchorFold, Light, EffectivePrompt, model usage, native delegation or native tool-policy claims (ADR-0026 §12).

## Alternatives and consequences

Desktop-only Wails methods cost fewer schema edits but create a second run registry, competing history/cursors and lifetime tied to the UI. Splitting child ownership into Desktop with Core shadow runs creates an ambiguous crash/approval window and requires two-phase reconciliation. Wrapping ACP as a model provider would run two context/tool loops and misrepresent recovery. Core ownership costs minor-version negotiation, fixtures, a process per turn and agent-side session storage, but lets CLI and future hosts reuse the same lifecycle. Deleting LCX history does not claim to erase another application's data.

## Validation and documentation

Freeze older schemas. Check Host fixtures, Desktop call maps and zero direct calls. Exercise fake stdio peers for permission, configuration, replay, path, thought, cancellation, crash and reopen failures under race detection. Verify the four Desktop widths and installed companions. Live discovery does not verify inference, quota or billing. This record and the ADR indexes document the boundary.
