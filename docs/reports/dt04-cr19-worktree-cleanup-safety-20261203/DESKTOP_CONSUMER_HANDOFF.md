# DT04-CR-19 — Desktop consumer handoff

Verified (isolated copy, `go mod edit -replace` to the candidate, frozen Desktop worktree untouched):

- Desktop `3170af81`, original probe `TestOpusTCResidualWindowAfterRereadIsCoreCR19`, unmodified: Core refuses with `PRECONDITION_FAILED`, Desktop surfaces `Refusal{Code: refused}`, checkout and `.env` kept, branch kept (`logs/03-…`).
- Desktop backend tests matching `Delete|Worktree|KeepBranch|Discard|Remove|Inspect|R5` pass against the candidate (`logs/04-desktop-backend-delete-worktree-final.log`).

This is consumer evidence, not Desktop Gate A sign-off.

## What Desktop must handle now (Host 1.2, no new field)

1. `session.delete {keepBranch:true}` over a checkout with ignored entries is refused with `PRECONDITION_FAILED`. Re-inspect and show the ignored entries. Offer: delete with `discard{expectHead, expectStatusDigest}` from that inspection (deletes the branch too), or cancel. Do not retry the bare KeepBranch.
2. Any `PRECONDITION_FAILED` on delete means the checkout differs from what was confirmed, or the binding is no longer the owner's: re-inspect; never reuse the old head/digest.
3. `hostapi.DeleteSessionResult` has no `ignoredFiles`. Desktop's `WorktreeCleanupResult.IgnoredFiles` must not be shown as "nothing deleted". With 1.2: `discarded:true` means ignored entries, dirty files and unapplied commits shown in the confirmed inspection were destroyed; a successful bare KeepBranch now implies there were none.
4. Digests from an older Core do not match; always take head/digest from an inspection made by the same Core.

## After the Host extension (P-1)

Send `expect:{head, statusDigest}` with `keepBranch:true`, taken from the inspection the user confirmed, only when the negotiated version advertises it. Read `ignoredFiles` from the result. A stale `expect` returns `PRECONDITION_FAILED`, handled as in 2.
