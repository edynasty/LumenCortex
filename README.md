<p align="center">
  <img src="docs/assets/brand/lumencortex-app-icon.png" alt="LumenCortex Desktop app icon" width="112">
</p>

<h1 align="center">LumenCortex</h1>

<p align="center"><strong>Cognitive Coding Agent Harness</strong></p>

**English** | [简体中文](README.zh-CN.md)

LumenCortex is a cognitive coding-agent system for long-running software tasks. It combines evidence-oriented memory, bounded attention, controlled agent execution, repository editing, debugging, evaluation, and workflow verification.

LumenCortex is a coding-agent harness with its own cognitive architecture. It is not tied to one model provider and is not a copy of another agent framework.

> Graph is Memory. Light is Attention. Decision is Judgment. Think is Deliberation. Agent is Execution.

<p align="center">
  <img src="docs/assets/architecture/system-architecture.png" alt="LumenCortex system architecture" width="100%">
</p>

[Open the full-size architecture diagram](docs/assets/architecture/system-architecture.png).

## Current source and release baseline

Snapshot: **2026-11-16**. Verified GitHub main is `00344b5`; the Go Harness code baseline remains `208ad6b`. This checkout is the **isolated Cognitive Core v1.0 integration candidate**, based on `8c30f75` on `integ/cognitive-core-v1-20261116`; it is not main or a release. See the [integration report](docs/reports/FINAL_COGNITIVE_CORE_V1_REPORT.md) for exact commits and verification. Cognitive capability version, Go Engine identity, Core release tags and Desktop dependencies are separate surfaces.

The candidate includes Astra, Fable, Carbon and Opus corrections. The [Finding Ledger](docs/cognitive-core/finding-ledger.md) reconciles their separate implementation, self-verification and independent-review evidence; historical reports remain unchanged. Integration adds no Context Space implementation or migration 0018.

| Surface | Current baseline |
|---|---|
| Go runtime code baseline | `208ad6b` — Agent Harness Core integrated into `main`. |
| Latest Core release tag | `v0.1.4` at `42ee234`; older than current `main`. |
| Go Engine identity in this source tree | `0.4.0-preview` (`runtime.GoRuntimePreviewVersion`); this is not a new Git release tag. |
| Desktop `main` | `4a6c2f3`. |
| Desktop Core dependency | `v0.1.4`; Desktop has not yet been upgraded to a release containing Core `208ad6b`. |

The Go runtime code baseline `208ad6b` is newer than `v0.1.4` and has not yet received a new SemVer tag. Subsequent documentation-only commits do not change that code baseline. Do not treat the `v0.1.4` module as equivalent to current `main`. Desktop must move to an exact new Core release before its corresponding release.

## Runtime policy: Go only

**Go is the sole production runtime for LumenCortex.** New runtime behavior, production integrations, and acceptance evidence belong to the Go implementation.

Go is the only Core runtime. The retired Node.js prototype is available in Git history.

`cmd/lcx` is the single entrypoint for the standalone CLI, the ACP server and the daemon bundled with Desktop. A preview build from `main` is not a tagged release.

## Core capabilities

The current Core `main` carries the Go Agent Harness code baseline `208ad6b`.

### Agent execution and workflow

- Multi-turn Agent execution, provider adapters, persistent Sessions, resume, cancellation, and run supervision.
- Workspace file reading, search, writing, exact replacement, and validated multi-file patches.
- Workflow Contracts with Facts, Actions, Routes, Outcomes, Gates, approval, and delivery verification.
- Tool permissions, workspace trust, bounded shell output, and managed process lifecycle.
- MCP over stdio, Streamable HTTP and SSE, LSP navigation, diagnostics and guarded symbol rename, Skills, Subagents, and parallel Sessions.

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

- Main `00344b5` has persistent Context Graph, Notes/Recall, Attention Light and read-only Governor foundations.
- **This candidate** adds unified scope/time/evidence, versioned beliefs and dependencies, task-relevant recall, and explicit evidence-based decisions. Unknown, conflicting and stale claims remain distinct from facts.
- Cognition-enabled Agent runs can explicitly propose, recall, adopt and apply **Verified Procedural Macros**. Real tool executions and checks observed at application end support feedback; restart settles memory without replaying tools. Experience has no automatic Start index and is not general semantic learning.
- Host-only Governor lifecycle transactions manage logical tiers, equivalent-evidence consolidation, protected retention, archive, restore and revocation. Native belief/negative/abstraction creation and capacity maintenance remain host SDK actions, not automatic Agent writers. Model Curator and autonomous Epoch remain disabled.
- Cognition is opt-in with `EnableCognition`; bounded automatic model maintenance is a separate `CognitionOptions.Auto` choice. V-D1 intentionally makes a shared Experience unavailable after one recorded consumer's withdrawal/deletion; V-002/V-003 fail-closed limitations remain. **Engineering verification does not prove long-term autonomous learning benefit** (`causal_benefit_unmeasured`). See the [capability/entrypoint matrix](docs/cognitive-core/capabilities.md).

### Extension points

LumenCortex supports MCP servers, Skills, and a host-supplied Go Plugin API. The Plugin API is an extension interface, not a public plugin marketplace.

In ACP, approved client MCP tools **add to** the global and trusted workspace `mcp.yaml` tools. Type `/` to browse enabled skills. Add `skills: {roots: ["~/.omp/agent/skills"]}` to the global configuration to include OMP skills read-only. `/<skill-id> [instructions]` asks the agent to read and apply one. See [ACP sessions](docs/agent-runtime.md).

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

The Agent command requires a configured Go provider/model. Provider configuration is documented in [Go provider configuration](docs/go-provider.md). The CLI identifies its current command surface as a preview; Core `main` itself is not a new SemVer release.

Choose `openai-responses` for native `/v1/responses`, `openai-compatible` for Chat Completions, or `anthropic-messages` for Messages. Main runs send session affinity by default. Responses adds a cache key; Messages marks a five-minute prefix. Chat adds no extra body fields unless enabled. See [cache controls and a working configuration](docs/go-provider.md#prompt-caching-and-session-affinity) for overrides, including `promptCache: "off"`.

For Paseo, Zed or an ACP bridge, set the external agent command to `lcx` (or its absolute path) and arguments to `["acp"]`. This is a [stdio ACP v1 server](docs/agent-runtime.md#acp-over-stdio), not an interactive shell. `lcx -v` and `lcx --version` are single-line probes. `lcx version` shows full build details. None opens a workspace. `lcx provider check` validates the configured client without a model request.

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

ACP defaults to **full command access**. Set `LCX_ACP_DEFAULT_MODE=workspace` for direct workspace edits with interactive command approval, or `read-only` for exploration. Set [role chains](docs/go-provider.md#role-chains-and-fast-mode) in `lumencortex.yaml`. Use `/fast` to change service tier, `/debug` for trusted debugger access and `/review` to inspect uncommitted changes. Tool-capable vision models accept pasted images. Set `reasoning.persist: false` to stop saving visible thought summaries for history, and `LCX_ACP_THOUGHT_STREAM=0` to stop live thought delivery. History display text is never reused as model input. See the [YAML example](docs/configuration-example.md) for job leases, `/compact`, storage and titles. See [daily features](docs/agent-runtime.md#daily-features) for tool switches and [MCP](docs/plugins-mcp-templates.md) for remote servers.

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

Use Go tests and Go runtime evidence for production acceptance:

```bash
go test ./...
go vet ./...
```

Node.js is used for the Desktop frontend and Mermaid diagram generation, not for running Core.

## Documentation

Start with the [documentation index](docs/README.md).

- [Cognitive Core overview (English)](docs/cognitive-core/README.md) · [中文](docs/cognitive-core/README.zh-CN.md)
- [Cognitive architecture (English)](docs/cognitive-core/architecture.md) · [中文](docs/cognitive-core/architecture.zh-CN.md)
- [Capability matrix (English)](docs/cognitive-core/capabilities.md) · [中文](docs/cognitive-core/capabilities.zh-CN.md)
- [Memory lifecycle (English)](docs/cognitive-core/memory-lifecycle.md) · [中文](docs/cognitive-core/memory-lifecycle.zh-CN.md)
- [Cognitive roadmap (English)](docs/cognitive-core/roadmap.md) · [中文](docs/cognitive-core/roadmap.zh-CN.md)
- [Agent Harness overview (English)](docs/harness/README.md) · [中文](docs/harness/README.zh-CN.md)
- [Harness capabilities (English)](docs/harness/capabilities.md) · [中文](docs/harness/capabilities.zh-CN.md)
- [Harness roadmap (English)](docs/harness/roadmap.md) · [中文](docs/harness/roadmap.zh-CN.md)

- [System overview](docs/system-overview.md)
- [Architecture diagrams](docs/architecture-diagrams.md)
- [Agent execution flow](docs/execution-flow.md)
- [Agent runtime](docs/agent-runtime.md)
- [Hashline and AST editing](docs/reports/harness-evolution-editing-20261110.md)
- [DAP debugger](docs/dap-debugger.md)
- [Persistent Eval](docs/persistent-eval.md)
- [Agent Hub](docs/agent-hub.md)
- [Workflow Contract](docs/workflow-contract.md)
- [Security and trust](docs/security-and-trust.md)
- [Validation evidence](docs/validation.md)
- [Standalone readiness and known gaps](docs/standalone-readiness.md)
- [Go production runtime and migration history](docs/go-runtime-migration.md)
- [Go provider configuration](docs/go-provider.md)
- [Plugin and MCP templates](docs/plugins-mcp-templates.md)
- [Architecture Decision Records](docs/adr/README.md) · [中文](docs/adr/README.zh-CN.md)
- [Implementation principles](docs/implementation-principles.md) · [中文](docs/implementation-principles.zh-CN.md)
- [Implementation and review reports](docs/reports/README.md) · [中文](docs/reports/README.zh-CN.md)

## Current release boundaries

- The Go runtime code baseline in Core `main` is `208ad6b`; the latest published Core tag remains `v0.1.4`.
- Desktop remains pinned to Core `v0.1.4`; exact dependency upgrade and native Wails acceptance are pending.
- Linux DAP, cgroup, and UID Broker host/VM acceptance remain platform gates if Linux support is claimed.
- The expanded Cognitive Core candidate is not part of this `main` snapshot; see [Cognitive Core status](docs/cognitive-core/README.md).
- Harness Evolution follow-up work and Desktop-specific acceptance must be checked against their exact branch, Core tag and Desktop dependency; see [Harness status](docs/harness/README.md).
- Vision/browser automation, whole-run rollback of arbitrary local-session shell mutations, and production-calibrated autonomous cognitive governance are not claimed.

## License

MIT
