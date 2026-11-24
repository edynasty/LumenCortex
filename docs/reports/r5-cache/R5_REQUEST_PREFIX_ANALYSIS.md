# Where each prefix ends

`requests.jsonl` is the 103-row analysis, in Trial/time order. Each row records three request-ID namespaces plus the envelope ID, UTC, model, endpoint, usage/cache coverage, projection and bounds, tool/message counts, SHA-256 of the actual body, response, parameters, tools, system, Task State and transcript; stable prefix lengths/hashes and reference-tokenizer measurements. No raw prompt, output, arguments, private echo or credentials. A null cache count is unknown, not 0%.

**Three distinct coordinates:** `raw_body_lcp_bytes` is the literal HTTP entity common prefix; JSON puts `messages` before `tools`. `stable_segment_bytes`/`stable_segment_sha256` use `wire(tools) + LF + wire(message[0]) + ...` with an LF between values; `segment_sequence_sha256` hashes the whole sequence. Values preserve captured JSON order and escaping: the serializer round-trips **every full body byte-for-byte**. This constructed order isolates tools from JSON framing; it is not the server token order. `stable_messages` counts complete identical wire messages; `state_first_diff_byte` indexes the decoded state's UTF-8 bytes from 0. `sim_prefix` is a different, explicitly local token coordinate (see cost analysis).

| Trial | #1 sequence hash (short) | #2 sequence hash | #2 old messages unchanged | #2 stable segment bytes | Subsequent early breaks |
|---|---|---|---:|---:|---|
| Configure | 4b5a35346901 | eb76791c7f85 | 4/4 | 23,055 | 29, 35 |
| PyTorch | e75f3a4132ad | d1ebc28ab439 | 4/4 | 23,497 | 23, 26 |
| Raman | e58ccd829cc2 | 925e0f664ba7 | 4/4 | 23,616 | 20 |
| Sanitize | 6de2ab5bd8b3 | ba88ee86b99a | 4/4 | 23,875 | 19 |

At #1 there is no prior in-session LCP. Each #1 has one system, one runtime Task State user message, the task user row and the deadline user row. Each #2 appends an assistant and tool results; it does not prepend a clock reading. Subsequent adjacent pairs *except* the following six append after the last prior message. Complete SHA values and per-pair lengths are in the ledger.

| Trial / step | State version | First differing message / content byte | Common segment bytes | Prior input | Current input | Cache read |
|---|---|---|---:|---:|---:|---:|
| Configure 29 | 0 -> 1 | 1 / 576 | 21,986 | 51,609 | 53,170 | 4,096 |
| Configure 35 | 1 -> 2 | 1 / 705 | 22,117 | 59,868 | 60,519 | 4,096 |
| PyTorch 23 | 1 -> 2 | 1 / 945 | 22,354 | 50,766 | 52,778 | 4,096 |
| PyTorch 26 | 2 -> 3 | 1 / 1,085 | 22,496 | 54,475 | 54,970 | 4,096 |
| Raman 20 | 1 -> 2 | 1 / 837 | 22,350 | 86,398 | 87,126 | 4,096 |
| Sanitize 19 | 0 -> 1 | 1 / 952 | 22,396 | 84,080 | 85,268 | 4,096 |

**Configure #34 -> #35:** 07:11:48.333236 -> 07:11:52.639763 UTC (start to start). First seq stays 0; last seq 74 -> 76; 77 -> 79 messages. Successful `note_write` added `n2`; newest-first Notes now lists `n2,n1` rather than `n1`. The previous error receipt did not add a note. Exactly one of the 77 old message values differs, the second message. All 75 prior transcript values, tool specs, system, params and model are identical. The *logical* prefix breaks before those 75 reusable rows; cache read is 6.77%. The first different provider token and why its backend persisted precisely 4,096 rather than some other length are not observable.

The other last requests immediately *follow* their last state change with **no further change**. PyTorch #27 keeps all 64 previous messages (`54,912/55,706`); Raman #21 all 50 (`87,040/88,784`); Sanitize #20 all 53 (`85,248/85,798`). For every one of the 93 append pairs the reported read equals `128 * floor(previous_input / 128)` exactly. Nothing requires cross-session comparisons. Deterministic reserialization occurs; old transcript **bytes** do not drift.
