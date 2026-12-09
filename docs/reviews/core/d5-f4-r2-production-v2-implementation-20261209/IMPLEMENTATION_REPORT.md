# D5 F4-R2 v2.1 · local engineering checkpoint (HOLD)
**Not ready for production review, remote CI, deployment, or merge.** On a clean-from-baseline Mac worktree this checkpoint implements and exercises checked configuration publication/cleanup attribution, canonical bounded component journals, and a narrowly admitted local retirement transaction. It does not fix every default Engine restart; the managed backend is not enabled. The frozen design's independent PASS is not an implementation PASS.

| Source | Identity |
|---|---|
| Code | `63c00f9082c25bed6be6b89ee276db4253410185` |
| Tree | `2dd581d19bfb737881df2bc50bbb0d884eb864cc` |
| Parent | `a461ff7d8caa419a48cf40f0c376f4d653be908c` (tree `3464120b9435d44654e5bb938576e718153431d0`) |
| Local branch | `feat/core-d5-f4-r2-authority-v2-implementation-20261209` |
| Baseline evidence child in separate worktree | `b0ced5974bde181c2ff0513fdc55f60b13da30c4` |
| Earlier F4 code / evidence | `13d6261deb114febdcbf15fb4cf27c40ceae9f63` / `ad80bf101bd897a2f76e28a4808ca654d2ef24e8` |

## What changed, and the limits
* Real `config.Save`, ordinary/direct MCP config publication, and daemon MCP CAS use checked file and parent sync. Public Host API/SQLite schemas and production F1–F3 are untouched. Daemon results distinguish positive no-publication, durability/visibility uncertainty, and forward-only known commits. Only positive release of the actual registered Engine clears its portion of the obligation. Catalog errors are reported separately.
* A strict positional decoder/encoder, machine-local per-workspace GTA epochs, Scope transaction rows, Root descriptors/stage leases/retirement claims and bounded cursor are implemented. Controlled Global/no-Project-shadow fixture: verified config CAS removes the service; a directory failure preserves bytes and claim; after permissions are restored a fresh OS process uses both original scope documents and the persistent claim to delete exactly the owned original image **without rediscovery**. This test is not a default Registry/Engine startup result. The frozen legacy fixture still reproduces its orphan, intentionally preserved.
* The local Go CLI inspects without Engine/DB/bootstrap. Dry run is read-only; mutation is unavailable. No JS/npm alias was added.
* The original seven-axis model is checked by a successor offline validator; **no** claim of 113 executable runtime transitions, exhaustive schedules, or mutation evidence. See the machine-readable matrix and receipts.

## Principal blockers
1. A machine-local CAS lock cannot establish that **all** writers/binaries are deployment-mediated. The owner-controlled mixed-version/write exclusion required by the reviewed upgrade contract is outside this binary. No fake local marker, PID, env var, UID, CLI flag, or CGO test is used as permission. Root/Scope/GTA components are not wired as an admitted daemon/CLI/default Engine backend without that contract. Unsupported media and managed namespace residue suppress silent legacy fallbacks. Pre-upgrade, no-residue legacy mode remains a different contract, not v2.
2. Scope row `[id,epochU,fullBindingDigestH,flags]` lacks a persisted per-binding projection sequence for a cross-process D3 exposure-only A→B→A. A full semantic digest repeats; a root-local descriptor sequence cannot notify another Root. Changing the stable epoch or fencing all rows violates T003/unrelated-row preservation. Managed exposure-only edits are refused. Preferred Planner extension: `projectionU` on each of 64 current + 64 target rows, with independent monotonic allocation, transaction handling and approved fixtures. 19 serialized bytes ×128 = 2,432; projected 23,012 of 24,576 bytes (arithmetic only). Alternative rolling digest changes frozen semantic comparison; do not substitute unnoticed.
3. Independent platform qualification/native consent broker and integrated Project/Global trust/shadow handling, full crash/crash-replay/behavioral mutation/real Registry evidence remain outstanding. The existence of this component code is not acceptance of any of them. Complete the rest only under the resolved contract. See individual reports for the unrun gates.

Provenance: Dot worker with direct CodeBridge on the authorized Mac worktree, no external coding agent or model/API requests by the worker; no paid request, remote write, main merge, tag/release, HP2 integration or unrelated code. SHA256SUMS excludes itself; its scope is exactly the individual files listed. The subsequent evidence-only Git child cannot be included as a self-reference in its bytes; verify exact child/tree independently with git. No global governance ledger was edited on an incomplete/HOLD checkpoint.
