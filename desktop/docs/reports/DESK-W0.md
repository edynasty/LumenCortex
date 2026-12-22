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

## Hosted CI triage

[Run 47655758492](https://github.com/edynasty/LumenCortex-Desktop/actions/runs/47655758492) tested implementation commit `5437eb7f57f70c800df4e5765f334918f79cad03` (tree `3e51070a9724a1fc56b667534b8b17c3d95e4ba5`). Frontend checks, hosted universal macOS packaging, the ordinary Go suite, vet, and the real daemon IPC step passed. The backend race job and Linux visual QA job failed.

| Finding | Evidence and disposition |
| --- | --- |
| `DESK-W0-CI-01` · P2 | `TestHubStreamRepairsAGapFromHistory` asserted on gap delivery as soon as history rows had arrived. The test now holds the Desktop reader on its opening notice while producing the burst and waits separately for the real Host gap and all rows. Exact history order and no duplicates remain required. |
| `DESK-W0-CI-02` · P2 | `TestContinueAgentAfterCancelledToolLeavesPairedTranscript` saw a terminal projection before the prior run released its lock (`RUN_HELD`). The test now waits for supervisor teardown before the single Continue call, without retrying the command. Transcript assertions are unchanged. |
| `DESK-W0-CI-03` · P3, pre-existing | Linux Playwright passed 258/260. The model-fallback status and bilingual narrow-inspector cases failed identically on the untouched Desktop base fixture. Neither test is changed or suppressed. This is not a green Linux visual matrix. |

The scoped race command passed ten repetitions of each changed test and the related check-result continuation test. [Raw receipts](../../bench/evidence/desk-w0-local) preserve the original hosted failures and local verification. The backend follow-up changes only tests, not the Core pin or application binaries. Independent acceptance remains open.
