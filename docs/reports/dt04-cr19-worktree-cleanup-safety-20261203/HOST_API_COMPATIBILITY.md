# DT04-CR-19 — Host API compatibility

## On this branch: no wire change

`hostapi` is untouched. Host API 1.0–1.2 schemas, fixtures, methods and capabilities are byte-identical to `9ccc2007` (`git diff 9ccc2007 -- hostapi hostclient` is empty). `APIVersion` is unchanged.

Behaviour change for every Host client (1.0–1.2), through the unchanged `session.delete`:

| Request | Before | After |
|---|---|---|
| `keepBranch:true`, checkout has ignored entries | deletes them | `PRECONDITION_FAILED` (`ErrWorktreeIgnored`), inspection unchanged, nothing written |
| `keepBranch:true`, no ignored entries | remove, keep branch | same (plus quarantine check) |
| `discard{expectHead,expectStatusDigest}` | honoured if head+digest match | honoured if head+digest match under the lease **and** in quarantine; digest now includes the tree witness |
| `discard` on a session whose worktree binding is gone | deletes the session | `PRECONDITION_FAILED` (`ErrWorktreeChanged`) |
| default | unchanged rows; branch deleted only at the inspected tip | |

New error values map to the existing `PRECONDITION_FAILED` code; no new code, no new field. Digests from an older Core do not match a newer Core's digest; a client re-inspects (it already must, a digest is per inspection).

**Legitimate function narrowed until the extension lands:** a Host client cannot remove a checkout that has ignored entries **and keep its branch**. It can (a) remove them with a matching `discard` (which also deletes the branch, discarding unapplied commits), or (b) delete the ignored entries itself and retry. The runtime/CLI path (`WorktreeCleanup.Expect`, `lcx-go worktree remove --keep-branch HEAD DIGEST`) has the full function.

## Integration dependency: Host wire carrier (Planner decision P-1)

HP-P2 owns the Host API 1.3 version directory, capability names and dispatch. CR-19 does not create a competing 1.3. Required addition, to be placed by the HP-P2 integration owner in the next negotiated minor:

```jsonc
// DeleteSessionRequest (additive)
"expect": { "head": "<inspection.head>", "statusDigest": "<inspection.statusDigest>" }   // optional; valid only with keepBranch:true
// DeleteSessionResult (additive)
"ignoredFiles": ["..."]   // entries actually deleted with the directory (verified in quarantine); omitted when none
```

Rules the extension must keep:

1. `expect` maps 1:1 to `runtime.WorktreeCleanup.Expect`; `expect` without `keepBranch`, or with `discard` → `INVALID_ARGUMENT`; empty head or digest → `INVALID_ARGUMENT` (same as `discard` today).
2. Advertise through version negotiation only. A pre-extension server rejects the unknown field (`host/embedded.go` `checkJSON` → `INVALID_ARGUMENT`), so a client must send `expect` only after negotiating the new minor; it is never silently ignored.
3. Omitting `expect` stays safe: Core refuses ignored entries (fail closed). A consumer cannot get a weaker check by leaving the field out.
4. No old-interface bypass: the frozen shape can only reach the refusing path for ignored entries; `discard` stays bound.
5. `ignoredFiles` is reported only when deleted; a truncated listing never binds a confirmation, so a reported list is complete.
6. Embedded and daemon transports call the same `handleDeleteSession` → `DeleteHostSession`; the semantics are shared.

Conflicting files at integration: `hostapi/types.go` (`DeleteSessionRequest`, `DeleteSessionResult`), the new minor's schema and fixtures, `host/handlers.go` `handleDeleteSession`, `hostclient` delete call. CR-19 runtime/repository files do not overlap HP-P2's receipt files (`internal/session/host_receipts.go`, `internal/daemon/*`, `host/receipt*`); a three-way check is required when both land.
