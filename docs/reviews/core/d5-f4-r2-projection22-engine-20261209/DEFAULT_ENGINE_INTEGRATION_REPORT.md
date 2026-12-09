# Engine, Registry and deployment boundary

Candidate `3ff6cc881249d32097a5b91af4a3216881539df5`; tree `281975a82689d56e4f30358c18847358b51bb946`; parent `f1650ad7b8b4f39c421d7a01144d41c615fb4894`.

`runtime.OpenContext` uses the ordinary Engine construction path and a private deployment resolver. The shipped resolver has no independently qualified deployment owner to consult and returns no managed participant set. There is **no production opt-in** through CLI, environment, marker, UID, PID, generic shell, writeable cache directory or fixture. A controlled test may supply opened participants to the same private startup body. That is proof that this implementation path executes, not that a real installation is admitted.

| Startup situation | Effective behavior |
|---|---|
| No managed residue, no qualified deployment | Existing separate legacy behavior. No managed enrollment. |
| Known managed residue, unqualified or unsupported | Authorized live discovery only. Do not read legacy cold data or publish managed positives; do not erase existing debt. |
| Verified owned local fixture with established Root, both Scopes and GTA | `Registry.ActivateCatalog` verifies participants; performs bounded recovery and binds the managed backend. Cold reads recheck scope, trust, root descriptor, content digest and size. |

**Write route.** Start and refresh capture scope, config and relevant trust *before* discovery. Positive data is staged outside the final locks. Before publication the existing sequence is validated under GTA → Scopes in canonical key order → Root → Registry → server. No user trust callback or network operation under authority locks. Empty success is not encoded as an indefinitely usable positive: it records/checks exact eligible retirement and synchronizes removal. A diagnostic I/O failure is not a failed external release.

**Configuration.** Previously authorized public Global/Project MCP CAS and direct legacy mutation helpers now participate when their physically anchored document is enrolled. Project paths use the workspace's fixed `.lumencortex/mcp.json`; Global trust membership is still read from the original config, not a grant inferred from a sidecar. The Global config save routes, daemon trust choice and config patch, and legacy migration coordinate with the bounded existing GTA. A workspace-only request cannot redirect to the Global document. Inputs use typed prepublish, may-have-published and committed-with-later-error outcomes; postcommit failures do not undo database/release semantics. See `config/{catalog_participant,catalog_workspace,catalog_trust_transaction,save}.go`, `internal/mcp/{catalog_project_writer,catalog_scope_writer}.go`, `internal/daemon/config_coord.go`.

**What is not qualified.** Direct public Engine startup does not grant deployment. Controlled local Unix tests cover the Engine's registered workspace; an auxiliary session/worktree outside that domain remains live-only, not evidence of multi-worktree deployment support. The public npm/JS program is not an authorized write target; the inspection entry used in the baseline is the Go CLI, `lcx-go`. No Host schema, SQLite migration, provider or HP2 integration is included.
