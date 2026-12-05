# DT04-CR-19 — Cleanup Authority and State Machine

Every owner worktree cleanup—`DeleteSession`, `RemoveSessionWorktree`, Host `session.delete`, and `lcx-go worktree remove`—executes through the single authoritative pipeline `cleanupOwnedWorktree` (`runtime/worktree_safety.go`) and the bounded Recoverable Quarantine Vault (`runtime/worktree_quarantine_vault.go`).

```text
Host: decode (unknown fields → INVALID_ARGUMENT)
   → version/capability negotiation (1.3 required for Expect / RequiredCapabilities)
   → mutationGuard(CapSessionsDelete [+ CapSessionDeleteConfirm when Expect/Discard], scope)
Core: validateCleanupOptions (empty Expect, Discard+Expect, incomplete Discard → ErrInvalidCleanupOptions)
   → run locks (session + temporary descendants)
   → worktree lease (exclusive)
   → recoverQuarantine:
        1) recoverStagedVaultEntries (.lc-quarantine-vault/.staging-*):
             - if metadata committed: finalize atomic rename to entry dir
             - if uncommitted staging: move checkout back to original path if free, else preserve in vault as recovery_pending
        2) legacy .lc-quarantine-<name>-<16 hex>: move back if original path is free
   → [Stage: preflight] inspect (role, registration, HEAD, listings, IgnoredTruncated, CheckoutIdentity, TreeWitness)
   → [Stage: preflight] planCleanup (matrix + unified Expect/Discard)      ── refuse: ProvablyPreEffect=true
   → [Stage: job_drain] [Delete only] cancel active jobs under captured grant (tracks cancelledJobs)
   → [Stage: replan] re-inspect + planCleanup + inspectionDrifted check    ── refuse: ProvablyPreEffect=(cancelledJobs==0)
   → [Stage: execute_cleanup] stop LSP/MCP services for checkout path      ── SideEffectStarted=true from here
   → [Stage: execute_cleanup] git worktree move path → .lc-quarantine-*    ── fail (locked/submodules): refuse, nothing moved
   → [Stage: execute_cleanup] verifyQuarantine (HEAD, digest, CheckoutIdentity, !Unverifiable, !IgnoredTruncated)
        ── mismatch: moveBack → refuse ErrWorktreeChanged / ErrDiscardStale (or QuarantineKept if dest recreated)
   → [Stage: execute_cleanup] stageAndCommitToVault (under wt_quarantine_vault lock):
        1) enforce vault quota (MaxEntries=32, MaxBytes=256 MiB); run safe GC ONLY on expired witness-unchanged entries
           ── full: moveBack → refuse ErrQuarantineVaultFull
        2) stage under .lc-quarantine-vault/.staging-<id>/payload via atomic same-FS os.Rename
        3) re-compute ComputeWorktreeTreeWitness post-move:
           ── mismatch (late open-FD/cwd write before commit): moveBack → refuse ErrWorktreeChanged / ErrDiscardStale
        4) write metadata.json (fsync) + atomic os.Rename(.staging-<id> → <id>)
        5) GitPruneWorktreesNow(ctx) (`git worktree prune --expire now`)   ── DirectoryRemoved=true, Quarantined=true
   → [Stage: execute_cleanup] branch (Default/Discard):
        refuse if checked out elsewhere (ErrWorktreeBusy); update-ref -d <ref> <inspected-head>
   → [Stage: privacy_fence] [Delete] BeginPrivacyDeletion fence            ── PrivacyFenced=true from here (cleanup_pending)
   → [Stage: purge] [Delete] purge session/run/transcript state
   → [Remove] unbind runtime key
   → journal; release locks
```

## Matrix (ADR-0005 §5 — Final Contract Closure)

| Owner's worktree | `Default` | `Default` + `Expect` | `KeepBranch` | `KeepBranch` + `Expect` | `Discard` (matching) |
|---|---|---|---|---|---|
| clean | vault + prune, delete branch at tip | same (only if `Expect` matches) | vault + prune, keep branch | same (only if `Expect` matches) | vault + prune, delete branch at tip |
| unapplied commits | `ErrWorktreeUnapplied` | `ErrWorktreeUnapplied` (never widened) | vault + prune, keep branch | same (only if `Expect` matches) | vault + prune, delete branch at tip |
| ignored entries | `ErrWorktreeIgnored` | `ErrWorktreeIgnored` (never widened) | **`ErrWorktreeIgnored`** | vault + prune (reports `IgnoredFiles`), keep branch | vault + prune (reports `IgnoredFiles`), delete branch at tip |
| dirty | `ErrWorktreeDirty` | `ErrWorktreeDirty` (never widened) | `ErrWorktreeDirty` | `ErrWorktreeDirty` | vault + prune, delete branch at tip |
| `IgnoredTruncated` or `Unverifiable` | `ErrWorktreeUnbindable` | `ErrWorktreeUnbindable` | `ErrWorktreeUnbindable` | `ErrWorktreeUnbindable` | `ErrWorktreeUnbindable` |
| stale confirmation / option mismatch | — | `ErrWorktreeChanged` | — | `ErrWorktreeChanged` | `ErrDiscardStale` |
| borrower / uncertain / no worktree | unbind / `ErrWorktreeOwnership` / none | **`ErrWorktreeChanged`** (borrower→`ErrWorktreeBorrowed`) | unbind / retain / none | **`ErrWorktreeChanged`** (borrower→`ErrWorktreeBorrowed`) | `ErrWorktreeBorrowed` / `ErrWorktreeOwnership` / **`ErrWorktreeChanged`** |
| empty `Expect`, `Discard+Expect`, incomplete `Discard` | — | `ErrInvalidCleanupOptions` | — | `ErrInvalidCleanupOptions` | `ErrInvalidCleanupOptions` |

## Vault Lifecycle Operations (`runtime/worktree_quarantine_vault.go`, CLI `lcx-go worktree quarantine`)

| Operation | Behavior |
|---|---|
| `ListQuarantinedWorktrees` | Lists vaulted entries, live-checking each entry's `TreeWitness` (`state="quarantined"` vs `state="drifted"`). |
| `InspectQuarantinedWorktree(id)` | Returns full metadata, current witness verification result, and drift detection status. |
| `RestoreQuarantinedWorktree(id, dest)` | Restores vaulted payload to original or target path; refuses if destination already exists (never overwrites). |
| `PurgeQuarantinedWorktree(id, expectWitness)` | Witness-CAS permanent deletion: stages under `.purging-<id>`, re-verifies `TreeWitness == expectWitness`, aborts & restores to `<id>` if mutated; deletes only when witness matches. |
| `PruneQuarantinedWorktrees(now)` | Safe GC: removes ONLY expired entries whose live `TreeWitness` matches recorded commit witness. Any drifted entry is marked `state="drifted"` and is **never** auto-deleted. |

## Authority Sources

| Kind | Source | Confirmation |
|---|---|---|
| User-confirmed destructive (`KeepBranch+Expect`, `Discard`) | Host grant (`CapSessionsDelete` + `CapSessionDeleteConfirm`) + user's `Expect`/`Discard` | Required; compared under lease, after job drain, in quarantine, and post-vault-move |
| Constrained safe cleanup (`Default`, `Default+Expect`, bare `KeepBranch`) | Host grant (`CapSessionsDelete` [+ `CapSessionDeleteConfirm` if `Expect`]) or CLI | Optional on `Default` (constrains target without widening); deletes only Git-restorable state into quarantine vault |
| Recovery (`recoverQuarantine`) | Core under exclusive worktree lease + vault lock | None; never deletes user work—only moves uncommitted quarantine back or preserves in vault |
| Vault manual purge (`PurgeQuarantinedWorktree`) | Operator / CLI with exact `TreeWitness` | Witness-CAS required; refuses if post-detach writes occurred |
