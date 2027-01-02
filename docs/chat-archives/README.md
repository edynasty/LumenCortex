# Sanitized Project Chat Archives

简体中文：[中文](README.zh-CN.md)

This directory stores a sanitized, tool-stripped archive of LumenCortex development conversations across OMP, Antigravity, and Paseo agents (`2026-10` through `2027-01`). It preserves engineering reasoning, architecture debates, review conclusions, and user directives for project traceability and future corpus curation.

## Scope & Volumes

- **Sources**: 214 OMP sessions, 177 Antigravity sessions scoped to the LumenCortex workspace, and 26 non-OMP/non-Antigravity Paseo agent timelines (`417` sessions, `132,246` turns total; empty/off-workspace sessions and the archiving session itself are excluded).
- **Index**: [`index.jsonl`](index.jsonl) maps each `session_id` to its source, month, timestamp range, and turn count.

| File | Source | Month | Turns | Approx. Size |
|---|---|---|---:|---:|
| `omp-2026-10.jsonl` | OMP | `2026-10` | 15,331 | 4.6 MiB |
| `omp-2026-11.jsonl` | OMP | `2026-11` | 55,379 | 13.8 MiB |
| `omp-2026-12.jsonl` | OMP | `2026-12` | 39,632 | 13.8 MiB |
| `agy-2026-11.jsonl` | Antigravity | `2026-11` | 438 | 0.2 MiB |
| `agy-2026-12.jsonl` | Antigravity | `2026-12` | 20,003 | 7.6 MiB |
| `agy-2027-01.jsonl` | Antigravity | `2027-01` | 517 | 0.7 MiB |
| `paseo-other-2026-12.jsonl` | Paseo (`devin-acp`/`codex`/`lumencortex`) | `2026-12` | 946 | 1.0 MiB |

## JSONL Record Schema

Each line is one UTF-8 JSON object:

```json
{"session_id": "omp-...", "source": "omp|antigravity|paseo", "ts": "2026-12-31T16:37:16Z", "turn": 1, "role": "user|assistant", "text": "...", "tools": ["read_file"]}
```

- `tools` is optional and lists invoked tool names only.
- `provider` is included on `paseo` records to distinguish `devin-acp`, `devin`, `codex`, and `lumencortex`.

## Privacy, Bloat & Redaction Guarantees

Every archived file passed automated JSON validation and zero-leak regex auditing (`audit_issues_count: 0`):

- **Stripped**: raw tool outputs (`toolResult`), file-read dumps, base64 images/blobs, harness `<SYSTEM_MESSAGE>` / `<CONTEXT_SUMMARY>` / `<USER_SETTINGS_CHANGE>` boilerplate, and **all hidden reasoning / thinking / `thoughtSignature` / `Echo` fields**. Single turns exceeding `32,768` characters are truncated.
- **Redacted**: API keys (`sk-`/`rk-`/`pk-`), Git/OAuth/JWT/AWS/Slack tokens, PEM private keys, `Authorization`/`Bearer`/`Cookie`/password key-value pairs, basic-auth URLs, private proxy/control-plane endpoints (`<REDACTED_ENDPOINT>`), local profile/tunnel IDs, absolute local paths (`<WORKSPACE_ROOT>`, `<USER_HOME>`), local username/host (`<REDACTED_USER>`, `<LOCAL_HOST>`), personal emails (`<REDACTED_EMAIL>`), and private/Tailscale IPv4 addresses (`<REDACTED_PRIVATE_IP>`, `<REDACTED_IP>`).

Note: These files are historical engineering logs, not normative specifications or SFT/DPO-ready datasets. See [`docs/design-reasoning/`](../design-reasoning/README.md) for curated causal reasoning records and [ADR Index](../adr/README.md) for authoritative decisions.
