# HP-P1C implementation

Engineering candidate for HP-P1C; not independently accepted. Branch `feat/core-host-contract-v1`; base `e1b169e7ae6d69a9bf35dd12bd0d85ff516b581c`, RC3 `d0e631d4830ee82b2f1e91bc1367e8b1915928da`. The commit containing this report fixes the source snapshot; the workspace evidence receipt records that commit/tree and hosted results. No Desktop production change or HP-P2 authorization.

The immutable baseline is the original Git commit and original evidence. The IPC stdout archive is restored byte-for-byte from the existing source, not rerun. Desktop diagnostic failures are preserved as diagnostic failures, not reclassified as acceptance.

## Implementation

- C1: durable Core Start admission retains the request's cancellation and grant until the commit boundary; the supervisor owns the admitted Run thereafter. Process receipts retain the original Run ID/epoch and its captured settlement across successors and deletion. Stop targets an exact observed Run; subtree Stop requires explicit targets from the same supervisor. Strict JSON checking and capability negotiation reject unsupported constraints without fallback.
- C2: typed `execution.startIntent` returns effective admission bounds and intersects requested limits, grant/profile, workspace policy and existing Core limits. Request/usage ceilings retain existing admission semantics rather than promising a final billing cap.
- C3: project check-set approval, session result acceptance and human workflow gate approval are separate mutations. Core owns the tool-policy writer; the Desktop policy file is evidence and a deny-only input until authorized migration.
- C4: bounded typed messages, TaskMark/result views, scoped history and event detail use existing Core stores. Task queries do not ACK or dispose. Active inventory is same-supervisor observation, not authority over foreign Runs. Delayed stop publication carries its original Run identity.
- C5: 25 historical methods, v1.0 schema, 46 wire fixtures and frozen client source are retained. Host API 1.1 adds 18 methods; see the [schema](../../../hostapi/schema/host-api-v1.1.json). The [authorization](../../adr/governance/host-platform-p1c-owner-approval-2026-12-01.md) records the three pre-release behavior corrections.

## Evidence boundaries

Workspace evidence: `bench/evidence/host-contract-v1-p1c-20261201/` (outside Core Git). It records native macOS Build/Vet, full tests of the three Host packages under Race, targeted affected Core Race, original F01/F02 failing probes, per-Finding evidence and hosted status. New API cases without equivalent baseline entry points are not represented as executed RED. Real Desktop Adapter validation is `NOT_RUN` here; the inherited Desktop diagnostic is not adapter acceptance. HP-P2 remains HOLD; no release, daemon, paid model, benchmark, or repeat of RC3 L4 was performed.