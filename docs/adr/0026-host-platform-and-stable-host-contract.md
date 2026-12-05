# ADR-0026: Host Platform and the Stable Host Contract v1

- **Status:** Accepted (Owner, 2026-12-01). HP-P0 and HP-P1 are authorized; HP-P2..HP-P5 are not.
- **Baseline:** RC3 main `d0e631d4830ee82b2f1e91bc1367e8b1915928da`.
- **Authority:** [Owner approval record](governance/host-platform-owner-approval-2026-12-01.md): HP-01..HP-04 = A, the remaining 20 recommendations approved. Decisions: [frozen register](../reports/host-contract-v1-20261201/DESIGN_DECISION_REGISTER.frozen.json); research: [design package](../reports/host-platform-20261201/README.md) (imported verbatim).
- **Does not change:** ADR-0012, ADR-0021, ADR-0023, ADR-0024, ADR-0025, the frozen Recovery, security, permission and version decisions, the Cognitive Core goals, or the unified Core/Desktop product version.

## Context

Desktop calls `runtime` directly. Every Desktop panel therefore depends on Core's internal shapes, and no second host (a daemon, a CLI, a future remote client) can share them. Core needs one public contract that hosts program against, with the runtime staying the only authority.

## Decision

1. **Host Platform is a Core 2.0 phase** with its own acceptance (HP-01). It does not reopen RC3 findings.
2. **One contract, one facade** (HP-05). Package `hostapi` holds the Stable Host Contract v1: method catalog, DTOs, stable error codes, capability names, event envelope, limits and the `Transport` interface. It depends on the standard library only. Package `host` is the one Facade that maps the contract onto the existing Engine and RunSupervisor. Package `hostclient` is the client side: a typed client over any `Transport` and the event tracker.
3. **No second authority.** The Facade owns no session, run, job, Task State, event, approval, recovery or plugin state. Its only state is the process-scoped command-receipt table (commandId → run id committed by Start). Every authority check stays in Core; the Facade may refuse earlier (grants, scope, strict decoding), never widen.
4. **Authority comes from the server** (HP-13). A request cannot carry an actor, approval author, trust, lease, write permission, recovery grant or plugin permission. In HP-P1 the principal and grants are configured by the trusted embedding code. Capability status separates *supported*, *available* and *permitted*; showing a capability is not authority.
5. **Versions** (HP-04, HP-06). Host API `1.0` is versioned separately from the product. Within major 1, changes are additive and negotiated by the handshake. Clients ignore unknown response fields; servers refuse unknown request fields. Removing or changing the meaning of a field, code, method or capability needs a new major. Maintain the current and previous major; a security revocation refuses with a stable code.
6. **Unknowns** (HP-08). Enums are open: an unknown session status is not terminal, an unknown job state may be active, an unknown code follows its retry class (else `INTERNAL`'s). An unknown event type asks for a refresh; an event of a newer schema makes the client view read-only until rebuilt.
7. **Errors** (HP-09). Twenty-four stable codes, each with a fixed retry class (`never`, `same_command`, `after_refresh`, `after_reconcile`). Clients decide from code and retry class, never from message text; messages never carry provider bodies, DSNs, credentials or raw internal errors.
8. **Events** (HP-10, HP-11). Events are notifications, never authority. `durable` events come from Core's existing persistent event store and carry an opaque cursor bound to workspace and session; `live` events carry none. A client subscribes first, then reads history after its last *applied* cursor; gaps are explicit stream items; an expired cursor is `CURSOR_EXPIRED` and a rebuild from authoritative reads. No run snapshot is presented as an atomic full snapshot. Revisions are opaque, for equality and CAS only.
9. **Commands and unknown outcomes** (HP-12). `execution.start` is idempotent by `(commandNamespace, commandId)`: at most one run per command; the same id with another request is `IDEMPOTENCY_CONFLICT`. A receipt separates `phase`, `outcome` and `dispositionRef`; an `outcome_unknown` is never rewritten to success. In HP-P1 receipts are process-scoped (`durability: "process"`): commands of another server instance or a retired namespace are `RECONCILIATION_REQUIRED` and are never executed again. Durable receipts are HP-P2.
10. **Transport** (HP-07). HP-P1 ships the Embedded transport only. The local daemon transport (HTTP/1.1 over a Unix domain socket or protected named pipe, no TCP fallback) reuses the same catalog and DTOs in HP-P2.
11. **Embedded is not a daemon** (HP-02, HP-24). A run started through Embedded lives in the host process and ends with the host's supervisor, as a direct `RunSupervisor.Start` does. `daemon.detach.v1` is unsupported. Trusted Go embedding remains supported after Desktop migrates; only the product's dual path is retired (HP-P5).
12. **Unimplemented capabilities are reported, not faked.** Durable receipts, daemon detach, native-child recovery through the host, Task State edits, CAS file writes, PTY, LSP, DAP, plugin management and declarative contributions, configuration and cognition are listed as unsupported with the phase that brings them.
13. **Compatibility gates** (HP-22, HP-23). Core owns the contract, its generated schema (`hostapi/schema/host-api-v1.json`) and the append-only wire fixtures (`hostapi/testdata/v1`). Desktop owns UI behaviour acceptance. HP-P1 implements gates HP-G01..G07 and the HP-G22/G23 baselines; the full acceptance is one run on the frozen final candidate.

## Consequences

- Desktop can migrate through one adapter onto `hostclient` and keep compiling when Core moves behind a daemon.
- A contract change shows up as a schema diff and, if breaking, as a fixture that no longer decodes.
- Until HP-P2, a host restart loses receipts; clients reconcile from session and run state, which is the authority anyway.
- Core gained three narrow hooks for the Facade: `Engine.RunIdentity`, `RunSupervisor.StartRun/CancelRun/ActiveRun` and `toolset.ErrPathEscape`. No runtime behaviour changed.
