# Independent incremental review — 2027-01-02 09:30 UTC+08 cycle (Desktop D08)

**Disposition: D08 INDEPENDENT_SOURCE_ACCEPTED_WITH_AUTHOR_TEST_EVIDENCE.** No blocker in the exact two-file ordinary UI patch. This is not blanket acceptance of ADR-0030, native Desktop, Core, or release readiness.

Reviewer: Core audit worker (astra_continuous_core), non-author of D08. Requested Astra 6.2 Ultra routing; effective model/effort telemetry unavailable, not claimed independently verified. Evidence review only, no test replay or production edit.

## Exact identity

Actual Mac repository root: `<WORKSPACE_ROOT>`. At 09:39–09:40 local time main HEAD 6177458169b07dc55be7100ec43f0edeaffd57a4, tree eaa90e3b4975d29e80c20516662749b6f18ecb62. Local tracking reference aligned. Other-author document edits appeared during review and are preserved. This decision applies only to the scoped diff below.

| Artifact | SHA-256 |
|---|---|
| docs/reviews/desktop/desktop-astra-20270102-0930.md | e751c703cad814c6291737e24f62b1997cfa9a9931fd152684d7495abf4b0fe8 |
| desktop/frontend/src/components/muse/Publications.tsx, HEAD | dae7eaca6345d36ee5721d8ebe386433f1c34e9bda3e71b32b6a1719a9264ff4 |
| desktop/frontend/src/components/muse/Publications.tsx, candidate | ecdc7d47d0f4240e2fe911c3b8da33de9453ab51a26fd86e9b96c6f0c817ca1e |
| desktop/frontend/src/components/muse/Delivery.test.tsx, HEAD | d84ea00ecd14c6fe8f94f3943bcc18cfb7b980453cd262f1c1a72cc32cb67988 |
| desktop/frontend/src/components/muse/Delivery.test.tsx, candidate | 32749c7213f1ba6b4bd467d4bbe572c882286b770973e4fa4ebcb6f6aa9810fd |
| git diff HEAD -- Publications.tsx Delivery.test.tsx (full repo-relative paths) | c6614702a5343a11795fb41cb867217aab311c15a0e984133d06e754a06bb8b4 |

All values independently calculated on the Mac; match the author record. Source delta: Publications +3/-1, Delivery.test +39/-0; no original assertions removed.

## Independent source review

1. Reproduce logically without execution: HEAD Publications.tsx:225–256 previously calls select(trimmed ID) on submit. Consecutive identical strings are equal React state; RecordView key remains the same; DispatchGet, DispatchWorkOrderV2 and DispatchEvidenceV2 at 147–154 have no polling argument. A second inspection is not itself a fresh read. Existing focus/header refresh is separate.
2. Fixed Publications.tsx:240–245 uses the same trimmed input (CandidateFields.tsx:22); equal ID calls existing controller reload, different ID calls original select. This mirrors VerifiedOrders.tsx:181–187. No new polling/index, no write action, no extra result authority. Manual RecordView at 257–258 has no row, so it does not mount publication Decision or CheckoutApply (211–219).
3. useMuse.ts:65–85: reload only increments read revision. Query hook 140–161, 173–198 builds the existing operation/body/generation read key and revision-dependent effect; each reload cleans up the previous effect (active=false, timer cleared), so superseded async responses cannot update the new effect; changed generation/body key rejects old state, and same-key current data is marked refreshing/invalidated until fresh response. Read errors overwrite previous data with error, trigger existing connection refresh on connection changed/permission denied or catch; no fallback to write. No new cancellation, permission, result interpretation, or bridge contract change. Existing row actions elsewhere use the same stale/refreshing guards; their semantics are unchanged.
4. Test Delivery.test.tsx:337–374 genuinely changes synthetic availability: list returns no merges, first DispatchGet running/no resultId, so proof read is not enabled. After waiting for the mounted field and first visible branch/unsealed state, assert one job read and no differences. Same form/ID again after completed flag returns fixture DispatchGet succeeded/resultId (delivery-fixture.ts:181–184), matching order and evidence certificate (185–221). RecordView:152–159 preserves identity/digest/base matching; Differences:15–41 and candidate stage display new proof content. The assertions observe a second DispatchGet, visible differences and the synthetic b...b subject, no commandId, confirmation or apply. No original case or existing assertion weakened. This is synthetic UI behavior, not a real certificate or independent Core result.

## Verification boundary

Author report (exact source above) records: initial harness mount failure excluded; one corrected baseline focused observation failed waiting for new proof, 1 failed / 13 filtered, exit 1; fixed focused cases 2 passed / 12 filtered, exit 0, with React async act warning. TypeScript noEmit/incremental false exit 0; Vite isolated temporary output build exit 0, chunk-size advisory, exact temporary output reportedly removed. No independent test rerun was requested. I independently inspected the source diff and actual assertions against the exact hashes, not a separate raw terminal event stream: author commands/results/cleanup are author-reported evidence, not claimed personally observed or executed by reviewer. No full UI suite, live Wails, daemon, deployment, CI, security qualification, release, or cross-platform runtime acceptance claimed.

**P0/P1 blockers: none identified in D08.** No additional corrective patch required for this scope; existing act warning is nonblocking. Preserve all original project evidence and other-author work. No staging, Git mutation, product source edits, toolchain installation, or execution during this non-author review.

> Archival sanitization note (2027-01-02): During archival into `docs/reviews/desktop/`, the local workstation path on line 9 was redacted to `<WORKSPACE_ROOT>` and both reports were relocated verbatim from `docs/reviews/` into `docs/reviews/desktop/`. The author report `desktop-astra-20270102-0930.md` was moved without modification (SHA-256 `e751c703cad814c6291737e24f62b1997cfa9a9931fd152684d7495abf4b0fe8` unchanged).
