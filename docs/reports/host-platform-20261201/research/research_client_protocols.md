# Source research: T3 Code, OpenCode, and Codex

Research date: 2026-12-01. Status: source inspection, not executable validation. This is an input to the LC architecture decision package, not an implementation authorization or a claim that LC already provides these features.

## 1. Scope and provenance

All three repositories were inspected through sparse Git checkouts in disposable ChatGPT scratch storage. `git rev-parse HEAD` was checked after checkout. No LC repository, user worktree, production dependency, provider endpoint, or application state was modified. No upstream build or test suite was run. The records below describe actual merged source at these revisions, not an assertion that every feature is in a released stable product.

| Project | Repository | Full revision | Branch inspected |
|---|---|---|---|
| T3 Code | https://github.com/pingdotgg/t3code | `772e3d4d694ca689c8e7e4f089358177ad4ea167` | main |
| OpenCode | https://github.com/anomalyco/opencode | `484289a4e84d69af90658066b3b920017a752486` | dev |
| Codex | https://github.com/openai/codex | `092fc09d9a5cfa67a512b4af673cc0ba7dc4402a` | main |

The findings are deliberately revision-specific. In particular, present OpenCode has separate `core`, `server`, `protocol`, `client`, `plugin`, and Rust `process-daemon` packages. Present Codex has a managed app-server daemon. Historical descriptions of a purely CLI-local Codex or the older OpenCode `packages/opencode/src/server` layout would be misleading for this research.

GitHub API branch lookups and local `git ls-remote` agreed with these revisions. Web search identified the repositories but could not render pinned source pages in this environment; direct Git source reads supplied the implementation evidence. Immutable blob URLs below allow a reviewer to retrieve exactly the inspected files. Do not cite the failed web-render responses as evidence.

## 2. T3 Code

### 2.1 Process boundary and actual lifetime

T3 separates its web-facing contracts from server orchestration and provider integrations. `packages/contracts/src/rpc.ts` builds typed Effect RPC groups; `apps/server/src/ws.ts` installs them on a WebSocket endpoint. The Electron Desktop has an explicit backend pool and backend process manager. This is a genuine client/server boundary, but its embedded desktop backend lifetime is not the same as LC's proposed independent user daemon.

`DesktopBackendPool.layer` places backend instance scopes under the pool. `DesktopBackendManager` registers `stop()` as a scope finalizer and supplies termination grace handling. Its recovery code records native process identities, validates protected recovery files, and handles launcher/backend leftovers. This provides useful process hygiene, but does not prove that closing or crashing Desktop leaves every provider session running. LC must give its daemon an independently defined owner and lifetime instead of copying this Desktop scope ownership. [T3-04, T3-05]

The server already has a separate orchestration model and a provider recovery service. `ProviderRuntimeRecoveryService` distinguishes startup/shutdown reconciliation, terminalized runs, stopped sessions, closed requests, retired effects, and requeued effects. It explicitly accounts for process-bound background command/tool/subagent work. That is valuable evidence for exposing recovery outcomes, rather than pretending persisted conversation history is a saved operating-system process. It remains T3's recovery policy, not proof of LC recovery semantics. [T3-06]

### 2.2 Contract, compatibility, and authorization

T3's public schemas live outside the server implementation. The RPC group associates each method with typed input, success, and error schemas. This is the useful pattern for LC: stable schemas at the boundary and implementation-specific mappings behind them. LC need not adopt Effect or TypeScript for its Go host API. [T3-01]

T3 has an explicit orchestration protocol version, currently `2`. The `/ws` route checks the query protocol before accepting the RPC connection and returns HTTP 426 with a machine-readable incompatibility code when mismatched. This is a concrete compatibility gate, not an unrestricted promise of arbitrary historical client compatibility. Its code also contains opt-ins protecting older clients from new event variants, and a bounded compatibility snapshot path for pre-pagination clients. A shared source package alone clearly does not eliminate compatibility work. [T3-02, T3-03]

`RpcAuthorization.ts` maps RPC methods to scope requirements and performs further checks for operations whose payload determines authority. Read, operate, terminal, filesystem, provider-management, and settings capabilities are distinguished. This is stronger evidence than a manifest listing permissions: enforcement is on the server dispatch path. LC should map its existing Core grants and fences into this boundary, not authorize an operation merely because a Desktop button was visible. [T3-07]

T3's current environment authentication and remote pairing have broader scope than LC's local-only requirement. They are not a reason to introduce relay infrastructure, remote accounts, or an Internet listener into LC. The reusable idea is that a connection's authenticated principal and its method/payload authorization are separate checks.

### 2.3 State synchronization, replay, and backpressure

The strongest relevant T3 implementation is its orchestration subscription path. A thread subscription can produce a snapshot and then a live stream or replay retained events after a sequence number. The server subscribes before reading persisted events, takes a high-water boundary, deduplicates overlap, and avoids losing events published during snapshot/replay construction. When a requested cursor is ahead of the current high-water, before a pruning boundary, or too expensive to replay, it returns a new bounded snapshot. Unknown persisted rows left by downgrade are not interpreted as valid new domain behavior. [T3-02]

`EventStoreV2` delegates to the existing persisted application event store and exposes ordered reads, latest sequence, command-id reads, and publication of committed events. `OrchestrationCommandReceiptRepository` persists accepted/rejected command receipts with aggregate identity and result sequence. These are separate mechanisms: event replay reconstructs observation; command receipts handle repeated command admission. Neither alone supplies exactly-once external effects. [T3-08, T3-09]

`LiveStreamBudget` limits retained live data by both item count and serialized bytes: 1,000 items and 8 MiB in this revision. Its accounting includes data that has been dequeued but not acknowledged by the RPC transport. Overflow fails the stream with instructions to resume from the last received sequence. The replay/live helper bounds live data while an older replay is being consumed. This is a particularly useful LC test target: a slow client must not stall execution or consume unbounded daemon memory. [T3-10]

T3 also has other event channels with weaker guarantees. `eventStreamResponse.ts` is an SSE helper with heartbeats and can drop an event that cannot be encoded; its presence must not be confused with the durable orchestration subscription guarantee. LC should label durable state transitions, replaceable progress updates, and byte streams separately. [T3-11]

### 2.4 Plugins and fit for LC

The inspected T3 contract and server paths demonstrate provider adapters, MCP-facing features, external session import, and application-specific integrations. This inspection did not establish a general, stable third-party manifest/contribution platform comparable to LC ADR-0012. That absence of evidence should be recorded rather than inventing T3 manifest permission tiers.

**Adopt for LC:** public contract package separated from execution internals; explicit incompatibility refusal; stable command identifiers; snapshot plus durable cursor recovery; bounded ACK-aware streaming; server-side scope enforcement; truthful recovery classification.

**Do not copy:** the TypeScript/Effect business backend, T3's orchestration/cognitive model, its remote/relay infrastructure, or Desktop-owned backend shutdown policy. These either conflict with Owner requirements or require different LC lifecycle decisions.

**Tradeoff:** T3's rich projection and replay machinery handles real synchronization races but is complex. LC should reuse its existing stores and projections and add only the host-facing cursor/snapshot boundary it lacks, rather than building a second event-sourced runtime.

## 3. OpenCode

### 3.1 API implementation and service separation

At the pinned revision, `packages/protocol/src/client.ts` derives a client API from the protocol definitions, while `packages/server/src/api.ts` supplies server location middleware. The generated client packages and declared errors are separate from the Core implementation. The error schema includes distinct unauthorized, forbidden, busy/conflict, unavailable, missing-resource, cursor, and permission states. This directly supports LC's need for a stable, typed error vocabulary instead of parsing arbitrary Core error strings. [OC-01, OC-02]

`AppOptions`, `HttpListenerOptions`, and `EmbeddedRoutesOptions` distinguish the application service graph from its network listener. Embedded routes are explicitly the embedder's authentication responsibility; the listener can add credentials and origin controls. This is a close precedent for one LC Host facade with an embedded adapter and a daemon transport adapter, both using the same Engine. There is no need to duplicate the Runtime just to change hosting. [OC-03]

The current HTTP process defaults to loopback and supports configurable binding. Its authorization code accepts a configured password or a signed session derived from that password; credential rotation invalidates those sessions. Some embedding paths permit unauthenticated operation by design. LC should not copy this as its default security contract: Owner has specifically required local authenticated IPC without a public listener. [OC-04]

Version discovery includes exact or caller-supplied version matching. Client code also tracks deprecated paths. This is evidence of active compatibility mechanisms, not a promise that OpenCode dev offers a multi-major, durable backward-compatibility policy suitable for LC without additional governance. [OC-05]

### 3.2 Event feed: intentionally volatile

The event route is SSE at `/api/event`, with an initial `server.connected` event containing a stream identifier and regular heartbeats. Its schema is built from public event definitions and allows plugin `rpc.*` events. The source explicitly classifies the route as an experimental volatile event stream: disconnect loses intervening events and a slow consumer can overflow. This is an important negative result. SSE plus an SDK is not equivalent to persistent event replay. [OC-06]

`EventFeed.make` gives each subscriber a bounded queue with capacity 4,096. When full, it fails that subscriber instead of silently claiming a complete stream. Native public-event encoding failure fails the feed; extension event encoding failure is logged and drops the extension event. `SharedEvents.make` shares one transport among consumers, preserves the connected marker for filtered consumers, and has its own bounded subscriber buffers. Reconnection is therefore a point to resynchronize application state, not an invitation to reuse a nonexistent durable cursor. [OC-07, OC-08]

For LC, this distinction is central. Transient progress and diagnostics can be best effort; authoritative Session/Run/Job/Task status and permission requests need a snapshot/replay/resync contract backed by LC persistence. Do not transplant OpenCode's volatile event contract as the sole truth channel for the new daemon.

### 3.3 PTY/process daemon: ownership is not universal persistence

OpenCode also has a separate Rust `process-daemon`. It uses a framed protocol with a major integer version (`9` at this revision), additive feature discovery, an 8 MiB maximum frame, token-bearing request envelopes, process handles, PTY input/resize, controller/observer attachments, replay offsets, and explicit termination. This service is narrower than the application server: it manages processes and terminals, not a second Agent Core. [OC-09]

The ownership state machine has `Starting`, `Owned`, `Waiting`, and `Stopped` states. Initial acquisition is bounded; an explicit handoff ticket permits a successor owner within 120 seconds and increments a generation that fences the old owner. Ordinary owner disconnect without a handoff moves to stopped. This is an actual implemented handoff protocol, but it does not promise that arbitrary server crashes preserve every PTY indefinitely. [OC-10]

The Unix implementation creates private directories and a 0600 socket, holds an exclusive service lock, records a random token and protocol version, and guards cleanup with socket device/inode identity so it does not unlink a successor's socket. Windows uses protected current-user DACL validation. These are concrete patterns for LC singleton and endpoint ownership. They still identify a user/security context, not every approved application under the same user. A secret file readable by that user cannot, alone, distinguish all trusted and untrusted same-user clients. [OC-11, OC-12]

LC should reuse its existing Job management first. A separate process-survival daemon is an additional architectural decision with an ownership/handoff burden, not a mandatory consequence of introducing `lc daemon`. If LC's first version only guarantees Agent continuation while the daemon lives, it should say so and classify lost process outcomes on daemon crash.

### 3.4 Plugin cooperation and real trust boundary

OpenCode resolves separate server, TUI, RPC, and GUI entrypoints from a package or local directory. GUI is explicitly named `gui-experimental`; the inspected source has real loader, activation, and cleanup behavior, not only a proposal document. GUI setup can contribute window behavior and an optional main-process part under the same plugin identity. This closely matches the requested integration extension concept: one plugin identity with different host-specific parts. [OC-13, OC-14]

The server plugin context exposes domain APIs, permission requests, events, tools, MCP, integration, worktree, and namespaced storage. `PluginHost.storage` prefixes data by plugin identity. The loader applies managed `plugin.use` policy before module loading, tracks revisions, supports local sources, and rebuilds activations through scopes. These are useful lifecycle and logical isolation patterns. [OC-15, OC-16]

However, server plugins are loaded as executable modules into the host runtime, and the GUI mechanism evaluates its bundles in the relevant host. Context restriction and cleanup scopes do not amount to an OS security sandbox. A malicious in-process module cannot be assumed confined just because its documented context is narrow. LC should preserve its existing manifest and registry and explicitly distinguish trusted built-ins/in-process code from out-of-process or isolated-UI third parties. [OC-13, OC-15]

**Adopt for LC:** one canonical protocol powering clients and server; separate host graph and listener; shared plugin identity with host-specific entrypoints; lifecycle-bound cleanup; plugin storage namespace; explicit volatile-vs-durable event semantics; process owner generation fencing.

**Do not copy:** a Node/Effect business backend, default optional authentication, an experimental GUI API as a stable LC promise, or a blanket claim of sandboxing from module context. Process protocol version `9` is an internal service protocol and not an LC version recommendation.

## 4. Codex App Server and Managed Daemon

### 4.1 A real reusable runtime host

The Rust app server owns request dispatch, connections, thread management, notifications, and shutdown. Its public protocol crate declares request/response and notification types and emits JSON Schema and TypeScript definitions. A client does not need direct access to the Agent loop's Rust objects. An in-process hosting path also exists, which reinforces the useful separation between contract and transport. [CX-01, CX-02]

The inspected source supports stdio, WebSocket, and local socket transports. The local socket path upgrades to WebSocket framing. Unix setup validates endpoint ownership and parent permissions, creates a private socket, uses startup locks, and guards rendezvous cleanup; it is not merely opening a predictable path in `/tmp`. Managed-daemon startup has serialized operation locks and feature configuration handling. These are direct implementation precedents for a local Go host even though LC need not use Rust or support all of Codex's transports. [CX-03, CX-04]

`daemon_auto_start` is marked stable and enabled by default in this revision's feature registry. By contrast, WebSocket compression is marked under development and disabled by default. Claims should preserve these distinctions. The existence of source on main alone does not establish a release compatibility guarantee. [CX-05]

### 4.2 Initialization, errors, and independent capabilities

The connection must initialize before ordinary requests are dispatched. `InitializeParams` carries client identity and optional capabilities, including experimental API opt-in and notification-method opt-outs. The dispatcher rejects uninitialized requests and gates experimental APIs; outgoing filtering strips experimental fields for clients that did not opt in. A legacy capability is retained with a documented replacement. This is evidence for intentional schema evolution and scoped capability negotiation. It is not the same as a generic numeric min/max wire negotiation handshake; LC must define its own version policy. [CX-06, CX-07]

The JSON-RPC error layer separates protocol errors from machine-readable additional reasons such as server draining. The server stops accepting new turns during a drain and instructs clients to reconnect. LC should similarly separate a rejected request from an accepted durable execution whose reply was lost. Transport failure must not lead to automatic resubmission of a side-effecting command with a new identity. [CX-08]

### 4.3 Connections, approvals, and resources have different lifetimes

`ThreadRequestProcessor.connection_closed` removes connection subscriptions and stale bookkeeping; it does not terminate every live thread. In contrast, `command_exec.connection_closed` finds client-owned command sessions and sends termination. The code thus supplies a concrete example of why “disconnect behavior” cannot be one global boolean for all resources. A daemon-owned Agent, a client-owned temporary execution, and a terminal attachment require distinct contracts. [CX-09, CX-10]

Pending server requests can be replayed to a connection. Human-required approval requests are only replayed to connections that declared the appropriate capability, and callbacks retain the eligible recipients. Replay serializes delivery and tracks completion receipts so a bounded connection queue is not flooded. This is useful for LC's reconnecting permission UI, but it should not be generalized into a durable event log: replaying still-pending approval requests in memory is not equivalent to replaying every past notification after a daemon crash. [CX-11]

`transport.rs` disconnects a slow connection when its bounded output queue fills; optional search progress can be skipped to preserve capacity for the required response. Other connections and the runtime are not required to wait indefinitely for that client. LC should similarly distinguish discardable progress from authoritative transitions and make overflow observable. [CX-12]

### 4.4 Restart and recovery are cold resume, not live process restoration

The app-server shutdown state rejects new turn admission, drains active work, and supports a further force signal. Its managed-daemon recovery snapshot selects successfully persisted, non-ephemeral root threads; it does not simply mark all in-memory objects recoverable. Snapshot writing, consumption, and removal are explicit. Startup consumes the handoff before serving requests and restores threads in the background through the normal resume path. [CX-13, CX-14]

This is a particularly important precedent for LC: the code calls ordinary cold-resume semantics. It is not a system process checkpoint and does not claim that all tool processes, sockets, external effects, or debuggers resume exactly where they were. A snapshot created during a controlled shutdown also cannot be assumed present after an arbitrary power cut. LC must retain ADR-0025's approved safety and recovery budgets and report uncertain outcomes instead of inventing completion.

### 4.5 Plugins: manifests, authority-bound resources, and experimental helper ABI

Codex's plugin manifest groups skills, MCP servers, apps, and hooks with optional model/UI presentation metadata. The generic resource representation is converted from host paths to authority-bound resource locators before exposing it to consumers. That is a useful pattern for LC plugin resources: public identifiers should not become arbitrary filesystem authority. [CX-15]

A separate plugin-host helper implementation owns a subprocess group, clears inherited environment, bounds diagnostics, performs a readiness handshake, and cleans up children. Its protocol explicitly describes itself as an experimental ABI, sets source/result/in-flight limits, and rejects unknown fields. This is a real implementation of isolation mechanics but neither a general stable workbench contribution API nor proof of a complete OS sandbox. Its strict parsing is reasonable for a lockstep private helper ABI; LC's long-lived public host protocol requires a different, additive-field policy. [CX-16, CX-17]

**Adopt for LC:** public protocol types outside internal runtime, initialization gates, capability-scoped experimental surfaces, client-vs-runtime ownership, explicit draining, bounded connection queues, normal recovery path reuse, protected socket lifecycle, host-owned approval authority, and resource locators.

**Do not copy:** provider-specific thread semantics, the entire managed update/cloud stack, default support for every transport, or claims of hot process resurrection. LC should keep its Cognitive/Memory/Task semantics and use this as infrastructure evidence only.

## 5. Implications for LC decisions

1. **Contract stability is a behavioral promise.** All three codebases show that typed DTOs and generated clients are useful, but additional compatibility, event, lifecycle, and authorization rules are still necessary. LC's current runtime types should not all become irrevocable wire types.
2. **Daemon lifetime needs an explicit owner.** T3's Desktop-owned backend and OpenCode's process owner rules are counterexamples to equating separate process with independent lifetime. LC's daemon must own accepted execution after the Desktop disconnects.
3. **Do not merge replay categories.** T3 durable orchestration replay, OpenCode volatile SSE, Codex pending request replay, and terminal byte replay solve different problems. LC should name these categories and test each one.
4. **Transport and protocol are different layers.** UDS is a local transport; HTTP, WebSocket, JSON-RPC, gRPC, and Connect make other framing/schema/streaming choices. Comparing them as interchangeable single choices hides the design. LC can select one application protocol over platform-specific local transport adapters without maintaining multiple Runtime implementations.
5. **A scope list is not a sandbox.** Server dispatch authorization, current-user socket protection, plugin context APIs, and OS process isolation each stop different threats. LC must describe the remaining same-user and trusted-plugin threats explicitly.
6. **Adopt narrow infrastructure, preserve LC semantics.** The most reusable pieces are facade/DTO separation, admission receipts, snapshot cursor recovery, bounded subscriptions, authority-preserving reconnect, and lifecycle tests. None requires replacing LC's Cognitive Core, Session Store, Task System, Plugin Registry, or Recovery Contract.

## 6. Immutable source index

Each URL is pinned to the inspected revision. Key symbols are supplied so evidence does not depend on moving line numbers.

### T3 Code sources

| ID | File and key symbols | Immutable source |
|---|---|---|
| T3-01 | `packages/contracts/src/rpc.ts`: `WsRpcGroup`, `Rpc.make` declarations | [source](https://github.com/pingdotgg/t3code/blob/772e3d4d694ca689c8e7e4f089358177ad4ea167/packages/contracts/src/rpc.ts) |
| T3-02 | `apps/server/src/ws.ts`: thread subscriptions, `snapshotThenLive`, `hasCompatibleOrchestrationProtocol`, RPC layer | [source](https://github.com/pingdotgg/t3code/blob/772e3d4d694ca689c8e7e4f089358177ad4ea167/apps/server/src/ws.ts) |
| T3-03 | `packages/contracts/src/environment.ts`: `ORCHESTRATION_PROTOCOL_VERSION` | [source](https://github.com/pingdotgg/t3code/blob/772e3d4d694ca689c8e7e4f089358177ad4ea167/packages/contracts/src/environment.ts) |
| T3-04 | `DesktopBackendPool.ts`, `DesktopBackendManager.ts`: pool scope, `stop`, finalizer | [pool](https://github.com/pingdotgg/t3code/blob/772e3d4d694ca689c8e7e4f089358177ad4ea167/apps/desktop/src/backend/DesktopBackendPool.ts), [manager](https://github.com/pingdotgg/t3code/blob/772e3d4d694ca689c8e7e4f089358177ad4ea167/apps/desktop/src/backend/DesktopBackendManager.ts) |
| T3-05 | `DesktopBackendRecovery.ts`: `RecoveryRecord`, `readRecord`, process identity | [source](https://github.com/pingdotgg/t3code/blob/772e3d4d694ca689c8e7e4f089358177ad4ea167/apps/desktop/src/backend/DesktopBackendRecovery.ts) |
| T3-06 | `ProviderRuntimeRecoveryService.ts`: `reconcile`, `prepareForShutdown`, `recover` | [source](https://github.com/pingdotgg/t3code/blob/772e3d4d694ca689c8e7e4f089358177ad4ea167/apps/server/src/orchestration-v2/ProviderRuntimeRecoveryService.ts) |
| T3-07 | `RpcAuthorization.ts`: `RPC_REQUIRED_SCOPES` and payload checks | [source](https://github.com/pingdotgg/t3code/blob/772e3d4d694ca689c8e7e4f089358177ad4ea167/apps/server/src/auth/RpcAuthorization.ts) |
| T3-08 | `EventStore.ts`: `EventStoreV2`, `publishCommitted` | [source](https://github.com/pingdotgg/t3code/blob/772e3d4d694ca689c8e7e4f089358177ad4ea167/apps/server/src/orchestration-v2/EventStore.ts) |
| T3-09 | `OrchestrationCommandReceipts.ts`: `OrchestrationCommandReceiptRepository` | [source](https://github.com/pingdotgg/t3code/blob/772e3d4d694ca689c8e7e4f089358177ad4ea167/apps/server/src/persistence/OrchestrationCommandReceipts.ts) |
| T3-10 | `LiveStreamBudget.ts`: `makeLiveStreamBudget`, `replayAndBufferProjectedLiveEvents` | [source](https://github.com/pingdotgg/t3code/blob/772e3d4d694ca689c8e7e4f089358177ad4ea167/apps/server/src/orchestration-v2/LiveStreamBudget.ts) |
| T3-11 | `eventStreamResponse.ts`: `eventStreamResponse` | [source](https://github.com/pingdotgg/t3code/blob/772e3d4d694ca689c8e7e4f089358177ad4ea167/apps/server/src/eventStreamResponse.ts) |

### OpenCode sources

| ID | File and key symbols | Immutable source |
|---|---|---|
| OC-01 | protocol `client.ts`: `ClientApi`, `deprecatedClientPaths`; server `api.ts`: `Api` | [client](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/protocol/src/client.ts), [server](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/server/src/api.ts) |
| OC-02 | `packages/protocol/src/errors.ts`: typed errors | [source](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/protocol/src/errors.ts) |
| OC-03 | `packages/server/src/options.ts`: `AppOptions`, `HttpListenerOptions`, `EmbeddedRoutesOptions` | [source](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/server/src/options.ts) |
| OC-04 | server `process.ts`, `auth.ts`, `routes.ts`: listener and authentication | [process](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/server/src/process.ts), [auth](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/server/src/auth.ts), [routes](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/server/src/routes.ts) |
| OC-05 | `packages/client/src/service-version.ts`: `matchesVersion` | [source](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/client/src/service-version.ts) |
| OC-06 | protocol `groups/event.ts`: `makeEventGroup`, volatile experimental contract | [source](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/protocol/src/groups/event.ts) |
| OC-07 | server `event-feed.ts`, `handlers/event.ts`: `EventFeed.make`, `EventHandler` | [feed](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/server/src/event-feed.ts), [handler](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/server/src/handlers/event.ts) |
| OC-08 | `packages/client/src/shared-events.ts`: `SharedEvents.make` | [source](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/client/src/shared-events.ts) |
| OC-09 | process daemon `protocol.rs`: `PROTOCOL_VERSION`, `FEATURES`, `Request`, `AttachmentRole` | [source](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/process-daemon/src/protocol.rs) |
| OC-10 | process daemon `ownership.rs`: `Ownership`, `claim`, `prepare`, `disconnect` | [source](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/process-daemon/src/ownership.rs) |
| OC-11 | process daemon `daemon/unix.rs`: `Runtime.bind`, `Cleanup`, `SocketFile` | [source](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/process-daemon/src/daemon/unix.rs) |
| OC-12 | process daemon `transport/windows/security.rs`: `PrivateSecurity` | [source](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/process-daemon/src/transport/windows/security.rs) |
| OC-13 | plugin `host.ts`: `Entrypoints`, `Host.resolve`, `Host.load` | [source](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/plugin/src/host.ts) |
| OC-14 | plugin `gui/plugin.ts`: `Definition`, `Setup`, `MainSetup` | [source](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/plugin/src/gui/plugin.ts) |
| OC-15 | core `plugin/module.ts`, `plugin.ts`: `PluginModule.load`, scoped activation | [module](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/core/src/plugin/module.ts), [lifecycle](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/core/src/plugin.ts) |
| OC-16 | core `plugin/host.ts`: `PluginHost.make`, `storage` | [source](https://github.com/anomalyco/opencode/blob/484289a4e84d69af90658066b3b920017a752486/packages/core/src/plugin/host.ts) |

### Codex sources

| ID | File and key symbols | Immutable source |
|---|---|---|
| CX-01 | protocol `protocol/common.rs`, `export.rs`: request maps/schema generation | [maps](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/app-server-protocol/src/protocol/common.rs), [export](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/app-server-protocol/src/export.rs) |
| CX-02 | server `in_process.rs`: in-process hosting boundary | [source](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/app-server/src/in_process.rs) |
| CX-03 | transport `transport/mod.rs`, `transport/unix_socket.rs`: `AppServerTransport`, `bind_private_daemon_socket` | [transport](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/app-server-transport/src/transport/mod.rs), [socket](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/app-server-transport/src/transport/unix_socket.rs) |
| CX-04 | daemon `launch.rs`: `start_with_features`, `restart_with_features` | [source](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/app-server-daemon/src/launch.rs) |
| CX-05 | `codex-rs/features/src/lib.rs`: `DaemonAutoStart`, `AppServerWebSocketCompression` | [source](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/features/src/lib.rs) |
| CX-06 | protocol `protocol/v1.rs`: `InitializeCapabilities` | [source](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/app-server-protocol/src/protocol/v1.rs) |
| CX-07 | server `message_processor.rs`: `dispatch_initialized_client_request` | [source](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/app-server/src/message_processor.rs) |
| CX-08 | server `error_code.rs`: error codes and `server_draining_error` | [source](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/app-server/src/error_code.rs) |
| CX-09 | server `request_processors/thread_processor.rs`: `connection_closed` | [source](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/app-server/src/request_processors/thread_processor.rs) |
| CX-10 | server `command_exec.rs`: `connection_closed` | [source](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/app-server/src/command_exec.rs) |
| CX-11 | server `outgoing_message.rs`: `replay_requests_to_connection`, approval recipient tracking | [source](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/app-server/src/outgoing_message.rs) |
| CX-12 | server `transport.rs`: `send_message_to_connection`, experimental filtering | [source](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/app-server/src/transport.rs) |
| CX-13 | server `lib.rs`: `ShutdownState`; `daemon_thread_recovery.rs`: `snapshot`, `start_recovery` | [shutdown](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/app-server/src/lib.rs), [recovery](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/app-server/src/daemon_thread_recovery.rs) |
| CX-14 | server `request_processors/daemon_snapshot.rs`: `daemon_recovery_snapshot` | [source](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/app-server/src/request_processors/daemon_snapshot.rs) |
| CX-15 | `codex-rs/plugin/src/manifest.rs`: `PluginManifest`, `try_map_resources` | [source](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/plugin/src/manifest.rs) |
| CX-16 | plugin host `process.rs`: `PluginProcess.spawn`, process/diagnostic limits | [source](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/plugin-host/src/process.rs) |
| CX-17 | plugin host `protocol.rs`: experimental `Packet`, `HostMessage`, `RuntimeMessage` | [source](https://github.com/openai/codex/blob/092fc09d9a5cfa67a512b4af673cc0ba7dc4402a/codex-rs/plugin-host/src/protocol.rs) |

## 7. Verification limits

This was targeted actual-source inspection with immutable revisions. No program was built or executed and no provider calls were made. The code paths and their tests establish what is implemented in source; they do not establish that LC already passes the proposed compatibility/recovery gates. Broader third-party plugin safety, every platform implementation, and release-tag support policies were not independently audited. No open PR or unmerged design proposal was counted as shipped behavior. OpenCode's GUI/event surfaces and Codex's helper ABI retain their explicit experimental labels.
