# DT04-CR-19 — Architecture Decision (Final Contract Closure)

**Candidate:** `4ea710e1f3e3357f9a058ad5b74ffdd02bbd8819` / tree `e54b578d40662bef20dee6157a9737b8c32dcd46` (linear successor to Opus first-pass `3a31c69f` + evidence `12917fc2` on baseline `9ccc20075de0f07d472e2d250348a4cb66df616c`).

**Decision:** **A + B (Quarantine + Recoverable Quarantine Vault) + C (Fail-Closed)** inside the existing ADR-0005 cleanup path. One unified authority boundary (`cleanupOwnedWorktree` in `runtime/worktree_safety.go`) serves `DeleteSession`, `RemoveSessionWorktree`, Host `session.delete`, and CLI `lcx-go worktree`. No second cleanup state machine, no persisted cleanup intent table, no silent widening of `Default` or `KeepBranch`.

| Option | Verdict | Why |
|---|---|---|
| A. Unified confirmation + exclusive lease + final verification | **adopted (full)** | Reuses exclusive worktree lease, session/descendant run locks, `mutationGuard`, and ADR-0005 §5 matrix; `WorktreeExpectation` binds all applicable fields uniformly across `Default`, `KeepBranch`, and `Discard` on both `DeleteSession` and `RemoveSessionWorktree`. |
| B. Quarantine + Recoverable Quarantine Vault | **adopted (full)** | Moves checkout into sibling `.lc-quarantine-*`, verifies `HEAD` + full tree witness + non-truncated ignored state + checkout identity, then commits into `.lc-quarantine-vault/<id>` via atomic same-FS rename + post-move tree-witness re-verification (never immediate irreversible `rm -rf`). Late open-FD/`cwd` writes before vault commit trigger rollback (`ErrWorktreeChanged`/`ErrDiscardStale`); late writes after detach land inside the vaulted directory, are detected by witness mismatch (`state="drifted"`), are immune to safe GC, and remain restorable via `RestoreQuarantinedWorktree` / `lcx-go worktree quarantine restore`. |
| B'. Persisted cleanup intent / journaled multi-step DB table | rejected | Unnecessary complexity: crash recovery is already deterministic and idempotent from filesystem markers (`.lc-quarantine-*` and `.lc-quarantine-vault/.staging-*`) under the exclusive worktree lease and vault lock (`wt_quarantine_vault`). |
| C. Fail closed where binding or capacity cannot be proven | **adopted (full)** | Refuses bare `KeepBranch` over ignored entries, truncated ignored listings (on Default, bare KeepBranch, and confirmed modes), witness-bound overflow (`2^19` entries / depth `256`), non-owner confirmations, conflicting/empty options (`ErrInvalidCleanupOptions`), locked/submodule worktrees, and vault quota exhaustion (`ErrQuarantineVaultFull`). |

## What Is Bound (`WorktreeExpectation`)

Both `WorktreeCleanup.Expect` (supported on `Default` and `KeepBranch` — never widens `Default`) and `WorktreeCleanup.Discard` bind the authoritative target identity:

| Field | Bound by |
|---|---|
| `workspace`, `session` | Engine workspace, session ID, Host scope + `CapSessionsDelete` + `CapSessionDeleteConfirm` grant |
| `RuntimeKind`, `Role` | `WorktreeExpectation.RuntimeKind`, `WorktreeExpectation.Role` (and owner-only invariant in `planCleanup`: non-owner confirmations fail closed with `ErrWorktreeChanged` / `ErrWorktreeBorrowed` / `ErrWorktreeOwnership`) |
| `Path` | `WorktreeExpectation.Path` (runtime/CLI) + `validateManagedWorktreePath` (symlinks rejected); omitted from Host wire types so Host 1.3 never leaks raw filesystem paths |
| `CheckoutIdentity` | Opaque SHA-256 hash of root directory `dev:inode` (unix) / normalized root identity (`opaqueRootIdentity`), verified under lease and across quarantine |
| `Branch`, `Head` | Git registered worktree + bound branch + exact `HEAD`, verified under lease, after job drain, and in quarantine; branch deleted only via `update-ref -d <ref> <inspected-head>` and refused if checked out elsewhere |
| `StatusDigest`, `HasIgnored` | Full digest covering porcelain status, ignored entries, and bounded tree witness (including nested ignored directories), plus optional `HasIgnored` boolean expectation; `IgnoredTruncated` and `Unverifiable` always refuse destructive cleanup |
| Operation & mode | `Default+Expect` constrains target identity without widening Default (still refuses dirty, unapplied, ignored, truncated); `KeepBranch+Expect` allows removing confirmed ignored entries while keeping branch; `Discard` requires `ExpectHead`+`ExpectStatusDigest`; `Discard+Expect` or empty `Expect` is rejected with `ErrInvalidCleanupOptions` (`INVALID_ARGUMENT`) |

## Host API 1.3 Formal Consumer Delivery

Planner Final Contract Closure superseded Opus's P-1 deferral: Host API 1.3 (`hostapi/schema/host-api-v1.3.json`, `hostapi/testdata/v1.3/`) now formally delivers:
- Additive `DeleteSessionRequest.Expect` (`hostapi.WorktreeExpectation`, zero raw paths) and `RequiredCapabilities`.
- Additive `DeleteSessionResult.IgnoredFiles` and `Quarantined`.
- Capability `sessions.delete.confirm.v1` (`CapSessionDeleteConfirm`), gated by `CapSessionsDelete` and hidden on negotiated 1.0–1.2 sessions.
- Sanitized opt-in `WorktreeRefusalDetails` (open enum `WorktreeRefusalReason`, counts/booleans/opaque `CheckoutIdentity`, zero raw paths).
- Frozen Host API 1.0–1.2 schemas and fixtures remain byte-identical to `9ccc2007`.

## Honest Limits (Never Overclaimed)

- Core cannot revoke kernel file descriptors or live `cwd` handles held by an uncooperating external OS process. Instead of claiming kernel-level prevention, CR-19 eliminates immediate irreversible deletion by quarantining into the bounded Recoverable Quarantine Vault and verifying tree witness both before and after the atomic vault rename (`FILESYSTEM_CONCURRENCY_BOUNDARIES.md`).
- Unix (`darwin || linux`) tree witness includes `dev`, `inode`, and `ctime`; non-Unix platforms fall back to path/mode/size/mtime metadata and were cross-built/vetted only (no native Linux/Windows test execution on this macOS host).
