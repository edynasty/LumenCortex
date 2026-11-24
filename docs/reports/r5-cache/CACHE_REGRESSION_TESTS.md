# Offline reproduction and review gates

## Reproduce the 103-row measurement

From the workspace root (not from the main Core checkout):

```bash
W="$PWD"
R="$W/wt/core-r5-cache-prefix"
D="$R/docs/reports/r5-cache"
C="$W/bench/evidence/cognitive-core-v1-tb2-minimal-formal-20261123"
TOK="$W/bench/evidence/r5-cache-prefix-offline-20261124/tokenizer.json"
PY="$HOME/.local/share/uv/tools/harbor/bin/python"
T=$(mktemp -d)
"$PY" -B "$D/audit.py" "$C" "$R" "$TOK" "$T/requests.jsonl"
cmp "$T/requests.jsonl" "$D/requests.jsonl"
"$PY" -B "$D/summarize.py" "$T/requests.jsonl" > "$T/metrics.json"
cmp "$T/metrics.json" "$D/metrics.json"
```

`audit.py` refuses overwrites, verifies trace/ledger joins, validates all six receipt sets against SQLite (and all other steps), reserializes each captured body byte-for-byte, and checks every prior historical message excluding the separate State slot. It never loads an API client. The static public tokenizer was fetched once, **not** from an inference endpoint. Python 3.12.12 / `tokenizers` 0.23.3. Public artifact if not on this machine: `https://huggingface.co/deepseek-ai/DeepSeek-V4.1-Flash-1017/resolve/1bae0e1088993b9b82de08f59de5be5a34e42170/tokenizer.json`; verify SHA-256 `c90dfa01249db1be4245780a052ede752e1361c612ac6d08e2bdada7d599476b`. The pinned encoder is already in Core. Do not substitute a different tokenizer silently.

## Check the actual Go projection against the ledger

```bash
"$PY" -c 'import json,sys; print(json.dumps({"Replace":{sys.argv[1]:sys.argv[2]}}))' \
  "$R/internal/agent/r5_frozen_projection_test.go" "$D/r5_projection_test.gotxt" > "$T/overlay.json"
R5_COHORT="$C" R5_REDACTED="$D/requests.jsonl" GOPROXY=off \
  go -C "$R" test -vet=off -count=1 -overlay="$T/overlay.json" \
  -run '^TestR5FrozenReceiptProjection$' ./internal/agent
```

Overlay-only test: reads four immutable databases, reconstructs each original Task State byte-for-byte from its goal/version, then executes the production `projectCandidate` with the selected history and wire-derived tools. Asserts actual candidate state SHA equals the candidate used for tokenization on **all 103** requests, original first/last seq and ordered transcript messages survive, no dropped groups, 35 tools. Four negative controls change only the fixed system prompt; its SHA must change, all other projected messages/tools must not. This checks the representation, not provider parsing/persistence: wire-derived specs lack local-only permission costs and replay does not reconstruct private echo. Permission and echo behavior are tested on local synthetic fixtures.

## Acceptance matrix

| Invariant | Verification |
|---|---|
| Fixed-content sensitivity, per-session prefix and append-only history | Overlay controls above; all adjacent wire pairs in `requests.jsonl`; scripted note write, later tool action and final response. |
| State changes do not perturb unrelated prefix | Old Configure #35: 1/77 old messages stay in sequence before first diff; candidate: 77/77. Same check at the other five resets. |
| Actual note data and provenance remain available | Successful result must contain the current typed note, ID, author, cites and timestamp. Errors and old/ambiguous notes must not count. User notes or inconclusive receipts require canonical state. |
| Full/Compact, window admission, recovery | Compact, trimmed windows, resume/import, active repair/workflow and insufficient headroom are outside the optimized path. ADR-0024 projection and window tests exercise the common machinery. |
| Deterministic tools and intended authority | Sorted full-array bytes verified on 103 bodies; `TestToolSpecsDigestFollowsWhatTheModelSees`, `TestAgentCeilingsCapTheGrant`, `TestEffectivePromptReportsWithheldTools`. No new tool or change to tool schemas. |
| Cognitive tools and distinct run purposes | R5 wire names; `runtime` cognition tests; `TestSystemPromptFollowsTheRunPurpose` and `TestEffectivePromptMatchesARealRun`. No change to the cognition pipeline or the conversation prompt. |
| No private state persistence | Synthetic opaque echo retains its assistant position; test checks it is absent from the stored transcript. R5 analysis retains only hash/count evidence. |
| Quantified prompt overhead | Per-attempt input, per-request state length/token count, reference prefixes and both weighted denominators, not a character-count surrogate. See `CACHE_COST_ANALYSIS.md`. |

## Recorded evidence

- Frozen-data RED: the all-old-messages-preserved assertion on Configure `ffe05d257e30489fb2d9209bedd7d22d` returned `false`, exit 1 (1/77). GREEN: the same invariant on candidate segments across all 99 transitions returned `true`, exit 0. These measure actual old wire segments and local projected segments respectively, not cache reads.
- `audit.py` verified 103/103, independently backed by frozen official totals. The final Go overlay above ran on `f5f244384aa7fedb0a7490e9faf74ac2c4e3fdec`: `ok .../internal/agent 1.515s`. Four fixed-system negative controls, zero provider calls in the overlay.
- New scripted regression `TestReceiptNotesProjectionUsesTypedHistory` exercises the local provider interface. `TestReceiptsMatchNotesAndFailClosed`, `TestReceiptNotesProjectionRequiresCompleteFullTaskContext`, `TestRenderBlockReceiptBaseRequiresCompleteNotesOnlySuffix`, `TestEffectivePromptWarnsWhenTaskNotesMayUseVisibleReceipts` cover the admission and canonical-view boundaries. Receipt representation is envelope v3 without consuming any extra bounded ref slot.
- Baseline scripted RED: `go test -count=1 ./internal/agent -run '^TestReceiptNotesProjectionUsesTypedHistory$'` failed on the absent locator. Focused GREEN: `go test -count=1 ./internal/agent ./internal/taskstate ./runtime -run 'ReceiptNotes|ReceiptsMatchNotes|NoteReceipt|EffectivePrompt'`. Race GREEN: `go test -race -count=1 ./internal/agent -run 'ReceiptNotes|NoteReceipt'`. Default-timeout package alarms occurred at different runtime tests; `TestExperienceOutcomeRemovedAfterTheApplicationIsNotACounterexample` and `TestPreAdmissionRunFailureSettlesConsumerAdoptionsWithoutFalseAttributionOrRecoveryLoop` also passed in isolation. The complete runtime package subsequently passed in 830.469s.
- Package/build/vet disposition is in `IMPLEMENTATION_REPORT.md`. Code self-tests and replay do not confer an independent PASS.
