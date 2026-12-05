# Host Platform Owner approval — 2026-12-01

Source: the Owner's explicit instruction in this session (Host Platform HP-P0/HP-P1 implementation brief, 2026-12-01). It approves the design package imported verbatim at `docs/reports/host-platform-20261201/` (commit `404745b`); the package itself is not edited.

## Ruling

| Item | Ruling |
|---|---|
| HP-01 Host Platform scope and acceptance ownership | **A** |
| HP-02 Resource ownership and Desktop exit semantics | **A** |
| HP-03 First-version plugin execution trust | **A** |
| HP-04 Stable contract maintenance window | **A** |
| HP-05..HP-24 | The 20 architect recommendations are approved as recommended (all option A) |

Host Platform is formally a Core 2.0 development phase.

## Authorized now

- **HP-P0:** freeze HP-01..HP-24 and the Stable Host Contract v1 (catalog, DTOs and schema, ID/time/paging/revision semantics, error codes, capability discovery, event envelope, unknown-field/event/enum policy, authority sources, deprecation and version rules), with machine-readable schema and fixtures.
- **HP-P1:** `hostapi` contract, Host Facade, Embedded adapter and the compatibility baseline (HP-G01..G07, HP-G22/G23 contract baseline).
- Work on branch `feat/core-host-contract-v1` and push it.

## Not authorized

HP-P2..HP-P5; a daemon or production IPC service; runtime or Cognitive Core rewrites; a second plugin platform or third-party executable plugins; a Node backend; remote, mobile, relay or cross-device sync; Desktop production changes; unrelated historical fixes; a repeat RC3 independent review; merging main, tags, releases or product version changes.

## Acceptance

The implementation's target state is `HOST_CONTRACT_V1_READY_FOR_INDEPENDENT_REVIEW`. The implementer does not declare independent acceptance or completion of the Host Platform.
