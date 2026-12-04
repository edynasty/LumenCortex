# PROVIDER 切片：Stage 1 思考关闭与默认锁定的 Provider 预检（`OPUS-FINAL-SANDBOX-03/04`、`OPUS-FINAL-PREFLIGHT-01`）

> 以下为切片代理 `ProviderWireFix` 的英文自述原文，逐字保留；文中 “closed” 是切片代理自述，Finding 状态以处置台账 [33](../../../../33-exp002r-opus-final-findings-disposition-ledger.md) 为准（`FIXED_PENDING_REVERIFY`）。文中 `/tmp/exp002r-fix/provider/` 下的原始文件已复制到 `../raw/provider/`。集成后因合并 sandbox 工具描述，预检请求哈希在 `345beab7` 重新钉住（33 §4）。

All three provider-slice findings are closed and committed. The Opus Red probe now passes with thinking disabled, and every Opus Holds probe still passes. No real provider request was made: all tests used loopback mock servers, and no authorization record exists, so the preflight stays locked.

## 1. Commit
- `7f6af2f4b7302f7e6f8cf383f8e0fe3c753f328c`, tree `58070d104b5b1bc0229a8e99f8992084f40c4519`, on `fix/exp002r-ofx-provider`. Not pushed or merged.
- New files: `exp002r/preflight.go` +931, `preflight_test.go` +457, `provider_wire_test.go` +26, `cmd/exp002r-preflight/{main.go +172, main_test.go +116, preflight-config.json +23}`, `docs/.../EXP-002-R/PROVIDER-PREFLIGHT-RUNBOOK.md` +147.
- Changed: `protocol_openai.go` +29/−19, `meter_contract.go` +14/−5, `snapshot.go` +14/−1, `executor.go` +1/−16, plus 12 test files.

## 2. Design
- **SANDBOX-03 (thinking off):** `ModelConfig` now has `Thinking` instead of `ThinkingEffort`. `Stage1ModelConfig()` is the only Stage 1 config: model `deepseek-v4.1-flash`, temperature 0, thinking `disabled`, max_tokens 2048, identical across arms. Every request carries `"thinking":{"type":"disabled"}` and no `reasoning_effort`.
- `BuildOpenAIChatRequest` no longer fills defaults. It rejects an empty model, thinking other than `disabled`, or max_tokens ≤ 0. The old silent default of 2048 is gone.
- I deleted the unused `ProviderChatRequest` struct, which still described a `thinking_effort` field.
- **Meter rule:** the meter accepts thinking only as exactly `{"type":"disabled"}`. Any effort field is `UNSUPPORTED_REQUEST_FIELD`; any other thinking value is `UNSUPPORTED_THINKING_MODE`. A request with `tools` but no thinking field is `THINKING_MODE_NOT_DISABLED`.
  - Requests without tools may still omit thinking. Requiring it everywhere would break the Opus budget Holds probes, which send tool-less bodies. The only Stage 1 builder always sends the field.
- **Hidden reasoning in responses:** Stage 1 keeps the existing behaviour (strip, flag, count per arm), which Holds_ResponseLocksAndEnvelopes requires. The preflight treats any hidden-reasoning field as a stop condition.
- **SANDBOX-04 / PREFLIGHT-01 (preflight):**
  - A separate `ProviderPreflightConfig` with no defaults: every field must be present, and duplicates, unknown fields and nulls are rejected. It fixes 2 serial requests, max_tokens ≤ 256, no streaming, 0 retries, no fallback or recovery, per-request byte caps, a timeout of at most 120 s, and https unless the address is a numeric loopback.
  - Request bytes come from the same Stage 1 builder and are normalised exactly as the proxy does. The request-1 hash and a template hash are pinned in the config; any drift is refused before connecting.
  - Request 2 is request 1 plus the model's public tool call and one fixed tool result. It is checked against the template before sending.
  - With no matching Owner authorization record, the run is refused with zero connections. The key is read from an environment variable and only placed in the `Authorization` header. Echoed keys are redacted, and the evidence is checked for the key before it is written.
  - Each run writes evidence that can be re-checked offline.
- **Limits of this trust model:** the authorization record is an exact-match record, not a cryptographic signature. "One run per authorization" is only enforced locally, by refusing to overwrite an existing evidence file. The preflight is not a cost bound (D-3). Whether Sub2API actually honours `thinking` is still an external prerequisite.

## 3. Red → Green
- `TestOpusFinalSandbox_Red_ThinkingModeToolRoundTrip`:
  - Before: `turn1_hidden_stripped=true turn2_status=400 turn2_err=provider_client_error_http_400`, FAIL.
  - After: `turn1_hidden_stripped=false turn2_status=200 turn2_err=<nil>`, PASS.
  - Raw output: `/tmp/exp002r-fix/provider/red-before.txt` and `red-after.txt`.

## 4. New tests
- `TestPreflightHappyPathExactlyTwoSerialRequestsOverTLS`: exactly 2 requests, never concurrent, each on a new connection; request 1 equals the frozen bytes; request 2 replays tool_calls verbatim with no reasoning.
- `TestPreflightLockedAndMismatchedAuthorizationRefuseWithZeroDials`: no record, 13 kinds of mismatched record, and a missing key all refuse with 0 connections.
- `TestPreflightConfigAndByteDriftRefusedBeforeDial`: 23 config changes (including max_tokens 257/2048, thinking enabled/empty, retries, http to a remote host, byte cap, pin drift), loader strictness, and tampered request 2 all refuse with 0 connections.
- `TestPreflightRequest1FailureStopsBeforeRequest2`: 16 failure modes on request 1 (500/400/429/307, wrong model, missing or unknown usage keys, reasoning_tokens > 0, hidden reasoning, 0 or 2 tool calls, wrong tool, SSE, error body with 200, route mismatch, dropped connection) each stop after exactly 1 request.
- `TestPreflightNoRetryOnTimeoutOrRequest2Failure`: a timeout gives 1 request; a 503 on request 2 gives 2 requests, no retry.
- `TestPreflightRequest2InputCapRefusedBeforeSend`, `TestPreflightCredentialEchoIsRedacted`, `TestPreflightEvidenceTamperingFailsOfflineVerification` (8 kinds of tampering), `TestPreflightHiddenFieldNamesMatchParser`.
- `TestBuildOpenAIChatRequestRequiresExplicitDisabledThinkingAndBound`: the builder has no implicit defaults.
- CLI: `TestCLILockedByDefaultAndSingleEvidenceFile`, `TestCLIRunThenOfflineVerifyWithoutCredentialLeak` (test key absent from stdout, stderr and evidence).
- Every run also checks that the test key never leaves the `Authorization` header and that its evidence re-verifies offline. Results: `/tmp/exp002r-fix/provider/preflight-tests.txt`.

## 5. Holds
- All 32 Opus `Holds_*` probes pass (`/tmp/exp002r-fix/provider/opus-holds-after.txt`).
- Defect-pinning assertions inverted in `Holds_WireShape` only:
  - Expected keys: `[... reasoning_effort ...]` → `[max_tokens messages model stream temperature thinking tools]`.
  - `reasoning_effort=="medium"` → `thinking=={"type":"disabled"}`.
  - "no `thinking` on the wire" → "no `reasoning_effort` on the wire".
  - Meter: injecting `thinking:{disabled}` was expected to be rejected; now injecting `reasoning_effort` is.
  - The `reasoning_effort` none/max loop only logged; it is now a thinking-variant loop that asserts rejection, plus a check that a missing thinking field is rejected.
  - Before/after output is in `red-before.txt` / `red-after.txt`.
- Because the field was removed, `ThinkingEffort: "medium"` → `Thinking: ThinkingDisabled` was a compile-only edit in the Opus probes (`sandbox` ×4, `lifecycle` ×1, `snapshot` ×2). No assertion changed in those edits.

## 6. Other changed tests and docs
- The same `ThinkingEffort` → `Thinking` swap in `batch_a/b/d/f/g`, `rv01`, `turn_boundary`.
- `protocol_projection_test`: three calls now use `Stage1ModelConfig()`, since an empty config is now rejected before the history check the tests exercise.
- `quota_contract_test:269`: its body has tools, so it now also carries thinking disabled.
- The only new doc is the runbook.

## 7. Identity and hash changes (old → new)
| Item | Old | New |
|---|---|---|
| ModelConfig JSON | `…"thinkingEffort":"medium"…` sha `7d029733…b086` | `…"thinking":"disabled"…` sha `1a8d3b9d…f7c1` |
| Fixed snapshot probe (only Model differs), full | `693209211597…b15e` | `d8f2b251a749…810a` |
| Fixed snapshot probe, logical | `73591cce28aa…ed19` | `0157bc78e9c5…7d` |
| Stage 1 canonical request (`opusFinalHistory`), bytes sent upstream | 2898 B `a40887954c936c88b3b36a5e64b0a19c2ec1bedf827da96590d987ab5923c4c5` | 2901 B `7ccf6195ed40f3fb30a44fec545519896a1fc590fea0818955781fafd72e98b3` |
| Same request, executor output before the proxy | `f8ce414e…f06b` | `8317765183339cd5b34aa17036e7e342bc49cb330cc5a8d874be4c8cb10a13f9` |
| `ToolSchemasSHA256` | `c58083f8…b007` | unchanged |

Preflight frozen identity:

| Item | Value |
|---|---|
| Request 1 | 663 B, `5f1ac291ec11ed3d62e666a2b820cba8efdc084aef9723ef207a8af1d56ab423` |
| Template | `75bc487c1abed4be0c314c89525d81b9090192040b3b97ce27067f9f47e3bc64` |
| Config | `2dccae2014bc09f0510b98dead202402358a55c77f48880e8298dd69ec1635a9` |

Files in `/tmp/exp002r-fix/provider/`:
- Stage 1 request bytes: `new/` and `old/stage1-{upstream-canonical,executor-marshal}.json`.
- Preflight request 1: `preflight-request1.json`; hashes in `preflight-frozen.txt`.
- Identity probe logs: `identity-{old,new}.txt`.

## 8. Final checks (`/tmp/exp002r-fix/provider/final-checks.txt`)
- `go vet ./internal/cogevo/...`: OK.
- `gofmt -l internal/cogevo`: first flagged `preflight_test.go`; after `gofmt -w` it lists nothing.
- `go test -race -count=1 ./internal/cogevo/exp002r/ ./internal/cogevo/cmd/exp002r-runner/ ./internal/cogevo/cmd/exp002r-preflight/`:
  - `exp002r-runner` ok, `exp002r-preflight` ok.
  - `exp002r` FAIL with 9 tests, all other slices' baseline Reds: Budget_DeletedLedger, Lifecycle ×2, Sandbox_DescribedWorkspacePath, Sandbox_ForkDenial, Snapshot ×4.
  - No data race reported.

## 9. Open issues for you to integrate or decide
- **Field rename across slices:** any new test from another slice that sets `ThinkingEffort` must switch to `Thinking: ThinkingDisabled` or `Stage1ModelConfig()`. A request config without thinking disabled and max_tokens > 0 is now rejected.
- **Hashes depend on tool descriptions:** the preflight's request-1, template and config hashes include the `read_file` description, which the sandbox slice owns. After merging, run `go run ./internal/cogevo/cmd/exp002r-preflight -config internal/cogevo/cmd/exp002r-preflight/preflight-config.json -print-frozen`. Update the two pinned hashes in the config and the runbook §3, and carry them into the request doc and G4. The Stage 1 canonical bytes need regenerating after the merge for the same reason.
- **Endpoint needs Owner confirmation:** the config uses `http://127.0.0.1:18080/v1/chat/completions`. I inferred it is the same route TB2 reaches as `host.docker.internal:18080`; I did not verify that. Changing it only changes the config hash.
- **Stage 1 usage parsing:** the Stage 1 meter rejects DeepSeek's own usage keys (`prompt_cache_hit_tokens` / `prompt_cache_miss_tokens`). If the route returns them, preflight request 1 will stop with `USAGE_MISSING_OR_INVALID`. That is a real finding about the meter contract, not a preflight bug.
- **Lifecycle probe:** `opus_final_lifecycle_test.go:345` still compares `reasoning_effort` across arms. That field is now always absent, so the check passes trivially. The lifecycle owner may want to compare `thinking` there instead.
- **Docs you still need to update:**
  - `PROVIDER-ONLINE-VALIDATION-REQUEST.md` lines 26 and 88, and G4 line 38: replace `thinking_effort` with `thinking:{"type":"disabled"}`, state max_tokens as 256 for the preflight and 2048 for Stage 1, and add the hashes above.
  - Every report must say that non-thinking-mode Stage 1 scores cannot be compared directly with TB2 thinking-mode scores.
  - Regenerate the mock e2e artifacts, since their `thinkingEffort` field becomes `thinking`.
- **Meter versions:** both existing meter versions are mock-only. A future real meter (SYS-01) should require `thinking` on every request, not only on requests with tools.