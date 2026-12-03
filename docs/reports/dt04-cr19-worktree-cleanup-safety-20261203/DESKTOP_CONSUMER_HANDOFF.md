# DT04-CR-19 — Desktop Consumer Handoff (Host API 1.3)

## Isolated Real Desktop Verification (Desktop Repo Untouched)

Verified against an isolated `git archive` export of **`LumenCortex-Desktop` @ `5b6d7995c5831752c2a55bfd34fddecd71d4c311`** with `go.mod` `replace` pointing at Core candidate `4ea710e1` (temporary verification directory deleted after archiving logs; `LumenCortex-Desktop` working tree and HEAD completely untouched):

- **Full Desktop backend suite with `-race`:** `env -u GOFLAGS go test -v -count=1 -race ./internal/backend` → **PASS (`139.390s`)** (`logs/desktop-5b6d7995-consumer-verify.log`).
- **Unmodified residual-window probe (`TestOpusTCResidualWindowAfterRereadIsCoreCR19`):** Core refuses bare `keepBranch:true` over newly written `.env` with `PRECONDITION_FAILED`, Desktop surfaces structured refusal, checkout + `.env` + branch all preserved intact.
- **Host API 1.3 consumer contract test (`TestCR19DesktopV13ConsumerContractVerification`):**
  1. Negotiates `1.3` with `CapSessionDeleteConfirm` when granted and omits it when negotiated `1.2`.
  2. `Default+Expect` constrains clean deletion without widening to ignored files.
  3. `KeepBranch+Expect` removes confirmed ignored files, preserves branch, and returns exact `IgnoredFiles` + `Quarantined: true`.
  4. Stale `Expect` returns `PRECONDITION_FAILED` with sanitized `WorktreeRefusalDetails` (zero raw paths, exact counts/reason/`CheckoutIdentity`).
  5. `hostclient` talking to a pre-1.3 server fails locally with `NOT_SUPPORTED` instead of silently dropping `Expect`.

> This is Core-side consumer compatibility evidence, **not** Desktop HB-S08 Gate A sign-off. Gate A remains open until independent Core review passes and Desktop performs its own production adoption/acceptance.

## How Desktop Should Consume Host API 1.3

1. **Negotiate capability first:** Check negotiated API minor `>= 1.3` and `CapSessionDeleteConfirm` (`sessions.delete.confirm.v1`) in session capabilities before sending `DeleteSessionRequest.Expect` or `RequiredCapabilities`.
2. **Bind user confirmations with `WorktreeExpectation`:** Populate `Expect` from the inspected checkout (`RuntimeKind`, `Role`, `Branch`, `CheckoutIdentity`, `Head`, `StatusDigest`, `HasIgnored`). Never send raw filesystem paths on the wire.
   - `Default + Expect`: safely constrains deletion of a clean checkout to the inspected target without widening `Default`.
   - `KeepBranch + Expect`: removes confirmed ignored entries while keeping the branch (resolving the 1.2 interim restriction).
   - `Discard`: continues to require matching `ExpectHead` + `ExpectStatusDigest` (never combine `Discard` and `Expect`—returns `INVALID_ARGUMENT`).
3. **Consume structured refusals (`DecodeWorktreeRefusalDetails(err)`):** On `PRECONDITION_FAILED` or `CAPACITY_EXCEEDED`, decode sanitized `WorktreeRefusalDetails` (`Reason`, counts, `CheckoutIdentity`, `IgnoredTruncated`, `Unverifiable`, `Retryable`) to drive UI prompts; always re-inspect before retrying and never reuse stale `Head`/`StatusDigest`.
4. **Consume truthful result fields:** Read `DeleteSessionResult.IgnoredFiles` (exact list verified in quarantine; omitted when empty) and `DeleteSessionResult.Quarantined` (`true` when committed to the Recoverable Quarantine Vault).
5. **Pre-1.3 fallback remains fail-closed:** When connected to a 1.2 Core (or when `CapSessionDeleteConfirm` is not negotiated), omit `Expect`; Core continues to refuse bare `keepBranch:true` over ignored entries with `PRECONDITION_FAILED`.
