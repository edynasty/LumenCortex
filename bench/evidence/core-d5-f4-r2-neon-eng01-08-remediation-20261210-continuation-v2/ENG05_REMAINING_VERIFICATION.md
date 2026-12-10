# ENG-05 — Directly observed drift and evidence preservation

Scope: author-side defensive verification in isolated fixtures. No review acceptance or deployment qualification. The continuation does not change the drift quarantine or retry implementation. See [test receipt](ENG02_CONTRACT_TEST_RECEIPT.json) for the frozen tree, exact command, and observed results.

| Boundary | Inspectable evidence |
|---|---|
| Distinguish observed Scope drift from an ordinary losing CAS | `TestEngRem05ScopeObservedDriftDoesNotReportCAS` first exercises a wrong expected digest on intact state. It then presents a harmless unrecognized document image and checks `ErrSaveUnpublished`, authority uncertainty rather than CAS conflict, and the stored quarantine marker. |
| Preserve an authentic Trust transaction | `TestEngRem05TrustDurableDriftAndStorageFault` leaves a real writer-created, durably prearmed transaction using its existing store fault seam before publish begins. The subsequent harmless mismatch persists quarantine without changing the prepared transaction or other authority fields. Returning the expected document bytes does not clear the observed fence on recovery. |
| Honest durability uncertainty | The same Trust test injects a failed quarantine storage write. The error remains observable, stored transaction bytes remain unchanged, and the affected incarnation remains conservatively fenced in the running process. This case does **not** establish durable quarantine across restart after failed I/O. |
| Preserve authentic retirement evidence | `TestEngRem05ScopeDriftPreservesRetirement` uses the real fixture publication and scope removal path to establish a committed retirement. Recovery without verified continuity performs no settlement; the existing Root record and retained catalog image are unchanged. |

Unobserved external changes are not claimed to be detected. These controls neither replay nor replace the original ENG05a/ENG05b restoration witnesses. Those two witnesses and M1/M3 remain `NOT_RUN`; independent verification remains open. M2/M4 are behavioral mutation kills on the sealed preceding patch only. No protected guard was weakened in this continuation.