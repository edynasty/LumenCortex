# DT04-CR-19 — Host API Compatibility & Formal 1.3 Consumer Contract

## Version & Schema Guarantee

- **Negotiated minor bumped:** `hostapi.APIMinor = 3`, `hostapi.SchemaV13ID = "lc.hostapi.v1.3"`.
- **Frozen 1.0–1.2 strictly untouched:** `git diff 9ccc20075de0f07d472e2d250348a4cb66df616c -- hostapi/schema/host-api-v1.json hostapi/schema/host-api-v1.1.json hostapi/schema/host-api-v1.2.json hostapi/testdata/v1 hostapi/testdata/v1.1 hostapi/testdata/v1.2` is **empty**.
- **New 1.3 artifacts generated & contract-tested:**
  - `hostapi/schema/host-api-v1.3.json`
  - `hostapi/testdata/v1.3/WorktreeExpectation.json`
  - `hostapi/testdata/v1.3/WorktreeRefusalDetails.json`

## Additive Host API 1.3 Wire Surface (`hostapi/worktree_v13.go`, `hostapi/types.go`, `hostapi/methods.go`)

1. **New capability:** `CapSessionDeleteConfirm = "sessions.delete.confirm.v1"` (added to `SupportedCapabilities()`, gated by `CapSessionsDelete` in `host/handlers.go`).
2. **`DeleteSessionRequest` (additive `omitempty` fields):**
   - `expect?: WorktreeExpectation` — `{ runtimeKind?, role?, branch?, checkoutIdentity?, head, statusDigest, hasIgnored? }`. **Zero raw filesystem paths on the wire.**
   - `requiredCapabilities?: string[]` — optional caller-asserted capabilities that must be supported, available, and permitted before execution.
3. **`DeleteSessionResult` (additive `omitempty` fields):**
   - `ignoredFiles?: string[]` — exact list of ignored relative entries quarantined with the checkout (verified in quarantine; never truncated).
   - `quarantined?: boolean` — `true` when the removed checkout was committed into Core's Recoverable Quarantine Vault.
4. **Sanitized refusal details (`WorktreeRefusalDetails`, `DecodeWorktreeRefusalDetails(err)`):**
   - Open enum `WorktreeRefusalReason` (`dirty`, `unapplied`, `ignored`, `changed`, `discard_stale`, `unbindable`, `busy`, `borrowed`, `ownership`, `quarantine_vault_full`).
   - Carries only sanitized metadata (`reason`, `runtimeKind`, `role`, `branch`, `checkoutIdentity`, `head`, `statusDigest`, `dirtyCount`, `unappliedCount`, `ignoredCount`, `ignoredTruncated`, `unverifiable`, `quarantined`, `retryable`). **Zero raw paths, zero internal error strings.**
   - Returned on `PRECONDITION_FAILED` / `CAPACITY_EXCEEDED` only when the session negotiated Host API `1.3+`, holds `CapSessionDeleteConfirm`, and passed `holdGrantGeneration` delivery check.

## Version Negotiation & Fail-Closed Compatibility Rules

| Client / Server Pair | Negotiation & Behavior |
|---|---|
| 1.0–1.2 client → 1.3 server | Server negotiates `1.1` (if `minor < 2`) or `1.2` (if `minor == 2`) and hides 1.3-only capabilities (`isV13OnlyAddedCapability` hides `CapSessionDeleteConfirm`). Bare `keepBranch:true` over ignored entries fails closed with `PRECONDITION_FAILED` (`ErrWorktreeIgnored`). `discard` remains bound to `HEAD` + full tree-witness digest + quarantine vault. Refusal details are omitted for pre-1.3 clients. |
| 1.3 client (`hostclient`) → pre-1.3 server | `hostclient.Client.DeleteSession` checks negotiated `minor >= 3` and `CapSessionDeleteConfirm` before sending `Expect` or `RequiredCapabilities`; pre-1.3 servers fail locally with `NOT_SUPPORTED` instead of silently dropping `Expect`. |
| 1.3 client without `CapSessionDeleteConfirm` grant → 1.3 server | `host/handlers.go` `requireUsable` distinguishes `!Supported || !Available` (`NOT_SUPPORTED`) from `!Permitted` (`PERMISSION_DENIED`) so ungranted callers receive `PERMISSION_DENIED` deterministically. |
| Embedded host capability honesty | `host.Embedded` continues to report `CapDaemonDetach`, `CapReceiptsDurable`, and `CapConfiguration` as `Supported=false` (`isV13OnlyAddedCapability` matches HP-P2 `3f1d3adf` naming for clean merge). |

## Error Code Mapping (`host/errors.go`)

| Core Sentinel | Host API Error Code |
|---|---|
| `ErrInvalidCleanupOptions` | `INVALID_ARGUMENT` |
| `ErrQuarantineVaultFull` | `CAPACITY_EXCEEDED` |
| `ErrWorktreeDirty`, `ErrWorktreeUnapplied`, `ErrWorktreeIgnored`, `ErrWorktreeChanged`, `ErrDiscardStale`, `ErrWorktreeUnbindable`, `ErrWorktreeBusy`, `ErrWorktreeBorrowed`, `ErrWorktreeOwnership` | `PRECONDITION_FAILED` |

## HP-P2 `3f1d3adf` Merge Compatibility

CR-19 intentionally uses the exact same `isV13OnlyAddedCapability` helper pattern in `host/worktree_refusal_v13.go` as HP-P2 `3f1d3adf`. When merging CR-19 with HP-P2, combine the predicate list (`CapSessionDeleteConfirm` alongside HP-P2's daemon/receipt/config capabilities) and regenerate `host-api-v1.3.json` once from the merged types. Frozen `1.0–1.2` schemas remain untouched.
