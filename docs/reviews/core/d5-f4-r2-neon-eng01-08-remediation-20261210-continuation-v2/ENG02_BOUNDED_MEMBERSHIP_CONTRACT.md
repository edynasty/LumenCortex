# ENG-02 — Opaque membership boundary

`GTA_OPAQUE_MEMBERSHIP_RECOVERY_LIMITATION` is the Planner-approved availability limit, not an independent ENG-02 closure. The prior physical membership is accepted only when positively reconstructed against the existing whole-set digest. A missing spelling, remembered positive row by itself, or recreated directory does not prove a grant. No GTA, Scope, Root, or Host API schema changes.

| Condition | Contract and evidence anchor |
|---|---|
| Vanished tracked member; exact prior set established from surviving identities and durable rows | A normal authorized configuration save can revoke that member. The other member's Hold and epoch remain intact. Recreating the removed directory does not restore the revoked grant. `TestEngRem02RemovedTrackedWorkspace`. |
| Vanished untracked member; prior set cannot be reconstructed | The established unrelated member can still Hold. Ordinary saves preserving the unresolved set are allowed. A membership-changing save is refused before target publication and leaves the document unchanged. `TestEngRem02OpaqueMembershipSave`; sealed witness 281 on the preceding patch. |
| Original physical identity can again be positively established | Recheck the current document and use normal authorized CAS. A change can proceed if the recovered identity set matches the recorded digest; a new directory at the same spelling is not proof. `TestEngRem02OpaqueMembershipSave` tests restoring the same directory identity. |
| Ordinary legacy operation with no managed participant | The opaque-membership restriction does not apply. If managed namespace residue exists but the authority is unavailable, the writer refuses rather than falling back to legacy publication. `TestEngRem02OpaqueMembershipSave`. |

## Existing error contracts

`config.Save` returns `ErrTrustMembershipUnresolved` with `ErrSaveUnpublished` on the opaque membership-changing refusal. This is not `ErrConflict`. Daemon maps it to `PRECONDITION_FAILED` with safe `details.reason: GTA_OPAQUE_MEMBERSHIP_RECOVERY_LIMITATION`; no directory name, physical key, or digest is disclosed. The normal global receipt records a rejection and replay returns the same diagnostic. Ordinary expected-digest conflict remains distinct. `TestEngRem02MembershipRefusalIsDurableAndDistinct` covers the actual RPC and SQLite rejection/replay path.

## Owner procedure and qualification prerequisite

Use the normal config read and CAS flow after restoring access to the **same** original filesystem identity, where that can be established. For a vanished tracked member whose prior set is still positively reconstructable, use the normal authorized removal edit; the present-document fingerprint and set evidence must match. These operations cannot reconstruct a permanently lost untracked key from the whole-set digest. There is no supported automatic recovery or force reset for that condition in this candidate. Preserve the records and keep managed deployment admission blocked until a supported, separately qualified recovery procedure exists for it. Do not delete the authority directory or substitute an unrelated directory to make a save pass.

Execution results are in [ENG02_CONTRACT_TEST_RECEIPT.json](ENG02_CONTRACT_TEST_RECEIPT.json).