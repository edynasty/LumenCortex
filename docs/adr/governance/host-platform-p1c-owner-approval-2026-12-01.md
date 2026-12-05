# ADR-0026 supplement: HP-P1C authorization

**Accepted** by the overall planner and authorized by the Owner's implementation order. Applies to `feat/core-host-contract-v1` after `e1b169e7ae6d69a9bf35dd12bd0d85ff516b581c`, with RC3 `d0e631d4830ee82b2f1e91bc1367e8b1915928da` unchanged. It supplements, not replaces, [ADR-0026](../0026-host-platform-and-stable-host-contract.md) and the [initial approval](host-platform-owner-approval-2026-12-01.md).

- **HB-S01..08**: all A accepted; authoritative [decision delta](../../reports/host-contract-p1c-20261201/DESIGN_DECISION_REGISTER.accepted.json). Implement [C1–C5](../../reports/host-contract-p1c-20261201/HP_P1C_IMPLEMENTATION_SCOPE.md), HP1-F01..F11. HP-P1 candidate is `REVISE_REQUIRED`; this decision does not grant independent PASS.
- **HP-P2 HOLD**; independent acceptance of HP-P1C and new explicit authorization are required. P3–P5 directions remain frozen. Core and Desktop retain a unified product version. Host API 1.1 is not a release, product version change, or Desktop production mandate.
- The archived [Desktop analysis](../../reports/host-desktop-baseline-20261201/README.md) and original v1.0 schema, 25 methods, 46 fixtures, client fixture, evidence and baseline positions remain historical inputs. This approval supersedes the historical proposal labels without rewriting those files.

## Compatibility amendment before release

Distribution inventory: no advertised remote tag or GitHub release for the Host candidate was found; no local Core tag contains `65ad445`. The inspected Desktop main (`4a6c2f3`) pins Core `v0.1.4` and does not import Host packages; the pinned Desktop baseline `5721539` still uses direct runtime. Current in-repository consumers are the Embedded Go compatibility fixtures and client. A publicly reachable development branch is not proof that no external Go consumer exists; the three amendments below apply to the pre-release interface, and no broad breaking change is approved.

| v1.0 behavior | Authorized correction |
|---|---|
| A missing Run ID could select the session's latest Run and descendants | `execution.cancel` rejects unbound requests with `INVALID_ARGUMENT`; an exact stale target never falls back to a new Run. Explicit subtree intent is a separate v1.1 capability. |
| The Go decoder accepted ambiguous objects | Enforce canonical keys, uniqueness, type/required/null semantics, bounded size and exactly one object. Invalid input returns a stable refusal without echoing bodies. Valid 1.0 fixtures are retained. |
| Legacy raw messages, task state and event payloads | Remain the compatibility surface of the trusted in-process `Embedded` adapter only. New typed APIs are separately capability-gated; future Daemon must not expose legacy raw methods automatically. |

This is not a release authorization. Report any concrete distributed client conflict without preserving an unsafe fallback or changing unrelated behavior.
