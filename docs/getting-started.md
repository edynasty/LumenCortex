# Get Started in 5 Minutes

**English** | [简体中文](getting-started.zh-CN.md)

This operational quickstart takes you from zero to a verified `lcx` task run—whether via the standalone CLI, an ACP-compatible editor/harness, or the native macOS Wails Desktop app.

> [!IMPORTANT]
> **Go is the sole production runtime.** `cmd/lcx` is the single executable for the standalone CLI, the stdio ACP v1 server, and the UDS daemon supervising Desktop (`DT-08`, `0 coreCalls`).

---

## 1. Install or Build `lcx`

### Option A — Standalone Release Installer (macOS / Linux)

Install a published release binary without Go or a GitHub token (`SHA256SUMS` is verified automatically before unpacking):

```sh
curl -fsSL https://raw.githubusercontent.com/edynasty/LumenCortex/main/scripts/install.sh | sh
```

Ensure `~/.local/bin` is on `PATH` (or override `LCX_INSTALL_DIR`). Pin a specific release tag with `| sh -s -- --version v0.4.1`, and check or apply updates anytime with:

```sh
lcx update --check --json
lcx update
```

### Option B — Build from the Monorepo Source (`main`)

Requirements: **Go 1.25+** and a C toolchain (for CGO-backed SQLite WAL, built intentionally without `fts5`).

```bash
export GOWORK=off CGO_ENABLED=1 GOFLAGS=
go build -o "$HOME/.local/bin/lcx" ./cmd/lcx
lcx version --json
```

---

## 2. Configure a Provider & Role Chain

Create one global config file at `~/.config/lumencortex/lumencortex.yaml` (keep credentials in environment variables or the file-backed secret store, never hardcoded in YAML):

```yaml
providers:
  public:
    package: openai-responses # or anthropic-messages | openai-compatible
    settings:
      baseURL: https://api.openai.com/v1
      apiKey: "{env:OPENAI_API_KEY}"
    models:
      primary:
        modelID: gpt-5
        limit: {context: 128000, output: 16384}
      small:
        modelID: gpt-5-mini

roles:
  default: [public/primary:medium, public/small:low]
  plan: public/primary:medium
  task: public/primary
  slow: public/primary:high
  smol: public/small:low

agents:
  reviewer: {model: "@slow"}

reasoning: {persist: true}
storage: {mode: central}
```

Validate the resolved provider configuration without sending a paid model request:

```bash
lcx provider check
lcx health
```

> [!TIP]
> **Prompt Caching & Display-Thought Isolation**: `openai-responses` sends a deterministic session cache key and `anthropic-messages` marks a 5-minute prefix automatically (override via `promptCache: "off"`). Visible thought summaries (`reasoning.persist: true`) write strictly to `session_messages.reasoning_text` for history display and never re-enter future prompts, compaction, or recovery.

---

## 3. Run Your First Task

### Direct CLI Execution

```bash
lcx agent "inspect this repository and summarize the package boundaries"
lcx sessions
lcx cognition status
```

- `lcx agent` and `lcx resume` durably enable Cognitive Core (`cognition_*` graph tables) on workspace databases by default. To keep a fresh workspace strictly non-cognitive, pass `LCX_COGNITION=0` on initial creation.
- Run `lcx cognition maintain` (or set `LCX_COGNITION_AUTO=1`) for an opt-in post-run semantic maintenance pass.

### Attach via ACP v1 (`Paseo`, `Zed`, or ACP Bridges)

Point any ACP v1 client at `lcx` with argument `["acp"]`:

```bash
LCX_ACP_DEFAULT_MODE=workspace lcx acp
```

- Modes: full command access (default), `workspace` (direct workspace edits with interactive command approval), or `read-only`.
- Slash shortcuts inside ACP sessions: `/fast` (toggle service tier), `/review` (inspect uncommitted diff), `/compact` (trigger bounded context compaction), `/debug` (trusted DAP access), or `/<skill-id>` to invoke discovered skills.

### Orchestrate External ACP Harnesses (`omp`, `agy`, `opencode`)

In a trusted workspace, run or probe registered external ACP v1 agents while preserving session continuity and optional `--worktree` isolation:

```bash
lcx harness opencode --probe
lcx harness omp --worktree -- "review the staged migration changes"
```

See [ADR-0028: External ACP Harnesses](adr/0028-external-acp-harnesses.md) for process, trust, and billing boundaries.

---

## 4. Build & Launch LumenCortex Desktop (macOS)

`desktop/` is a native Wails v2 + React/TypeScript workspace that talks exclusively to the managed `lcx` UDS daemon (`Host API 1.25`, `0 coreCalls`).

Prerequisites: Go 1.25+, Node.js 24+, Wails CLI `v2.16.0+` (`go install github.com/wailsapp/wails/v2/cmd/wails@v2.16.0`), and Xcode Command Line Tools.

```bash
cd desktop
scripts/build-macos.sh
open "build/local/LumenCortex Desktop.app"
```

`scripts/build-macos.sh` builds for `darwin/$(uname -m)` and runs `scripts/verify-macos-bundle.sh` (checking Mach-O architecture, `CFBundleExecutable`, and ad-hoc signature integrity) before promoting the bundle into `build/local/`.

---

## 5. Where to Go Next

1. **Understand the Mental Model & Data Flow**: [Architecture Diagrams](architecture/architecture-diagrams.md) → [System Overview](architecture/system-overview.md) → [Execution Flow](architecture/execution-flow.md).
2. **Tune Providers, MCP & Trust**: [Go Provider & Role Chains](reference/go-provider.md) → [Validated YAML Example](configuration-example.md) → [Plugins & MCP Templates](reference/plugins-mcp-templates.md) → [Security & Trust](reference/security-and-trust.md).
3. **Inspect Contracts & Verification**: [Workflow Contract](reference/workflow-contract.md) → [Data Model (`0001`–`0056`)](reference/data-model.md) → [Go Runtime Evidence Map](operations/go-runtime-evidence.md) → [Standalone Readiness](operations/standalone-readiness.md).
