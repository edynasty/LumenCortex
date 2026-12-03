# DT04-CR-19 — Implementation report

- Requirement: DT04-CR-19, P1, blocks Desktop HB-S08 Gate A.
- Implementer: Claude Opus 5.5 (`local-anthropic/combo/claude-opus-5-5`, this omp session). No independent PASS claimed.
- Branch: `fix/core-dt04-cr19-worktree-cleanup-safety-20261203`, worktree `wt/core-dt04-cr19-worktree-cleanup-safety-20261203`.
- Baseline: `9ccc20075de0f07d472e2d250348a4cb66df616c`, tree `e593758203bd14fa50c567178dd4fd956f8f8f9b`.
- Commits, tree, push state: `INDEPENDENT_REVIEW_HANDOFF.md`.

## Changes

| File | Change |
|---|---|
| `runtime/worktree_safety.go` | `WorktreeCleanup.Expect` (`WorktreeExpectation{Head, StatusDigest}`); `planCleanup`: bare KeepBranch refuses ignored entries, `Expect` compared like `Discard`, incomplete inspection binds nothing (`ErrWorktreeUnbindable`), confirmations need the owner binding; removal through quarantine (`removeQuarantined`, `verifyQuarantine`, `moveBack`, `recoverQuarantine`); branch deletion always at the inspected tip and refused while checked out elsewhere; new errors `ErrWorktreeChanged`, `ErrWorktreeUnbindable`; `Unverifiable` in the inspection |
| `internal/repository/worktree.go` | `GitMoveWorktree` (refuses an existing destination); status digest includes the tree witness and reports `Unverifiable`; unconditional `GitDeleteBranch` removed (no caller left) |
| `internal/repository/worktree_tree_witness.go` | bounded `WalkDir` witness: root identity, per-entry path, mode, size, mtime, identity; links not followed; 2^19 entries, depth 256 |
| `internal/repository/inspection_unix.go`, `inspection_other.go` | `entryIdentity` (dev, inode, ctime) and `rootEntryIdentity` (dev, inode) on darwin/linux; empty elsewhere |
| `host/errors.go` | `ErrWorktreeChanged`, `ErrWorktreeUnbindable` → `PRECONDITION_FAILED` |
| `cmd/lcx-go/main.go` | `--keep-branch [HEAD DIGEST]` |
| `docs/adr/0005-…md`, `.zh-CN.md` | amended (status, options, matrix row, disk phase, invariant, limits, CLI) |
| tests | `runtime/dt04_cr19_worktree_cleanup_test.go`, `internal/repository/worktree_tree_witness_test.go`, `host/dt04_cr19_delete_test.go`; `runtime/worktree_safety_test.go` subtest updated: bare KeepBranch over ignored entries is now refused (the old assertion pinned the loss) |

Not changed: `hostapi`, `hostclient`, schemas, fixtures, `APIVersion`, product version, database schema, receipts.

## Decisions taken during implementation

- Duplicate destination guard in `moveBack` removed after mutation m4 showed it was equivalent to `GitMoveWorktree`'s guard.
- Default and bare KeepBranch keep the frozen request shape; they are made safe by refusing unrecoverable state rather than by requiring a confirmation (`ARCHITECTURE_DECISION.md`).
- The Host wire field is not added here (HP-P2 owns 1.3): Planner decision P-1.

## Remaining limits

- Open-descriptor writers inside the checkout between the quarantine check and removal (not closable by Core).
- Non-darwin/linux witness has no inode/ctime.
- Host clients cannot keep the branch while removing ignored entries until P-1.
- AC08 has no dedicated barrier at LSP/MCP stop; AC17 interruption is simulated, not a process kill inside the quarantine step.
- HP-P2 receipt classification must change at integration (`RECEIPT_AND_RECOVERY_CONTRACT.md`).

## Planner decisions requested

- **P-1** Host wire carrier for `expect` and `ignoredFiles`: place it in HP-P2's next negotiated minor (proposed shape in `HOST_API_COMPATIBILITY.md`), or authorise a separate negotiated extension. Until then the interim behaviour above holds.
