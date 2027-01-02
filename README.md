<p align="center">
  <img src="docs/assets/brand/lumencortex-app-icon.png" alt="LumenCortex Desktop app icon" width="112">
</p>

<h1 align="center">LumenCortex</h1>

<p align="center"><strong>Cognitive Coding Agent Harness</strong></p>

**English** | [简体中文](README.zh-CN.md) · **Docs Portal**: [edynasty.github.io/LumenCortex](https://edynasty.github.io/LumenCortex/) ([中文文档站](https://edynasty.github.io/LumenCortex/zh/))

LumenCortex is a cognitive coding-agent system for long-running software tasks. It combines evidence-oriented memory, bounded attention, controlled agent execution, repository editing, debugging, evaluation, and workflow verification.

LumenCortex is a coding-agent harness with its own cognitive architecture. It is not tied to one model provider and is not a copy of another agent framework.

> Graph is Memory. Light is Attention. Decision is Judgment. Think is Deliberation. Agent is Execution.

<p align="center">
  <img src="docs/assets/architecture/system-architecture.png" alt="LumenCortex system architecture" width="100%">
</p>

[Open full-size English diagram](docs/assets/architecture/system-architecture.png) · [中文版架构图](docs/assets/architecture/system-architecture.zh-CN.png) · [Explore all 8 bilingual architecture blueprints](https://edynasty.github.io/LumenCortex/architecture/architecture-diagrams).

## Current source and release baseline

Snapshot: **2027-01-02**. LumenCortex is now a single unified monorepo containing the Go Core (`github.com/edynasty/LumenCortex`, root module) and the Wails Desktop application (`desktop/`).

| Surface | Current baseline |
|---|---|
| Latest published Core release tag | `v0.4.1` |
| Latest published Desktop release tag | `desktop/v0.4.1` |
| Go Engine identity on `main` | `0.4.1-preview` (`runtime.GoRuntimePreviewVersion`) |
| Desktop version on `main` | `0.4.1` (`desktop/wails.json`, linked via `replace => ../` during dev; `DT-08` `0 coreCalls` over `lcx` UDS) |
| Host API / Daemon wire protocol | Host API `1.25` (`hostapi.APIVersion`) / Daemon wire `1.0` |
| SQLite workspace schema | `0001`–`0056` (`0056_context_base_seq.sql`) |

Releases (`v0.4.1`, `desktop/v0.4.1`) are immutable tags; `main` includes post-`0.4.1` commits (ADR-0030 verifiable delegation Slices A–E, Desktop Muse/Agents UI, and `ContextEpoch` migration `0056`). See [Validation](docs/operations/validation.md) and [Standalone readiness](docs/operations/standalone-readiness.md) for scoped verification evidence and platform gates.

## Runtime policy: Go only

**Go is the sole production runtime for LumenCortex.** New runtime behavior, production integrations, and acceptance evidence belong to the Go implementation.

Go is the only Core runtime. The retired Node.js prototype is available in Git history.

`cmd/lcx` is the single entrypoint for the standalone CLI, the ACP server and the daemon bundled with Desktop. A preview build from `main` is not a tagged release.

## Core and Desktop capabilities

The `main` branch unifies the Go Agent Harness, Desktop Wails Host, Cognitive Core, Managed Bots/Goals, and Verifiable Delegation.

### Agent execution and workflow

- Multi-turn Agent execution, provider adapters, persistent Sessions, resume, cancellation, and run supervision.
- Candidate-specific context projection, `ContextEpoch` (`sessions.context_base_seq`), pinned gate feedback, and `AnchorFold` ([ADR-0024](docs/adr/0024-candidate-context-projection-and-budget-guards.md), [ADR-0027](docs/adr/0027-anchorfold-light-context-architecture.md)).
- Workspace file reading, search, writing, exact replacement, and validated multi-file patches.
- Workflow Contracts with Facts, Actions, Routes, Outcomes, Gates, approval, and delivery verification.
- Tool permissions, workspace trust, bounded shell output, sandboxed verification checks (`bwrap` / Seatbelt), and managed process lifecycle.
- MCP over stdio, Streamable HTTP and SSE, LSP navigation, diagnostics and guarded symbol rename, Skills, Subagents, and parallel Sessions.
- Display-thought isolation: accepted visible thought summaries persist only to `session_messages.reasoning_text` for user history and never re-enter model requests, compaction, replay, or recovery.

### Managed Bots, Goals and verifiable delegation

- **Managed Bot Homes, Goals, Watch/Sentinel, Routines & Cards** ([ADR-0029](docs/adr/0029-managed-bots-and-continuous-goals.md)): Slices 1–4 implemented and validated on `main`; Slices 5–6 remain planned.
- **Verifiable Delegation, Multi-Slot Batches, Roster Seats, Independent Blind Review & Delivery Merge Gates** ([ADR-0030](docs/adr/0030-verifiable-delegation-seats-and-merge-gates.md)): Slices A–E (`0051`–`0055`, Host API `1.21`–`1.25`) and Desktop Muse/Agents delivery UI implemented and validated on `main`.
- **Desktop Wails Host (`desktop/`)**: communicates with Core strictly over the externally managed `lcx` UDS daemon (`DT-08`, `0 coreCalls`).

### Editing and code intelligence

- A shared revision-aware Editing Engine for file mutations.
- Hashline anchors, stale-revision rejection, compare-and-swap writes, write leases, and atomic multi-file application.
- Go AST-aware structural editing and scope-aware symbol rename. AST editing is currently Go-specific; other languages use their available LSP navigation and guarded rename capabilities; Go Code Actions are not yet implemented.

### Debugging and evaluation

- DAP-based debug sessions with adapter lifecycle, stop-epoch validation, stack/frame inspection, and controlled execution.
- Persistent Python and JavaScript Eval kernels, artifact transfer, session isolation, and managed process cleanup.
- Agent Hub task state, worker messaging, pause/cancel controls, handoff, and lease-aware ownership.

Platform limits remain explicit: Linux real-adapter DAP and host/VM cgroup/UID Broker acceptance are not established by container tests; native interactive Wails acceptance is a separate Desktop release gate. macOS RSS supervision is not a hard memory limit. JavaScript forced interruption may discard the worker and its in-memory state. See the linked design and release-gate documents for exact boundaries.

### Cognitive runtime

- Cognitive Core v1.0 is merged into `main`: persistent Context Graph (`cognition_nodes` / `cognition_edges`), scoped scope/time/evidence/belief modeling, task-relevant recall, and explicit evidence-based decisions where unknown, conflicting, and stale claims remain distinct from facts.
- Cognition-enabled Agent runs can explicitly propose, recall, adopt, and apply **Verified Experience** entries backed by real tool executions and checks; restart settles memory without replaying tools.
- Host-only Governor lifecycle transactions manage logical tiers, equivalent-evidence consolidation, protected retention, archive, restore, and revocation under revision checks. Model Curator and autonomous Epoch remain disabled.
- **Engineering verification does not prove long-term autonomous learning benefit** (`causal_benefit_unmeasured`). See the [capability/entrypoint matrix](docs/cognitive-core/capabilities.md) and [Finding Ledger](docs/cognitive-core/finding-ledger.md).

### Extension points

LumenCortex supports MCP servers, Skills, and a host-supplied Go Plugin API. The Plugin API is an extension interface, not a public plugin marketplace.

In ACP, approved client MCP tools **add to** the global and trusted workspace `mcp.yaml` tools. Type `/` to browse enabled skills. Add `skills: {roots: ["~/.omp/agent/skills"]}` to the global configuration to include OMP skills read-only. `/<skill-id> [instructions]` asks the agent to read and apply one. See [ACP sessions](docs/reference/agent-runtime.md).

## Build and try the Go CLI

Requirements:

- Go 1.25 or newer.
- A C toolchain when building SQLite-backed packages with CGO enabled.

From the Core repository:

```bash
export GOWORK=off CGO_ENABLED=1 GOFLAGS=
go build -o "$HOME/.local/bin/lcx" ./cmd/lcx
lcx --help
lcx version --json
go run ./cmd/lcx acp
go run ./cmd/lcx health
go run ./cmd/lcx sessions
go run ./cmd/lcx agent "inspect this repository and fix the failing tests"
```

The Agent command requires a configured Go provider/model. Provider configuration is documented in [Go provider configuration](docs/reference/go-provider.md). The CLI identifies its current command surface as a preview; Core `main` itself is not a new SemVer release.

Choose `openai-responses` for native `/v1/responses`, `openai-compatible` for Chat Completions, or `anthropic-messages` for Messages. Main runs send session affinity by default. Responses adds a cache key; Messages marks a five-minute prefix. Chat adds no extra body fields unless enabled. See [cache controls and a working configuration](docs/reference/go-provider.md#prompt-caching-and-session-affinity) for overrides, including `promptCache: "off"`.

For Paseo, Zed or an ACP bridge, set the external agent command to `lcx` (or its absolute path) and arguments to `["acp"]`. This is a [stdio ACP v1 server](docs/reference/agent-runtime.md#acp-over-stdio), not an interactive shell. `lcx -v` and `lcx --version` are single-line probes. `lcx version` shows full build details. None opens a workspace. `lcx provider check` validates the configured client without a model request.

**External agents.** In a trusted workspace, start a task with **LumenCortex**, **OMP**, **Antigravity**, **OpenCode** or a registered ACP v1 agent. The session keeps that engine. `lcx harness opencode --probe` reads available options without sending a prompt; substitute `omp`, `agy` or your own ID. Use `lcx harness omp --set ID=VALUE --context src -- "review this change"` and `lcx harness omp --session SESSION_ID -- "next question"`. Add `--worktree` at creation for an isolated checkout. Sign in with `omp login`, `agy acp --login` or `opencode auth login`. A bound `--probe --session SESSION_ID` is read-only: pass `--set` with the next message instead. Desktop reuses idle peers for up to five minutes. Closing a workspace requires confirmation while a live idle peer cannot resume or reload its conversation. After exit, continuation requires resume/load and successful restoration of the confirmed settings.

To register an agent, add e.g. `"harnesses": {"my-agent": {"label":"My Agent","path":"/opt/bin/my-agent","args":["acp"],"loginCommand":"my-agent login","envPassthrough":["MY_AGENT_REGION"]}}` to the **global** configuration. Custom paths must be absolute. Built-ins also accept overrides. `args` replaces `["acp"]`; `authMethod` selects an advertised authentication ID. `mcpServers` opts into named MCP servers (none by default). Use `execution.pathPrepend` for GUI lookup. Do not put credentials in arguments or login commands.

External agents run as your user, with their own tools, context, permissions and billing. LCX does not sandbox them, synthesize native introspection or enforce native budgets; nonzero `execution.budget` limits block launch. Deleting an LCX conversation does not delete another application's history. See [ADR-0028](docs/adr/0028-external-acp-harnesses.md).

**Standalone CLI (macOS/Linux).** Once a Core release is published for your platform, install without Go or a GitHub token:

```sh
curl -fsSL https://raw.githubusercontent.com/edynasty/LumenCortex/main/scripts/install.sh | sh
```

Add `~/.local/bin` to `PATH` or set `LCX_INSTALL_DIR`. To pin the installer, replace `| sh` with `| sh -s -- --version vX.Y.Z`. Both the installer and updater use public release URLs and verify `SHA256SUMS` before unpacking. Set `LCX_RELEASE_URL` only to a trusted HTTPS repository mirror: it supplies both the binary and its checksum.

Run `lcx update --check [--json]` to compare without downloading binaries or writing files, then `lcx update` to install. `--release` requires a matching asset, `--version vX.Y.Z` pins a tag and `--release-url URL` overrides the mirror. Network and verification failures never trigger a build.

If no matching asset exists, the default channel builds `LCX_SOURCE_DIR` or the current Core checkout. Only run this in a trusted repository. `lcx update --source [dir]` skips GitHub; add `--pull` for an explicit fast-forward-only pull. The staged binary must pass `--version` before replacing the executable. `--restart-daemon` restarts a running default profile; otherwise restart it manually and reconnect ACP clients. Update the Desktop app itself to replace its signed companion.

ACP defaults to **full command access**. Set `LCX_ACP_DEFAULT_MODE=workspace` for direct workspace edits with interactive command approval, or `read-only` for exploration. Set [role chains](docs/reference/go-provider.md#role-chains-and-fast-mode) in `lumencortex.yaml`. Use `/fast` to change service tier, `/debug` for trusted debugger access and `/review` to inspect uncommitted changes. Tool-capable vision models accept pasted images. Set `reasoning.persist: false` to stop saving visible thought summaries for history, and `LCX_ACP_THOUGHT_STREAM=0` to stop live thought delivery. History display text is never reused as model input. See the [YAML example](docs/configuration-example.md) for job leases, `/compact`, storage and titles. See [daily features](docs/reference/agent-runtime.md#daily-features) for tool switches and [MCP](docs/reference/plugins-mcp-templates.md) for remote servers.

`agent` and `resume` enable Cognition by default, durably in the workspace database.
On a fresh database, `LCX_COGNITION=0` keeps the non-cognitive tool catalog; on an
already-enabled database it refuses the run rather than disable stored Cognition.
This is not a reversible per-run toggle or an atomic cross-process opt-out
guarantee. `cognition status` reports the durable state. A separate state directory
isolates new external state, but does not migrate or override a legacy in-workspace
database selected by the existing state-location rules.

Experience proposals are finalized by the ordinary Runtime. Semantic candidate
maintenance is separate and opt-in: use `cognition maintain` or
`LCX_COGNITION_AUTO=1` for one synchronous post-run pass. That pass inherits
`LCX_DEADLINE`, preserves the original Agent result on maintenance failure, and
leaves unprocessed sources pending. Health, inspection and session deletion ignore
unrelated `LCX_COGNITION*` settings. Host-approved checks are still required for
verified Experience reuse; enabling tools alone does not establish learning gain.
See the [Sol review](docs/reports/SOL_INDEPENDENT_COGNITIVE_RUNTIME_REVIEW.md) for
the confirmed concurrency boundary and evidence limits.

## Development and validation

Use the repository test runners (`GOWORK=off CGO_ENABLED=1 GOFLAGS=`) to validate Core and Desktop independently:

```bash
export GOWORK=off CGO_ENABLED=1 GOFLAGS=
scripts/test.sh --affected
go vet ./... && go build ./...
desktop/scripts/test.sh --affected
(cd desktop && go vet ./...)
```

Node.js (22+) is used for the Desktop frontend and Mermaid diagram rendering, not for running Core.

## Documentation

Browse the interactive bilingual **Documentation Portal** at **[edynasty.github.io/LumenCortex](https://edynasty.github.io/LumenCortex/)** ([简体中文版](https://edynasty.github.io/LumenCortex/zh/)), or start locally with the [Documentation Index](docs/README.md) ([中文](docs/README.zh-CN.md)) — organized into six engineering layers:

| Layer | Directory | Key Entrypoints |
|---|---|---|
| **Architecture** | `docs/architecture/` | [System overview](docs/architecture/system-overview.md), [Architecture diagrams](docs/architecture/architecture-diagrams.md), [Execution flow](docs/architecture/execution-flow.md), [Implementation principles](docs/architecture/implementation-principles.md) |
| **Reference** | `docs/reference/`, `docs/harness/`, `docs/cognitive-core/` | [Agent runtime](docs/reference/agent-runtime.md), [Data model](docs/reference/data-model.md), [Workflow Contract](docs/reference/workflow-contract.md), [Go provider](docs/reference/go-provider.md), [Security & trust](docs/reference/security-and-trust.md), [Host boundary](docs/reference/host-boundary.md), [Agent Harness](docs/harness/README.md), [Cognitive Core](docs/cognitive-core/README.md), [YAML example](docs/configuration-example.md) |
| **Desktop** | `desktop/docs/` | [Desktop Documentation Index](desktop/docs/README.md), [Desktop README](desktop/README.md), [Desktop Architecture](desktop/docs/architecture.md), [Release Process](desktop/docs/release-process.md) |
| **Operations & Evidence** | `docs/operations/`, `benchmarks/` | [Go runtime evidence](docs/operations/go-runtime-evidence.md), [Validation](docs/operations/validation.md), [Standalone readiness](docs/operations/standalone-readiness.md), [Documentation guide](docs/operations/documentation-guide.md), [Benchmarks](benchmarks/README.md) |
| **Decisions & Reasoning** | `docs/adr/`, `docs/design-reasoning/` | [ADRs (`0001`–`0030`)](docs/adr/README.md), [Design Reasoning Corpus (`DR-0001`)](docs/design-reasoning/README.md) |
| **Archive** | `docs/archive/`, `docs/reports/`, `docs/reviews/`, `docs/chat-archives/` | [Archive hub](docs/archive/README.md), [Reports](docs/reports/README.md), [Formal reviews](docs/reviews/README.md), [Sanitized chat archives](docs/chat-archives/README.md), [Evidence bundles](bench/evidence/README.md) |

## Current release boundaries

- Latest published tags are Core `v0.4.1` and Desktop `desktop/v0.4.1`; subsequent commits on `main` (ADR-0030 Slices A–E, Desktop delivery UI, `ContextEpoch` migration `0056`) have not yet been tagged into a new SemVer release.
- ADR-0029 Slices 5–6 remain planned.
- Linux DAP, cgroup, and UID Broker host/VM acceptance remain platform gates if Linux support is claimed; native interactive Wails acceptance is a separate Desktop release gate.
- macOS Desktop builds are currently ad-hoc signed and unnotarized.
- Vector/embedding retrieval, separate physical cold storage tiers, vision/browser automation, whole-run rollback of arbitrary local-session shell mutations, and production-calibrated autonomous cognitive governance are not claimed.

## License

MIT
