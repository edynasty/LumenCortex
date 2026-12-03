# DT04-CR-19 — Filesystem concurrency boundaries

| Writer / event | Window | Outcome | Evidence |
|---|---|---|---|
| Desktop or user before Host dispatch | user check → Core lease | caught by Core's inspection under the lease (bare KeepBranch refuses ignored; confirmations compare) | `TestOpusTCResidualWindowAfterRereadIsCoreCR19` on candidate; `TestCR19BareKeepBranchNeverDeletesIgnoredEntries` |
| LC run, borrower, host worktree op | any | excluded by run lock + worktree lease (unchanged) | existing lease tests |
| any writer resolving the bound path, after Core's inspection, before the move (job cancel, LSP/MCP stop) | inspection → quarantine | change is in the moved directory; `verifyQuarantine` refuses and moves back | `TestCR19WriteBeforeRemovalIsCaughtInQuarantine` writes after the move, the latest point; earlier writes reach the same check |
| writer resolving the bound path after the move | quarantine → remove | writes create a new path, not inside the checkout; the new path is never removed and blocks move-back (checkout kept in quarantine, reported) | `TestCR19RecreatedPathIsNeverOverwritten` |
| process holding an open descriptor or cwd inside the checkout | verify → `git worktree remove` | **not closed.** Core cannot revoke kernel handles; the write may be deleted | documented limit (ADR-0005 Limits) |
| link or replacement at the bound path | any | link fails path validation; a replacement has a different root inode and entry inodes | `TestCR19LinkAtTheBoundPathIsNotTheCheckout`, `TestCR19ReplacedCheckoutDoesNotInheritTheConfirmation` |
| crash between move and remove | — | next cleanup (under lease) moves the quarantine back before inspecting; the old confirmation applies only if the checkout is still identical | `TestCR19InterruptedQuarantineIsRecovered` |
| branch commit after inspection | inspection → delete | `update-ref -d <ref> <inspected>` fails; branch kept | `TestCR19BranchDeletionIsBoundToTheInspectedTip` |

## Platform scope

- Tree witness with inode and ctime: darwin and linux (`inspection_unix.go`, build tag `darwin || linux`). ctime cannot be set back by an unprivileged writer, so an in-place same-size rewrite with a restored mtime changes the digest.
- Other platforms (`inspection_other.go`): `entryIdentity` and `rootEntryIdentity` return `""`, so the witness covers path, mode, size and mtime only, with no checkout identity: a same-size rewrite with a restored mtime, or an identical replacement checkout, is not detected there. Windows was cross-built and vetted only; no native run.
- Quarantine is a sibling rename within the worktree root, so it never crosses a filesystem.
- Bounds: 2^19 entries, depth 256 (`worktree_tree_witness.go`). Past either, the digest is marked unverifiable and binds no confirmation.
- Content is not hashed: metadata witness only. A writer able to restore inode, size, mtime **and** ctime (root, or direct device access) is out of scope.
