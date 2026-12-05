# LC Stable Host / Daemon / Plugin research — Orca, Paseo, VS Code

Research date: 2026-12-01 (Asia/Shanghai). This is source inspection, not a security certification or runtime test. All references below name immutable revisions. No LC files were changed, no dependencies installed and no providers invoked. Public repository source was downloaded into the research scratch directory and read. Web search was used to resolve repositories and cross-check official documentation; conclusions below come from implementation files.

## 1. Identity and evidence boundary

| Project | Repository | Inspected revision | What the revision proves |
|---|---|---|---|
| Orca | https://github.com/stablyai/orca | `3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca` | Actual main-branch code, including manifest v2 and plugin host API implementation. Does not prove each feature has shipped in a stable release. Its root package version is `1.4.214` while source metadata names later feature floors; do not infer released availability from that root field. |
| Paseo | https://github.com/getpaseo/paseo | `0f3ed9118b848331aa5fe750df78d0764f7784d0` | Actual daemon, plugin SDK, app, and Desktop source. This includes remote/mobile functionality that LC explicitly excludes. |
| VS Code | https://github.com/microsoft/vscode | `a56913b9e9d509030cbdd1aef2ccebd176d1ca3b` | Actual extension host implementation on main. Stable/proposed extension API and extension internal RPC are distinct surfaces. |

The intended Orca is unambiguous: this repository implements the exact data/declarative/sandboxed-ui/trusted-worker hierarchy cited by the Owner. Paseo is the getpaseo repository, not unrelated packages named paseo.

## 2. Orca: most directly applicable facade and permission-gate design

### 2.1 Implemented architecture and lifecycle

Orca has Electron Desktop and a headless `orcad` host. `startOrcad` installs host adapters and calls the existing `startBackendCore`; it does not introduce a parallel domain implementation. The same repository also has a separate terminal/PTY daemon. These two meanings of daemon must not be collapsed into one process in a comparison. Shutdown coordination hands relayed structured agent sessions back before disconnecting the underlying daemon; process persistence is explicit per resource, not a blanket promise [OR-10].

Plugin code runs on multiple surfaces: a Node worker subprocess, a panel frame, or a custom editor frame. The shared plugin host API is independent of Electron. `startPluginWorker` forks a child with a curated environment, drops inherited inspector/loader arguments, enforces startup and request timeouts, rejects pending calls on exit, kills a still-running child when its IPC disconnects, and bounds pending event delivery. `PluginSupervisor` admits three restarts by default with 0.5/2/5-second backoff, then enters an error state. Admission checks and content identity are re-evaluated when a worker restarts. A plugin whose bytes or consent changed cannot gain permission simply because an old worker generation was once admitted [OR-5, OR-6].

The worker lifetime is separate from the presence of an open view. Events can start a worker on demand. Hook and status-bar workers can be kept warm so latency-sensitive host operations do not trigger cold starts. A declarative command backed by a built-in action does not require a worker. Arbitrary commands, hooks and worker events do. This is a useful resource/cost distinction for LC rather than launching every plugin eagerly [OR-1, OR-2, OR-5].

### 2.2 Contract, versioning and unknown data

The critical design is `PLUGIN_HOST_API`: a separately versioned public facade whose methods carry both parameter and result schemas, resource scopes, capability requirements, allowed surfaces, mutation flags, and the minor version that introduced them. It deliberately does not expose the internal runtime RPC registry. Handlers use a structural service interface and delegate to existing owners. LC should copy this separation, not its Node implementation [OR-3].

Each method can record `since`, optional-parameter introduction versions, `deprecatedSince`, and a proposed marker. Proposed methods are offered only to development plugins and do not silently count as frozen methods. Deprecation retains behavior until the next API major. The runtime can answer method availability by surface. The manifest has a distinct format version and host-engine floor; it supports format 1 and 2. Format v2 does not mean plugin host API major 2. This is concrete evidence for independent product, host contract, wire and plugin version dimensions [OR-1, OR-3].

Orca's mutation parameters are strict: an older host rejects a new request flag rather than silently omitting it. Results are schema-validated before returning. Unknown error codes normalize into a generic action failure, retaining a stable failure envelope. This reveals an important limit to a universal “ignore unknown fields” rule: it is appropriate for additive read projections, but unsafe when the field expresses a security requirement, resource precondition or execution constraint. For LC, mandatory behavior must be capability-negotiated and validated before admission [OR-3, OR-4].

### 2.3 Permissions: declarations are not all of enforcement

Manifest v2 orders execution profiles from data through declarative, sandboxed UI and trusted worker. Schema refinement rejects a contribution or capability that requires a stronger profile. Data/declarative plugins do not call the host API and may not pretend to require its major. Actual host calls pass through a common `gatePluginHostCall`: absent/stale consent, unavailable methods, wrong surfaces and missing capabilities all deny. `executePluginHostCall` validates the authenticated host-bound plugin identity and parameters, checks parameter-specific capabilities, and requires intent audit persistence before a mutation. It re-checks active scope after the awaited audit write, closing a revoke-during-await gap [OR-2, OR-4].

That gate protects mediated host methods. It does not sandbox the worker's own OS access. The child is normal Node code, with filesystem, process and network authority of the user. Environment filtering reduces accidental secret inheritance but includes paths such as HOME and SSH_AUTH_SOCK, so it cannot establish credential isolation. The actual consent UI explicitly represents workers as full-access programs [OR-5, OR-7]. LC cannot adopt “trusted worker” as a synonym for a securely confined third-party plugin.

For Desktop frames, Orca implements more than a CSP string: a dedicated Electron session cancels requests outside the plugin origin/in-memory URLs, denies permissions and device requests, disables downloads and spellcheck networking, and checks frame origin/partition agreement. The browser fallback iframe allows scripts without same-origin. Isolation profiles and fallbacks differ; some contributions demand an isolated Desktop frame and fail closed if unavailable. Even so, its consent text treats publisher UI as executing code, rather than promising a complete sandbox. LC's WKWebView-based product must verify equivalent native enforcement; Electron controls cannot be assumed portable [OR-7].

Plugin storage is partitioned by validated qualified plugin key, separated into settings/data/panel state, and bounded by key/value/total quotas. An unreadable file is not silently overwritten as empty. This is logical service-level storage isolation, not filesystem access denial for a full-trust worker [OR-8].

### 2.4 Event recovery, real limitations and proposals

Worker event delivery checks manifest subscription, current approval, event capability and a bounded payload schema. It activates the worker and sends a live event; activation failure logs a dropped event. The inspected path has no durable event cursor or replay contract. The process channel's bounded in-flight events protect resources but do not make events an event store [OR-9]. LC should use its existing durable Event Store for host-observable history, with live plugin notifications merely one consumer.

Implemented contribution points include commands, panels, events, hooks, language packs, keybindings, recipes, themes, fonts, syntaxes, custom editors, new files, settings, status bar items and MCP declarations. **Agent harness definitions, skills, task sources, account connections and sidebar cards are reserved-empty contribution keys**, not implemented extension capabilities in the inspected schema. They must not be cited as working reference implementations. Official documentation calls the plugin system Alpha while freezing host API 1; these are compatible statements about maturity versus a declared contract [OR-1, OR-2].

**LC fit:** high for facade metadata, centralized enforcement, manifest contributions, content-bound consent, explicit lifecycle and scoped storage. Medium for worker supervision, after Go implementation and resource-specific semantics. Poor for unrestricted Node workers, remote/cloud arrangements, or treating every plugin notification as durable. Keep LC's cognitive promotion/governor authority inside Core, never in a plugin-defined agent harness.

## 3. Paseo: strong daemon/client separation and dual-sided extensions, weaker sandbox assumptions

### 3.1 Process topology and ownership

Paseo separates Desktop/app from a persistent daemon and the CLI/provider runtimes managed by that daemon. The Desktop daemon manager and `quit-lifecycle.ts` distinguish closing transport sessions from stopping a Desktop-managed daemon. Whether quit stops the latter depends on `keepRunningAfterQuit`. Therefore the correct lesson is an explicit lifecycle policy, not that every Paseo quit always preserves every process [PA-1].

The daemon instance code uses persisted owner identity when stopping/replacing an instance, refuses a changed instance, and distinguishes graceful shutdown from forced termination. A keep-terminals shutdown must use lifecycle RPC, while signals mean shutdown plus terminal cleanup. Separate terminal workers can be retained and adopted; birth-time/owner checks avoid signaling a reused PID. This is substantial extra machinery. LC should not promise PTY survival across daemon death merely by moving Engine into a long-lived Go process [PA-1, PA-2].

### 3.2 Server/client/plugin boundaries in implementation

A plugin has a manifest, a server entry, a client entry, and neutral shared contract code. The server entry runs in a forked child, while the app evaluates the client bundle inside the app runtime. The compiler rejects client imports of Node APIs and server imports of React/client SDK entries; shared exports are constrained to neutral contracts. These are valuable dependency rules and should inform LC's separation between `pluginapi`, backend RPC contracts and Desktop contribution DTOs [PA-3, PA-4].

Server runtime startup publishes one installation identity, hashes the client bundle, registers RPCs/subscriptions/provider contributions, and owns pending operations. Stop first requests cooperative shutdown, then escalates through SIGTERM and SIGKILL if needed, closes the plugin session, rejects pending calls and closes open subscriptions. A plugin exit removes registrations rather than leaving a dead handler discoverable. Client installation lifetimes own contributions and subscriptions, and setup failures also dispose allocations. Client uncaught-error containment catches tagged plugin exceptions, but cannot prevent an infinite loop or malicious access to its JS realm [PA-3, PA-5].

The server child uses an IPC-backed daemon session with a reserved plugin identity. This is useful because plugins consume public daemon capabilities through the same client machinery rather than receiving an Engine pointer. However, Paseo plugins remain trusted and unsandboxed. Server code and preparation commands can access the daemon host as the user; client code executes within the app. `evaluatePluginSource` uses a Function evaluator, not an isolated UI realm. LC's stronger prohibition on unauthorized filesystem, credentials and database access cannot be met by copying these permissions [PA-3, PA-5].

### 3.3 Provider extension contract and typed capability discovery

The provider SDK declares protocol version 1 and explicit capability strings for prompting, images, steering, configuration, persistence, tool policy, cancellation, sub-sessions and other features. A registration supplies a connect method and optional discovery/update behavior. The adapter normalizes selected capabilities against offered capabilities and rejects a session that selects an unoffered capability. Unknown provider event kinds can be ignored while preserving the connection. Operations that require a capability test it before sending [PA-6].

The SDK distinguishes starting a session, resuming one, history access and stopping runtime. A claimed feature is therefore more than a method existing in a class. This is appropriate for LC Host discovery: advertise effective, authorized capabilities and support status separately from product version. However, LC is a cognitive/execution platform, not merely a broker of opaque CLI providers. A third-party Provider adapter must not displace LC's immutable launch contracts, policy intersection, evidence verification or recovery authority.

### 3.4 Compatibility and event subscription semantics

`requirements.paseo` is checked independently for daemon and app. Unknown versions fail compatibility checks. Legacy manifests without requirements have an explicit pre-0.8 range and a dated removal condition. This is an implemented example of retaining an old interpretation intentionally instead of making absent fields accidentally mean unrestricted support [PA-7].

App↔daemon compatibility code accepts additive object fields, skips unknown tagged variants with explicit behavior, and keeps feature capability detection at the client boundary. The documented transport includes negotiated binary chunking and source-owned observations. The implementation of `SessionDelivery` keys ownership by physical source/socket, not merely logical client ID. Disconnect marks that source inactive, aborts source-owned operations/subscriptions and releases them. It preserves independent modern subscriptions and adapts legacy slots at the boundary, avoiding a second socket for each old feature [PA-8].

This distinction is especially useful for LC: network requests and subscriptions have connection lifetimes; daemon-admitted Runs must have Engine/Run lifetimes. The final LC design must not bind a Run's context to a request context merely because read subscriptions use it.

Plugin RPC subscriptions allocate a handler for each subscriber. Events are held until acknowledgement/attachment so the first event cannot precede the subscribe response. Release and child exit close the stream. This is **not durable replay**: startup buffering is a handshake ordering mechanism. The public plugin document explicitly distinguishes canonical plugin timeline rows that survive app reconnect from those lost on daemon restart. LC should define durable domain events, transient output, and rebuildable projections separately [PA-8, PA-9].

### 3.5 Authentication lessons and limits

Paseo creates a random local credential, writes it atomically with mode 0600 and uses timing-safe matching. Credential lookup is bound to the selected local endpoint. Generic private-file helpers request 0700 directories/0600 files but tolerate chmod failure and skip POSIX chmod on Windows. Session admission grants owner permissions when password protection is absent, otherwise checking password or local credential. These are product-specific choices; they do not meet LC's requirement to reject an unauthorized same-user local client by themselves [PA-10].

LC needs per-client enrollment/grants and explicit trust assumptions, in addition to peer UID and endpoint permissions. A bearer token readable by every same-user process does not prove application identity. Nor can any ordinary same-user process boundary guarantee containment against a compromised user account. The design must state that limitation and optionally bind a signed app or owner-approved enrollment, without promising a sandbox it does not implement.

**LC fit:** high for split client/server extension packaging, SDK import boundaries, plugin-scoped clients, capability negotiation and resource ownership. Medium for daemon/PTY adoption, which requires LC-specific process semantics. Reject the implicit trust of arbitrary app bundles/server code as a general third-party security model. Remote Relay, mobile, cross-host routing and registry/marketplace features are unnecessary for LC v1.

## 4. VS Code: durable lessons in extension contracts, not a Core runtime to duplicate

### 4.1 Public facade versus internal transport

VS Code's contribution registry owns extension points, contribution schemas and implicit activation-event generation. The extension manifest records an engine range, entry points, activation events, dependencies and placement preferences. `extensionValidator.ts` validates the manifest and its supported engine version before admission. This is a concrete pattern for preserving a public extension contract while the workbench evolves [VS-1, VS-2].

`extHost.protocol.ts` is the private RPC interface between the extension host and workbench, not the public `vscode` extension API. The existence of typed internal RPC is not itself a stable external protocol guarantee. LC must likewise resist publishing its entire current runtime method set as the wire API. Stable DTOs and behavioral specifications belong at an explicitly owned Host boundary.

The API exposes asynchronous data and handle-based objects, while workbench-side services keep internal implementation. Proposed API exposure is managed separately from stable API. LC can use a compatibility registry and a stable facade without embedding VS Code's full extension host or importing its Node backend [VS-3].

### 4.2 Process model and resource lifecycle

The extension architecture has local process, local web worker and remote host kinds. Selection considers manifest placement, where the extension is installed and runtime availability. The local process host starts via the extension-host starter, performs a readiness/initialization handshake, and carries an IPC protocol. Multiple extensions can share a host; it is not one security-isolated OS process per extension [VS-4].

Extension activation/deactivation is explicit. The extension context owns disposables; deactivation invokes the extension's cleanup, disposes subscriptions and bounds aggregate shutdown time. The workbench tracks host responsiveness, exit and repeated crashes. Native host crashes can restart, with a circuit breaker and user-facing recovery/bisect path after repeated failures. These are reliability measures, not transparent recovery of arbitrary plugin heap or external side effects [VS-5, VS-6].

LC should adopt clear ownership/disposal and bounded restart policies. It should not equate restarting an extension process with resuming a Core Run, restoring a DAP debuggee, or replaying tool effects. Those lifetimes differ and need separate state machines.

### 4.3 Trust is not OS sandboxing

The enablement service evaluates workspace trust, extension placement, invalid manifests, allowlists, malicious-extension state and dependencies. Untrusted-workspace support influences whether the extension is activated. Once a Node extension host is admitted, actual CommonJS/ESM extension code is loaded using Node module mechanisms. It can act with the host user's OS privileges. Official security documentation explicitly states this. Workspace Trust is a policy gate, not a per-operation file or network sandbox [VS-7].

Webviews do have a distinct UI boundary with controlled resource roots and origin/message handling, but webview iframe flags and CSP must be read in context. They do not turn the Node extension backend into untrusted-safe code. LC can define a small declarative UI contribution system and optional isolated UI frames without inheriting the entire VS Code extension ecosystem [VS-8].

**LC fit:** high for contribution ownership, declarative activation, product engine compatibility, stable versus proposed API, extension disposables and fault diagnostics. Limited for its broad full-trust extension permissions and internal RPC, which are unsuitable as LC's mandatory public authority boundary. Reusing an editor widget remains separate from adopting a plugin execution platform.

## 5. Unified implications for the LC decision package

1. **Use one Host facade over existing Core owners.** Orca provides direct source evidence for this. Do not expose Engine, storage handles, provider internals or raw runtime RPC to Desktop/plugins. API definitions can generate SDK, validation, capability descriptions and conformance tests.
2. **Keep product version equality while versioning contracts independently.** Neither a manifest format increment nor a plugin packaging change alone requires changing the Host API major. Explicit compatibility ranges and additive feature gates are enough until semantics break.
3. **Distinguish query projections from effect requirements.** Unknown display fields/events may be ignored safely; unknown authority constraints, selector fields or idempotency/precondition requirements must fail closed or require negotiated support.
4. **Keep Core Extensions and Desktop Contributions in one plugin identity/install record.** Separate runtime entries with shared data contracts; daemon owns backend registration and permissions, Desktop owns presentation. Do not create a second registry competing with ADR-0012/ADR-0021.
5. **Prefer data/declarative contributions first.** A panel's mere existence must not grant filesystem/process authority. Native workers require explicit trust and a stated real containment model. Preserve Cognitive promotion and safety authority in Core.
6. **Daemon owns Runs; clients own connections.** Disconnect releases subscriptions and client leases, not admitted background Runs. Explicit cancellation/revoke remains a separate domain operation. Decoupling contexts is essential.
7. **Use LC's Event Store for durable replay.** None of the plugin notification channels inspected proves exactly-once durable recovery. Provide cursor/gap/reset semantics and snapshot resync rather than selling process transport as an event log.
8. **Version compatibility includes behavior and safety.** Old/new client combinations must retain the same error meanings, cancellation/approval/ownership behavior and unknown-data safety. Compilation alone is insufficient.
9. **Record implemented/proposed distinctions.** Orca's reserved-empty contribution points are not usable production examples. VS Code internal RPC is not its stable public API. Paseo client bundle containment is not an isolated security realm.

## 6. Source index (immutable links; key symbols inspected)

Use the IDs below in the LC architecture research and decisions. A companion JSON records SHA-256 of each downloaded source file.

### Orca

- **OR-1** [manifest and parser](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/shared/plugins/manifest/plugin-manifest.ts): `pluginManifestV2Object`, `parseHostPluginManifest`, parsing/compatibility paths. [compatibility pre-read](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/shared/plugins/manifest/plugin-manifest-compatibility.ts).
- **OR-2** [execution profiles](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/shared/plugins/contributions/plugin-execution-profile.ts): `derivePluginExecutionProfile`, `validatePluginExecutionProfile`. [contribution points and reserved keys](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/shared/plugins/contributions/plugin-contribution-points.ts).
- **OR-3** [stable facade specification](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/shared/plugins/workers/plugin-host-api.ts): `PLUGIN_HOST_API`; [method version metadata](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/shared/plugins/workers/plugin-host-method-spec.ts): `PluginHostMethodSpec`; [error/wire envelope](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/shared/plugins/frames/plugin-protocol.ts).
- **OR-4** [central permission gate](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/shared/plugins/capabilities/plugin-capability-gate.ts): `gatePluginHostCall`; [binding and audit-before-effect](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/main/plugins/workers/host-api/plugin-host-methods.ts): `executePluginHostCall`.
- **OR-5** [worker process](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/main/plugins/workers/parent-process/plugin-host-process.ts): `startPluginWorker`; [environment](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/main/plugins/workers/parent-process/plugin-worker-env.ts): `buildPluginWorkerEnv`.
- **OR-6** [supervision](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/main/plugins/workers/worker-supervision/plugin-supervisor.ts): `PluginSupervisor`; [admission](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/main/plugins/workers/worker-supervision/plugin-worker-startup.ts): `startPluginWorkerAttempt`.
- **OR-7** [guest session fences](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/main/plugins/panels/guest-isolation/plugin-frame-session-policies.ts); [network/navigation decisions](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/main/plugins/panels/guest-isolation/plugin-frame-request-policy.ts); [honest consent copy](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/renderer/src/components/plugins/presentation/plugin-consent-copy.ts).
- **OR-8** [scoped bounded storage](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/main/plugins/storage/plugin-storage-store.ts): `PluginKvStore`.
- **OR-9** [live event delivery](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/main/plugins/events/plugin-event-delivery.ts): `deliverPluginEvent`, `pluginEventSkipReason`.
- **OR-10** [host composition](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/main/orcad/host-runtime/orcad-entry.ts): `startOrcad`; [teardown ordering](https://github.com/stablyai/orca/blob/3eda507b0d0e6b22b7595a0a5af9f5f8ee9888ca/src/main/orcad/host-lifecycle/orcad-lifecycle.ts): `stopOrcadStructuredAgentSessions`.

### Paseo

- **PA-1** [Desktop quit policy](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/desktop/src/daemon/quit-lifecycle.ts): `shouldStopDesktopManagedDaemonOnQuit`; [daemon stop/adoption](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/server/src/server/daemon-instance.ts): `stopDaemonInstance`.
- **PA-2** [terminal worker identity](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/server/src/terminal/terminal-worker-ownership.ts); [daemon shutdown](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/server/src/server/daemon-worker.ts).
- **PA-3** [plugin runtime/child ownership](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/server/src/server/plugins/runtime.ts): `PluginRuntime`, `spawnPluginChild`, `stopPlugin`, `rejectPending`; [child entry handling](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/server/src/server/plugins/plugin-process.ts).
- **PA-4** [compiler boundaries](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/server/src/server/plugins/compiler-imports.ts); [client facade](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/app/src/plugins/client-runtime.ts): `createPluginClientRuntime`.
- **PA-5** [client code evaluator](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/app/src/plugins/uncaught-errors.ts): `evaluatePluginSource`; [contributions](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/app/src/plugins/evaluate.ts).
- **PA-6** [provider SDK](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/plugin/src/server/provider.ts): `ProviderRegistration`, `PROVIDER_CAPABILITIES`; [adapter enforcement](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/server/src/server/agent/plugin-provider.ts): `normalizeConnection`, `normalizeSessionCapabilities`.
- **PA-7** [manifest](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/server/src/server/plugins/manifest.ts): `readPluginManifest`; [version gates](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/protocol/src/plugin-requirements.ts): `assertPluginCompatibility`.
- **PA-8** [source-owned subscriptions](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/server/src/server/session/owned-subscriptions/index.ts): `SessionDelivery`; [unknown variants](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/protocol/src/validation/unknown-variants.ts); [compatibility policy](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/docs/protocol-compatibility.md).
- **PA-9** [plugin subscribe ordering](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/server/src/server/plugins/runtime-subscription.ts): `BufferedPluginSubscription`; [subscription handlers](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/server/src/server/plugins/subscription-handlers.ts).
- **PA-10** [local credential](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/server/src/server/local-credential.ts); [private files](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/server/src/server/private-files.ts); [admission](https://github.com/getpaseo/paseo/blob/0f3ed9118b848331aa5fe750df78d0764f7784d0/packages/server/src/server/session-admission-auth.ts): `resolveSessionAdmission`.

### VS Code

- **VS-1** [contribution registry](https://github.com/microsoft/vscode/blob/a56913b9e9d509030cbdd1aef2ccebd176d1ca3b/src/vs/workbench/services/extensions/common/extensionsRegistry.ts): `registerExtensionPoint` and manifest schema.
- **VS-2** [engine compatibility](https://github.com/microsoft/vscode/blob/a56913b9e9d509030cbdd1aef2ccebd176d1ca3b/src/vs/platform/extensions/common/extensionValidator.ts): `validateExtensionManifest`, `isValidExtensionVersion`.
- **VS-3** [internal RPC](https://github.com/microsoft/vscode/blob/a56913b9e9d509030cbdd1aef2ccebd176d1ca3b/src/vs/workbench/api/common/extHost.protocol.ts); [extension service](https://github.com/microsoft/vscode/blob/a56913b9e9d509030cbdd1aef2ccebd176d1ca3b/src/vs/workbench/api/common/extHostExtensionService.ts).
- **VS-4** [host kinds](https://github.com/microsoft/vscode/blob/a56913b9e9d509030cbdd1aef2ccebd176d1ca3b/src/vs/workbench/services/extensions/common/extensionHostKind.ts): `determineExtensionHostKinds`; [process handshake](https://github.com/microsoft/vscode/blob/a56913b9e9d509030cbdd1aef2ccebd176d1ca3b/src/vs/workbench/services/extensions/electron-browser/localProcessExtensionHost.ts): `LocalProcessExtensionHost`, `_performHandshake`.
- **VS-5** [activation and cleanup](https://github.com/microsoft/vscode/blob/a56913b9e9d509030cbdd1aef2ccebd176d1ca3b/src/vs/workbench/api/common/extHostExtensionService.ts): `_deactivate`, `_deactivateAll`, `terminate`.
- **VS-6** [crash budget](https://github.com/microsoft/vscode/blob/a56913b9e9d509030cbdd1aef2ccebd176d1ca3b/src/vs/workbench/services/extensions/common/abstractExtensionService.ts): `ExtensionHostCrashTracker`; [native restart](https://github.com/microsoft/vscode/blob/a56913b9e9d509030cbdd1aef2ccebd176d1ca3b/src/vs/workbench/services/extensions/electron-browser/nativeExtensionService.ts).
- **VS-7** [workspace-trust admission](https://github.com/microsoft/vscode/blob/a56913b9e9d509030cbdd1aef2ccebd176d1ca3b/src/vs/workbench/services/extensionManagement/browser/extensionEnablementService.ts): `_isDisabledByWorkspaceTrust`; [Node loading](https://github.com/microsoft/vscode/blob/a56913b9e9d509030cbdd1aef2ccebd176d1ca3b/src/vs/workbench/api/node/extHostExtensionService.ts): `_doLoadModule`; [official security explanation](https://code.visualstudio.com/docs/configure/extensions/extension-runtime-security).
- **VS-8** [webview boundary](https://github.com/microsoft/vscode/blob/a56913b9e9d509030cbdd1aef2ccebd176d1ca3b/src/vs/workbench/contrib/webview/browser/webviewElement.ts): iframe sandbox flags, resource-root checks, transport.

## 7. Scope limits and citation guidance

No cross-platform process tests, adversarial sandbox tests, performance tests or upstream builds were run. Selection emphasized implementation points that affect LC architecture rather than an exhaustive audit of these very large repositories. Assertions about omitted durability mean the inspected path does not implement it, not that no other upstream subsystem ever persists data. All LC recommendations are architectural inferences from the source, not claims that these projects satisfy LC's security requirements.

Useful web refs for parent to reopen before citation: Orca host API `turn152039747search0`; Orca manifest `turn152039747search1`; Paseo plugin implementation guide `turn152039747search3`; VS Code extension security `turn152039747search4`. Pinned blob links were fetched as raw source successfully, while the web open tool returned DisabledError for some pinned GitHub blob pages; do not cite those failed open refs as evidence.
