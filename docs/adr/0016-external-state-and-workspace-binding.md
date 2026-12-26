# ADR-0016: External state, workspace binding and the protected-path guard

> Current amendment: Central storage remains the default. The global `storage.dir` selects the central root. `storage.mode: workspace` explicitly selects private project state, not a migration; protect it with `.gitignore` and keep rejecting Git-carried databases. Only a trusted project may override the mode.

- **Status:** Accepted
- **Date:** 2026-10-25
- **Owners:** project owner
- **Supersedes:** the rule that a workspace's database lives in `<workspace>/.lumencortex` (data-model.md "SQLite persistence")
- **Superseded by:** none

## Context

The state database, its locks, run locks and backups lived in `<workspace>/.lumencortex`. Three
problems follow from that placement:

1. **Repository-carried state (SECURITY-002).** A repository can commit `.lumencortex/lumencortex.db`.
   Core opened it without asking where it came from, so a clone could ship history, Task State and
   approvals that this machine never produced.
2. **Two authorities.** A host that computes its own state path (Desktop passing `repoDir`) and a CLI
   that uses the default can open two databases for one workspace; the run locks that serialize
   work then protect nothing.
3. **State inside the file tools' reach.** `write_file` and `apply_patch` work anywhere in the
   workspace, which includes the database.

The cognition design (T0-S1 of the engineering plan) fixes all three before any new table is added.

## Decisions

### D1 — Core decides where state lives

State directory of a workspace, in order:

1. `Options.RepoDir`, when set (tests and self-checks). It is bound and checked like any other.
2. The **external** directory, when it holds `lumencortex.db`.
3. `<workspace>/.lumencortex`, when it holds `lumencortex.db` and the external one does not:
   **legacy** mode, opened in place, nothing moved or copied.
4. Otherwise the external directory, created on Open (`0700`).

External directory: `<root>/<name>-<hash>` where `<root>` is
`$XDG_STATE_HOME/lumencortex/workspaces` when `XDG_STATE_HOME` is an absolute path and
`~/.local/state/lumencortex/workspaces` otherwise (the convention `config.GlobalDir` uses for
`XDG_CONFIG_HOME`), `<name>` is the sanitized final component of the canonical path (letters, digits,
`.`, `-`, `_`; at most 40 characters; `workspace` when nothing is left) and `<hash>` the first 16 hex
digits of the SHA-256 of the canonical path.

The **canonical path** is the absolute path with symbolic links resolved and every component spelled
as the file system stores it. Aliases through `..`, symbolic links, case variants and Unicode NFC/NFD
variants therefore name one workspace and one state. Moving or renaming a workspace makes it a new
workspace; the old state is left where it is.

`Engine.StateInfo()` reports `Mode` (`external` or `legacy`), `Path`, the bound `Workspace`, and
`LegacyResidue` (the legacy directory, when a legacy database still exists beside an external state
in use). Hosts and the CLI do not pass `RepoDir`.

### D2 — The state database is bound to its workspace

`metadata.workspace_binding` holds `{canonicalPath, createdAt, coreVersion}`. No numbered migration is
needed: `metadata` exists since schema 1. The migration that creates schema 6 writes the row in its own
transaction (`migrate.StepHook`), so schema 6 and the binding commit together: an open that stops after
that migration (crash, cancellation, a failed read) leaves a bound database, never one the rule below
refuses. A database already at schema ≤ 5 that is opened without migrating does not exist for this
binary, so every adoption goes through that transaction.

- Binding for another workspace, or an unreadable row: `ErrStateBindingMismatch`. The row is not
  rewritten and no new database replaces the refused one.
- No row: a database that was at schema **≤ 5** before this open predates the rule and is adopted
  (the row is written); one at schema **≥ 6** is refused with `ErrStateBindingMismatch`, because
  every database this Core creates from schema 6 on carries a binding, so a missing one means a
  constructed file.
- `bind.lock` (`<state>/bind.lock`, exclusive) is held from before the migration until the binding is
  verified. Two processes that open a new workspace together therefore get one database and one
  binding; the writer reads the row back after `INSERT … ON CONFLICT DO NOTHING`.

### D3 — Repository-carried databases are refused

A legacy or `RepoDir` database that `git ls-files --error-unmatch` reports as tracked is refused with
`ErrRepositoryCarriedState` before anything is opened. Outside any repository, or without `git`, it
is untracked. A repository in which the probe fails for any other reason refuses the open: the file
is neither adopted nor assumed safe. When the external state exists the legacy file is not opened and
is not probed.

### D4 — Configuration is not state

`mcp.json`, `skills/` and `cognition.json` are read from `<workspace>/.lumencortex/` in every mode.
Only the database, its locks, run locks and backups moved.

### D5 — Protected-path guard for the file tools

`read_file`, `list_dir`, `write_file`, `replace_in_file`, `apply_patch` and `lsp_rename` refuse
(`toolset.ErrProtectedPath`) the external state tree (and an explicit `RepoDir`) and, in
`<workspace>/.lumencortex`, the state files: `lumencortex.db*`, `db.lock`, `bind.lock`, `runs/`, `titles/`,
`backups/`, `checkpoint.pending*`, `legacy-state-*`. The legacy files stay protected after the external
state took over. Project configuration beside them is not protected.

The guard resolves the real path and compares it, without regard to case, against those roots; then it
compares **file identity** (`os.SameFile`: device and inode, or the Windows file index) of the existing
part of the path and every directory above it in the workspace and, after the open, of the descriptor.
Identity covers hard links, case and normalization spellings the file system folds, and a path swapped
between validation and open. Single-link files do not require listing historical session locks.
For possible hard-link aliases the guard checks lock identities in `runs/` and `titles/` with a
4096-entry bound and refuses an unprovable lookup. A write opens without truncating and truncates
only after the identity check, so a refused write changes nothing. `apply_patch` validates a delete
again immediately before removing.

`lsp_rename` is a file-modification tool like `write_file` and `apply_patch`, not an exception: it
needs the `write` permission, it is classified as a work-tree mutation for the execution record, and
it applies the language server's workspace edit through this same guard and the same atomic batch.
Every path of the edit is resolved and checked before the first byte is written, a path that escapes
the workspace (through `..` or a symlink), lands in protected state, is not a regular workspace file,
or is named twice, refuses the whole rename with nothing changed. Resource operations of a workspace
edit (`create`, `rename`, `delete` of a file) are refused rather than applied: only text edits are
written. A batch that fails while writing is rolled back as `apply_patch`'s is.

The host's own read of a checkout file (`Engine.ReadWorkspaceFile` / `SessionReadWorkspaceFile`,
CORE-REQ-02, through `toolset.ReadHostFile`) runs this same guard, not a copy: the same resolve, the
same descriptor identity check, and the descriptor re-checked against the path's resolution inside the
checkout. It refuses state with `runtime.ErrProtectedPath`, which aliases `toolset.ErrProtectedPath`.

Read-only LSP requests check the workspace path before launch and read the document through the
guarded reader when synchronizing with the language server. Tool results cannot expose protected
locations. This does not sandbox the language server's independent indexing.

Tool policy uses a workspace identity under the user's state root independent of `storage.dir`.
Read-only probes do not migrate data. A bound open can carry forward an older custom-root policy;
settings refuse to leave a denylist behind. Explicit host state directories stay isolated.

## Not provided

**This is not a sandbox.** `shell` runs with the user's permissions and can open the database, change
the environment, or create links with any name. The guard narrows what the file tools can do; it does
not isolate the process. OS-level isolation is outside this decision. The guard also leaves
repository search and Git operations to their own policies and does not close a swap of a parent
directory for the final `os.Remove` of a patch delete.

## Alternatives considered

- **Keep `.lumencortex` and reject tracked files only.** Leaves the two-authority problem and the file
  tools' reach unchanged.
- **Hash only the path string.** Case and normalization aliases and symlinks would create several
  states for one directory.
- **A numbered migration for the binding.** Not needed; it would add a migration owner to the first
  slice of the plan.
- **Migrate legacy databases on first open.** Needs an owner decision on retention (O-2) and a
  recoverable procedure; it is a separate slice. Legacy databases are opened in place until then.

## Consequences

### Positive

- One state per workspace across Desktop, CLI and tests; a clone cannot bring state.
- File tools cannot damage or read the database.

### Negative

- Moving or renaming a workspace starts with an empty history. A legacy workspace that moves with its
  `.lumencortex` directory is refused by the binding until it is rebound; there is no rebinding
  command yet.
- (Closed in the G0a/T1-S1 joint gate.) An open interrupted between the schema-6 migration and a
  separate binding write used to leave a database every later open refused, including an upgraded
  legacy database with its history; the binding is now part of the schema-6 transaction
  (`TestInterruptedOpenAfterMigrationStillBinds`).
- Every Open takes `bind.lock` and, for a legacy or `RepoDir` database inside a repository, runs one
  `git` process.

## Verification

`runtime/state_test.go`, `runtime/statedir_test.go`, `internal/session/binding_test.go`,
`internal/toolset/guard_test.go`; slice report `docs/reports/cognition/t0-s1-state-20261025.md`.
