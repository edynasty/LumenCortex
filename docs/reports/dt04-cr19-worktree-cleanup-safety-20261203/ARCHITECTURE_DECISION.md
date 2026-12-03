# DT04-CR-19 — Architecture decision

**Decision:** A + B(quarantine only) + C, inside the existing ADR-0005 cleanup path. No new worktree manager, no persisted cleanup intent, no second precondition implementation for Delete and Remove.

| Option | Verdict | Why |
|---|---|---|
| A. confirmation + exclusive lease + final check | **adopted** | reuses lease, run lock, `mutationGuard`, the §5 matrix; closes cooperative races and the Desktop dispatch window |
| B. recoverable cleanup transaction | **partly adopted**: quarantine by `git worktree move`, verify, remove; recovery moves a quarantined checkout back | closes the window for writers that resolve the bound path, without a durable intent table; a crash leaves a recognisable quarantine name that the next cleanup restores |
| B'. persisted cleanup intent / journaled multi-step transaction | rejected | adds a durable state machine and a recovery owner for a step that is already idempotent by inspection; no evidence it closes more than the quarantine |
| C. fail closed where no binding is possible | **adopted** for: bare `KeepBranch` over ignored entries, truncated ignored listing, tree past the witness bound, non-owner bindings with a confirmation, locked/submodule worktrees (git refuses the move) | keeps user data; every legitimate mode stays available with a confirmation |

## What is bound

A confirmation is `Expect{Head, StatusDigest}` (KeepBranch) or `Discard{ExpectHead, ExpectStatusDigest}`. Planner §7.1 fields and where each is bound:

| Field | Bound by |
|---|---|
| workspace, session | the call itself (engine workspace, session id, Host scope + grant) |
| runtime kind, worktree role | `planCleanup`: any confirmation on a role other than owner is refused (`ErrWorktreeChanged`, `ErrWorktreeBorrowed`, `ErrWorktreeOwnership`) |
| checkout path | `validateManagedWorktreePath`; a link at the path fails inspection |
| checkout identity | tree witness: root directory device+inode, every entry's inode and ctime (darwin/linux) |
| Git registration | inspection requires the registered worktree with the bound branch, else uncertain |
| HEAD | compared under the lease and again in quarantine; branch deleted only at that tip |
| StatusDigest, ignored state | digest covers both listings and the full tree witness, ignored directories included |
| operation and mode | `KeepBranch`+`Expect` and `Discard` are distinct fields; `Expect` without `KeepBranch` is rejected |

## Why Default and bare KeepBranch need no confirmation

They now delete only what Git can restore: refused for dirty, ignored, or (default) unapplied state found under the lease; the quarantine check refuses any change after that inspection; the branch is deleted only at the inspected tip and kept by `KeepBranch`. A confirmation adds nothing to protect there, and requiring one would break the frozen 1.0–1.2 request shape for clean checkouts.

## Not claimed

Core cannot stop a non-cooperating process that already holds a descriptor or working directory inside the checkout from writing between the quarantine check and `git worktree remove` (`FILESYSTEM_CONCURRENCY_BOUNDARIES.md`).
