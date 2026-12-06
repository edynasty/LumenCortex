# DESK-W0 — Desktop Core adoption

Scope: Wave 0 only; `GATE-UNIFIED-4F3ACECD`. Desktop base `5b6d7995c5831752c2a55bfd34fddecd71d4c311` / tree `c4afc65ad9ad92969ff7559766b99317cfd482a2`; historical evidence `b6bd1f8a` is separate. Core source `4f3acecd50044920071400003ff80c41af79c88b` / tree `15fb93cf4ffc67a9e84b4cc9f2c61f57996d91fb`. Go resolves that revision to `v0.0.0-20261206022407-4f3acecd5004`. This is a development pin, not a release.

## Implementation and local evidence

- Desktop still owns an Embedded Core workspace. The pinned daemon consumer negotiates on its own authenticated IPC transport and uses the canonical redacted config/schema and CAS APIs. Existing Embedded settings are not silently rerouted to a daemon. Schema SHA-256: `cd76a56b60cc75f58e374516788e0c72f73c24610fe55d3df1314c19889e27b1`.
- Gate A: Desktop's real Core-backed consumer tests exercised child launch/deletion, reads fenced after deletion, both CR-19 paths, live grant revocation, and fresh confirmation after target-only registration resolution. Kept checkout contents and unrelated registrations were verified. Vault List/Inspect are workspace-bound and read-only; coverage includes empty list, missing item, and revoked access, not a populated Vault migration.
- Gate B: initial open and cross-project switch commit the Desktop owner before scheduler activation. Cancelled B preparation left A in charge and admitted zero scheduled jobs or runs. After a lost acknowledgement, B stayed the owner; its Shell Job and Agent Run IDs persisted across reopen without a second admission. A01 nanosecond ordering and the direct-call allowlist checked separately. Active recurring Shell schedules remain uneditable in Desktop.
- Real daemon IPC verified 1.2/1.3 negotiation, pooled/reconnected queries, a scoped stream, config/credential redaction and stale CAS rejection. The test reconciled a settled unknown receipt and ACKed the original identity twice without changing its outcome. It did not inject a crash into the privacy purge to create a real `cleanup_pending` receipt; the Desktop no-replay rendering for that state is covered by the dialog regression tests.
- Apple Silicon macOS: normal Go suite, focused race suite, `go vet`, TypeScript, Vitest, focused Playwright, package audit, and the packaged WKWebView smoke. The WKWebView smoke confirms launch/isolation and real Desktop workspace open; A01 ordering tests use controlled frontend input, not a synthetic replacement for the Core-backed Gate B scheduler test. No production model calls.

## Frozen artifacts and handoff

See [raw receipts and checksums](../../bench/evidence/desk-w0-local). `scripts/wave0/freeze-prior-wails.sh` builds the Desktop base with the historical fetchable `9ccc2007` Core pin (not evidence for the new gates). `scripts/wave0/freeze-ipc.sh` builds the supported exact-pin IPC client and a separate earlier IPC SDK client. The manifest records hashes of actual local arm64 binaries; the recipes fix source and toolchain inputs, not OS signing metadata or byte-for-byte cross-machine reproducibility. Do not run older binaries against an active new writer's state or remove their locks.

Local consumer evidence is not hosted Linux/Intel/universal verification or independent acceptance. Neon and Opus must review this exact candidate; Planner owns the final HB-S08 ruling. No Core or main changes, release, or tag.
