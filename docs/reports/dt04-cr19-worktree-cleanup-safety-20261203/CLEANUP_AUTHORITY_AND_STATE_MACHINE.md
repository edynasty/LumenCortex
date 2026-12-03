# DT04-CR-19 — Cleanup authority and state machine

One path for every owner cleanup: `cleanupOwnedWorktree` (`runtime/worktree_safety.go`).

```
Host: decode (unknown fields → INVALID_ARGUMENT) → mutationGuard(CapSessionsDelete, scope)
Core: run locks (session + temporary descendants)
   → worktree lease (exclusive)
   → recoverQuarantine (move back a checkout an interrupted cleanup left as .lc-quarantine-<name>-<16 hex>)
   → inspect (role, registration, HEAD, listings, tree witness)
   → planCleanup (matrix + confirmation)          ── refuse: nothing written
   → [Delete only] job cancel, under the captured grant
   → stop LSP/MCP for the path
   → git worktree move path → quarantine          ── fail (locked, submodules): refuse, nothing moved
   → verifyQuarantine (HEAD, digest, unverifiable) ── mismatch: move back, refuse ErrWorktreeChanged / ErrDiscardStale
   → git worktree remove quarantine (--force only for Discard) ── fail: move back if the directory is still there
   → branch: refuse if checked out elsewhere; update-ref -d at the inspected tip
   → [Delete] BeginPrivacyDeletion fence → purge   ── cleanup_pending from here (unchanged)
   → [Remove] unbind runtime key
   → journal; release
```

## Matrix change (ADR-0005 §5)

| Owner's worktree | default | `KeepBranch` | `KeepBranch` + matching `Expect` | `Discard` (matching) |
|---|---|---|---|---|
| clean | remove, delete branch at tip | remove, keep branch | same | force remove, delete branch at tip |
| unapplied commits | `ErrWorktreeUnapplied` | remove, keep branch | same | force remove, delete branch at tip |
| ignored entries | `ErrWorktreeIgnored` | **`ErrWorktreeIgnored`** (was: delete them) | remove with them, keep branch | force remove, delete branch at tip |
| dirty | `ErrWorktreeDirty` | `ErrWorktreeDirty` | `ErrWorktreeDirty` | force remove, delete branch at tip |
| incomplete inspection (truncated ignored listing, witness bound) | as above | as above | `ErrWorktreeUnbindable` | `ErrWorktreeUnbindable` |
| stale confirmation | — | — | `ErrWorktreeChanged` | `ErrDiscardStale` |
| borrower / uncertain / no worktree | unbind / `ErrWorktreeOwnership` / none | unbind / retain / none | **`ErrWorktreeChanged`** | `ErrWorktreeBorrowed` / `ErrWorktreeOwnership` / **`ErrWorktreeChanged`** |

All new refusals are `*WorktreeRefusal` carrying the fresh inspection and map to Host `PRECONDITION_FAILED` (`host/errors.go`).

## Authority sources

| Kind | Source | Confirmation |
|---|---|---|
| user-confirmed destructive (ignored, dirty, unapplied+discard) | Host grant + user's `Expect`/`Discard` | required, compared under lease and in quarantine |
| non-interactive safe cleanup (default, bare KeepBranch without ignored) | Host grant or CLI | none; deletes only Git-restorable state |
| recovery | Core itself under the lease | none; only moves a quarantined checkout back, never deletes |
| provision compensation | the provision receipt | unchanged (existing receipt check) |
