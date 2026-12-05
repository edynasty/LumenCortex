# HP-P2 receipt continuity contract

Baseline `12e5c567a261614be989744769159196051eb66d`. Stable Host API unchanged. Global control remains the authority for namespace admission and workspace receipt lineage. A local receipt proves what was stored, not that the current global DB still vouches for that history.

| Global evidence | Historical read and targeted ACK | Business mutation / replay |
|---|---|---|
| Live authority verifies namespace principal, workspace identity/incarnation and sequence | Existing behavior under current authorization | Existing active/retired rules |
| Namespace actually pruned, surviving positive continuity proof | Allow only the original authenticated principal's existing receipt when the same workspace binding and sequence floor verify. ACK retains its existing narrow reconciliation semantics. | Always refuse |
| Revoked, explicitly fenced, foreign principal or failed continuity | Refuse; existing authorization/reconciliation errors | Refuse |
| Namespace missing without positive proof, missing control DB, rebuilt/unverifiable lineage, or proof retention expired | Fail closed with `RECONCILIATION_REQUIRED` for unverifiable continuity. No apparent `settled/succeeded` and no ACK based only on a local row. | Refuse |

**Storage rationale:** namespace deletion currently cascades the only workspace continuity record. The workspace DB has no independent evidence of an actual prune, and the existing shared HMAC key outlives a global DB rebuild. Retain a bounded receipt-continuity proof in the same global transaction as namespace pruning, using existing principal, workspace, store, database incarnation and sequence data. No backfill from absent namespace or workspace rows. Preserve legacy data with still-verifiable live continuity, not historical data whose only proof was already lost. The proof is history-only; it never admits a command or recreates a namespace. Proof exhaustion/expiry must fail closed; do not retain all namespaces.

On open, control DB initialization creates the additive proof table and indexes; existing receipt and namespace rows are not rewritten. Proofs are written only when a live, unfenced binding is actually pruned. The newest 4,096 workspace binding proofs survive independently of the retired namespace bound. Relevant revocations and unilateral workspace restores invalidate proofs. A downgrade does not uphold this rule: older binaries can still allow a lookup based only on absence.

**Restore:** backup and restore the control DB and workspace DBs as distinct authorities, with the established revoke/re-register and operator reconciliation procedure before reconnect. A global DB rebuilt without proofs cannot serve old workspace history. Workspace restoration below the recorded sequence floor or into a different incarnation cannot use that proof. There is no claim to detect a mutually consistent rollback of both databases, to prove the success of a historical mutation from a later run, or to recover results already pruned locally.
