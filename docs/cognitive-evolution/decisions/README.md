# Decisions

Two kinds of decision are kept here.

- **Owner decision package (D-xx):** choices that shape the cognitive architecture, touch shared Core authority, or spend money. Each has one recommendation, its evidence and what it does *not* authorize. Nothing here is in force until the Owner accepts it.
- **Local research decisions (LD-xx):** method and prototype choices made under the research authorization; recorded so they can be challenged and reversed by evidence.

Status values follow [00](../00-vision-and-principles.md) §4.

## Owner decision package 1 (2026-12-01)

| ID | Decision requested | Recommendation | Evidence | Does not authorize |
|---|---|---|---|---|
| **D-01** | Raw visible history is LC's episodic evidence base; `recall` gains a second, evidence list over tool-call/result units, shown next to the threads list, not fused and not replacing it | **Accept as architecture direction (PROPOSED)** | [EXP-001](../experiments/EXP-001-session-log-retrieval.md): error evidence R@1 1.000 vs 0.000 (tb2, N = 40); curated fields contain 0 / 125 error lines and 0 / 1,767 commands verbatim; fused ranking loses on both sides; raw cannot replace curated fields for topic queries | Any production change before EXP-006 and EXP-002; ID-01/ID-02 implementation |
| **D-02** | Evidence index storage | **Defer** until EXP-006 measures in-process lazy index vs hashed postings table | Prototype peak 6.7 GB with ten indexes over 400 MB; single-index footprint unmeasured | A migration |
| **D-03** | Reading of ADR-0023 "no raw command text as durable cognitive memory": a derived index over the transcript that stores hashed terms and locators, re-reading text from `session_messages` at display, is a lookup structure, not cognitive memory | **Accept this reading, or amend ADR-0023 explicitly**; if rejected, only the in-process index (no durable copy) remains viable | [05](../05-memory-architecture.md) §7; hashing is not secrecy, protection still rests on transcript handling and purge | Weakening privacy deletion or fences |
| **D-04** | Attention push and repeated-failure monitor are delivered through the existing `AfterToolCall` lifecycle hook (bounded `[hook]` feedback on the tool result), off by default, registered only by a research host for approved experiments | **Accept** | [04](../04-target-architecture.md) §4.1: feedback is appended before persistence (cache-stable), ≤ 1,024 B; no Agent Loop change | Default registration in Desktop/CLI; any enforcement |
| **D-05** | EXP-002 model-in-loop protocol: pilot 18 trials (≈ 360 requests, catalog estimate ≤ ~$2.5–5), then full 144 trials (≈ 2,900 requests, ≤ ~$20–40) only after a pilot review | **Approve the pilot only** | [15](../15-implementation-roadmap.md) §4 | The full run; TB2 use; alternate models; key or quota changes |
| **D-06** | Stop investing in the Governor value function, the LLM curator and host-only graph node kinds; keep them, do not delete | **Accept** | [02](../02-current-architecture-audit.md) §6: unsupported weights, host-only, unused in runs | Deletion (needs Core 2.0 coordination) |
| **D-07** | Authority tiers for executable memory: Soft Guidance and Verified Procedure can be created by the runtime and the Experience pipeline; Hard Policy only by the host or user through existing Workflow / Approval / Sandbox / Tool Policy | **Accept as an invariant** | ADR-0023; Horon comparison [03](../03-reference-research.md) §2 | Any new permission system |

## Local research decisions

| ID | Decision | Status | Evidence | Reversal trigger |
|---|---|---|---|---|
| LD-01 | Retrieval unit = one tool call with its result(s) ("exchange") | PROPOSED (H3 mixed) | EXP-001 §7.5: exchange better for results (omp ERR MRR 0.604 vs 0.537), message better for commands (omp CMD 0.979 vs 0.933) | EXP-006 command units |
| LD-02 | Code-aware tokenizer on top of LC's tokenizer | EXPERIMENTALLY_SUPPORTED (L2) | EXP-001 H4: synth CODE MRR 0.841 vs 0.585 | — |
| LD-03 | Embedding retrieval is not a primary retriever; at most a lane for paraphrase / cross-lingual | PROPOSED (H5 mixed, one model) | EXP-001 conclusion 3: lexical best on every real query type; embedding helps only PARA/XLING | A code-trained embedding model tested under EXP-006 |
| LD-04 | Fusion by RRF (raw + embedding, or curated + raw) | REJECTED | EXP-001 H6; `hybrid-lc+raw` loses on both sides (§7.3, A1) | — |
| LD-05 | Global recency boost on the evidence lane | REJECTED; intent-gated reorder PROPOSED | EXP-001 R1 | EXP-006 intent rule |
| LD-06 | Push placement via hook feedback rather than a new `runtime_notice` row | PROPOSED | Code reading, [04](../04-target-architecture.md) §4.1 | EXP-002 shows `[hook]` text is not used |
| LD-07 | Experiment IDs EXP-001..007 as in [15](../15-implementation-roadmap.md) §2 | FROZEN for this program | — | — |
