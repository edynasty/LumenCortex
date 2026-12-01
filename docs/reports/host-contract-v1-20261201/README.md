# Host Platform HP-P0 / HP-P1 — Stable Host Contract v1

**State: `HOST_CONTRACT_V1_READY_FOR_INDEPENDENT_REVIEW`.** Implemented and self-verified by the implementer. Not independently reviewed. This is not acceptance of the Host Platform; HP-P2..HP-P5 are not authorized and not started.

| Item | Value |
|---|---|
| Baseline | RC3 main `d0e631d4830ee82b2f1e91bc1367e8b1915928da` |
| Branch | `feat/core-host-contract-v1` → `origin/feat/core-host-contract-v1` |
| Code under review | `d0e631d..6a826de1c11eda2f292ee59e2ae3a47f0b4358c5` (tree `cdfd4574615f8a5f3e4e0475b56960bd5e1b6a03`) |
| Commits | `404745b` design import (verbatim) · `65ad445` hostapi + hostclient · `6a826de` host + Core hooks · docs/evidence commit (no Go change) |

## Read in this order

1. [ADR-0026](../../adr/0026-host-platform-and-stable-host-contract.md) and the [Owner approval](../../adr/governance/host-platform-owner-approval-2026-12-01.md)
2. [Frozen decision register](DESIGN_DECISION_REGISTER.frozen.json) (HP-01..HP-24, all FROZEN, option A, with phase and post-HP-P1 state) and the [frontier](DESIGN_FRONTIER.json)
3. [Contract freeze](HOST_CONTRACT_V1_FREEZE.md) — catalog, IDs/time/paging/revision, errors, discovery, events, unknowns, versions, limits
4. [Implementation](HOST_CONTRACT_V1_IMPLEMENTATION.md) — packages, Facade → Core mapping, Core hooks, status by area
5. [Compatibility results](HOST_CONTRACT_V1_COMPATIBILITY_RESULTS.md) — gate runs, HP-G mapping, red checks, not covered
6. [Desktop integration handoff](DESKTOP_INTEGRATION_HANDOFF.md)
7. Machine-readable: `hostapi/schema/host-api-v1.json`, `hostapi/testdata/v1/*.json`; raw gate logs in [evidence/](evidence/); hashes in [SHA256SUMS](SHA256SUMS) (paths relative to the Core repository root: `shasum -a 256 -c docs/reports/host-contract-v1-20261201/SHA256SUMS`)

The research package at [../host-platform-20261201/](../host-platform-20261201/README.md) is kept byte-for-byte as imported; its "PROPOSED" and pending words are historical. Current state is the frozen register and frontier in this directory.

## For the independent reviewer

Review `d0e631d..6a826de` (Go) plus the contract artifacts. Points where the implementer made a judgement call:

- `session.messages` `before = 0` mapped to Core's newest page (Core uses a negative bound); see the implementation record.
- Receipts are process-scoped; a duplicate after restart is `RECONCILIATION_REQUIRED`, never a re-execution.
- `nil` grants mean "every supported capability" for the trusted in-process host; an empty slice grants only the handshake.
- `session.create`, `session.delete` and `checks.approve` are not idempotent and carry no commandId in v1.
- Capabilities outside HP-P1 are listed as unsupported rather than omitted.
