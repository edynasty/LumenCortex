# D5 F4-R2 · production write-set (before source changes)
Base `a461ff7d8caa419a48cf40f0c376f4d653be908c`, tree `3464120b9435d44654e5bb938576e718153431d0`. Evidence child `b0ced5974bde181c2ff0513fdc55f60b13da30c4` remains separate. Branch `feat/core-d5-f4-r2-authority-v2-implementation-20261209`. New isolated Core worktree; no change to the parent checkout, v1/v2 frozen branches or their evidence.

| Stage | Exact existing production paths; planned new files | Scope |
|---|---|---|
| Checked config publication + command-scoped external proof | `config/save.go`, `internal/mcp/registry.go`, `internal/daemon/config_coord.go`, `internal/daemon/daemon.go`; new `internal/safefs/publication.go`, `publication_unix.go`, `publication_other.go` | Explicit successful rename/file sync/parent sync boundaries, original CAS digest, operational prepublication vs uncertain vs durable visibility, per-Engine idempotent release verification. Config migration normally inherits config.Save. |
| Trust/document, scope and Root authorities | `config/save.go`, `config/agents.go` only if migration needs explicit routing; new `config/catalog_trust.go`, `internal/mcp/catalog_authority.go`, `catalog_wire.go`, `catalog_scope.go`, `catalog_stage.go`, `catalog_recovery.go`; `internal/mcp/registry.go`, `internal/mcp/catalog.go`, `internal/mcp/session.go` | Machine-local canonical bounded records, independently owned scope/Root/Trust identities, exact admission, conditional operations, restart, recovery and quarantine. |
| Descriptor and platform gate | New `internal/safefs/catalog_lock_unix.go`, `catalog_lock_other.go`, `catalog_platform_darwin.go`, `catalog_platform_linux.go`; additional new files inside same authorized packages only if individually identified before editing | Pinned no-follow, close-on-exec, nonblocking descriptor locks; checked same-FS barriers and no unsupported managed cold admission. |
| Engine and CLI | `runtime/engine.go`, `cmd/lcx-go/main.go`; dedicated new files within these packages only if needed (e.g. `runtime/catalog_maintenance.go`, `cmd/lcx-go/catalog_maintenance.go`) | Startup/recovery/inspection and local maintenance before ordinary Engine creation; no generic CLI/shell grants mutation. |
| Trust transaction and deployment admission | `config/catalog_trust_transaction.go`, prospective `config/catalog_gate.go`, `internal/mcp/catalog_gate.go`, `runtime/catalog_maintenance.go`, `cmd/lcx-go/catalog_maintenance.go` | Persisted single-participant cutovers, exact input identity, fail-closed unqualified or unmanaged cold mode, offline inspection without starting the runtime. |
| Shared strict positional wire (new) | `internal/safefs/authority_wire.go` | Shared fixed-grammar/checksum implementation consumed by both config/GTA and MCP Scope/Root, avoiding a config↔mcp dependency. |
| Tests & governed evidence | New tests only in touched packages; individual logs and documents in the versioned evidence and its governed mirror; possible successor validator within versioned evidence | No mutation of sealed files. Full-suite runs must not initiate excluded authorization-bypass or exploit workflows. A targeted pass is never a full-repo or platform PASS. |

Gates: local individual artifacts first, no historical reproducer for authorization bypass, no external agent/services, paid requests, remote mutation, merge/tag/release, public schema, database migration, F1–F3, P3-C or unrelated subsystems. Do not treat a defensive test or the immutable historical results as v2.1 acceptance. Any required additional existing production file outside listed write-set needs Planner approval. This is a plan, not a claim of implementation.

## Frozen actual source and tests

Code `63c00f9082c25bed6be6b89ee276db4253410185`, tree `2dd581d19bfb737881df2bc50bbb0d884eb864cc`: only the following 27 Go source/test files. No other existing production files were modified. Scope transactional logic is in the separate new `internal/mcp/catalog_scope_transaction.go`; it is confined to the already allowed MCP package; no external broker, schema or root-wide projection field was added.

```text
A	cmd/lcx-go/catalog_maintenance.go
A	cmd/lcx-go/catalog_maintenance_test.go
M	cmd/lcx-go/main.go
A	config/catalog_trust.go
A	config/catalog_trust_test.go
A	config/catalog_trust_transaction.go
M	config/save.go
M	internal/daemon/config_coord.go
A	internal/daemon/d5_f4r2_publication_test.go
M	internal/daemon/daemon.go
A	internal/mcp/catalog_authority.go
A	internal/mcp/catalog_authority_v2_test.go
A	internal/mcp/catalog_gate.go
A	internal/mcp/catalog_scope.go
A	internal/mcp/catalog_scope_transaction.go
A	internal/mcp/catalog_wire.go
M	internal/mcp/registry.go
A	internal/safefs/authority_wire.go
A	internal/safefs/catalog_lock_other.go
A	internal/safefs/catalog_lock_test.go
A	internal/safefs/catalog_lock_unix.go
A	internal/safefs/publication.go
A	internal/safefs/publication_other.go
A	internal/safefs/publication_test.go
A	internal/safefs/publication_unix.go
A	runtime/catalog_maintenance.go
M	runtime/engine.go
```
