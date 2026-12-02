# Decisions

Two kinds of decision are kept here.

- **Owner decision package (D-xx):** choices that shape the cognitive architecture, touch shared Core authority, or spend money. Each has one recommendation, its evidence and what it does *not* authorize. Nothing here is in force until the Owner accepts it.
- **Local research decisions (LD-xx):** method and prototype choices made under the research authorization; recorded so they can be challenged and reversed by evidence.

Status values follow [00](../00-vision-and-principles.md) §4.

## Owner decision package 1 (2026-12-01)

| ID | Decision requested | Recommendation | Evidence | Does not authorize |
|---|---|---|---|---|
| **D-01** | Raw visible history is LC's episodic evidence base; `recall` gains a second, evidence list over transcript messages (each shown with its tool call and result), next to the threads list, not fused and not replacing it | **Accept as architecture direction (PROPOSED)** | [EXP-001](../experiments/EXP-001-session-log-retrieval.md) R4: tb2 error queries put the right session first for 85–90% vs 13–28% with `recall` (five draws of N = 40), omp 0.53 vs 0.05; curated fields hold 6 / 2,698 error lines and 0 / 1,767 commands verbatim (tb2); fused ranking loses on both sides; raw cannot replace curated fields for topic queries (omp GOAL MRR 0.418 vs 0.983). Offline, known-item queries only | Any production change before EXP-006 and EXP-002; ID-01/ID-02 implementation; any push licensed by lexical coverage alone |
| **D-02** | Evidence index storage | **Defer** until EXP-006 measures in-process lazy index vs hashed postings table | Prototype peak 8.2 GB resident with every retriever's index over the 400 MB omp corpus held at once (R4); single-index footprint unmeasured | A migration |
| **D-03** | Reading of ADR-0023 "no raw command text as durable cognitive memory": a derived index over the transcript that stores hashed terms and locators, re-reading text from `session_messages` at display, is a lookup structure, not cognitive memory | **Accept this reading, or amend ADR-0023 explicitly**; if rejected, only the in-process index (no durable copy) remains viable | [05](../05-memory-architecture.md) §7; hashing is not secrecy, protection still rests on transcript handling and purge | Weakening privacy deletion or fences |
| **D-04** | Attention push is delivered through the existing `AfterToolCall` lifecycle hook (bounded `[hook]` feedback on the tool result), off by default, registered only by a research host for approved experiments. *Revised 2026-12-01:* the repeated-failure monitor is removed from this decision (EXP-003 rejected it, LD-09) | **Accept** | [04](../04-target-architecture.md) §4.1: feedback is appended before persistence (cache-stable), ≤ 1,024 B; no Agent Loop change | Default registration in Desktop/CLI; any enforcement |
| **D-05** | EXP-002 model-in-loop protocol: pilot 18 trials (≈ 360 requests, catalog estimate ≤ ~$2.5–5), then full 144 trials (≈ 2,900 requests, ≤ ~$20–40) only after a pilot review | **Approve the pilot only** | [15](../15-implementation-roadmap.md) §4 | The full run; TB2 use; alternate models; key or quota changes |
| **D-06** | Stop investing in the Governor value function, the LLM curator and host-only graph node kinds; keep them, do not delete | **Accept** | [02](../02-current-architecture-audit.md) §6: unsupported weights, host-only, unused in runs | Deletion (needs Core 2.0 coordination) |
| **D-07** | Authority tiers for executable memory: Soft Guidance and Verified Procedure can be created by the runtime and the Experience pipeline; Hard Policy only by the host or user through existing Workflow / Approval / Sandbox / Tool Policy | **Accept as an invariant** | ADR-0023; Horon comparison [03](../03-reference-research.md) §2 | Any new permission system |

## Local research decisions

| ID | Decision | Status | Evidence | Reversal trigger |
|---|---|---|---|---|
| LD-01 | Index unit = one transcript message; display unit = the tool call with its result(s) ("exchange") | PROPOSED (H3 rejected on real data, R4) | EXP-001 §7.5 R4: exchange ties message on errors (tb2 MRR −0.015..+0.017 over five draws; omp 0.621 vs 0.613) and loses on commands (tb2 message better in 4 of 5 draws; omp 0.958 vs 0.866) | EXP-006 shows exchange display costs more bytes than it saves calls |
| LD-02 | Code-aware tokenizer on top of LC's tokenizer | EXPERIMENTALLY_SUPPORTED on synthetic code identifiers (L2); weak on real data | EXP-001 H4: synth CODE MRR 0.841 vs 0.585; tb2 CMD −0.044..+0.059 over five draws (R4) | A real query set where it loses |
| LD-03 | Embedding retrieval is not a primary retriever; at most a lane for paraphrase / cross-lingual | PROPOSED (H5 mixed, one model) | EXP-001 conclusion 3: lexical best on every real query type (tb2 R4: embed-exch MRR 0.657 / 0.339 / 0.549 vs raw 0.931 / 0.564 / 0.937 on ERR / CMD / NOTE); embedding helps only PARA/XLING | A code-trained embedding model tested under EXP-006 |
| LD-04 | Fusion by RRF (raw + embedding, or curated + raw) | REJECTED | EXP-001 H6; `hybrid-lc+raw` loses on both sides (§7.3, A1) | — |
| LD-05 | Global recency boost on the evidence lane | REJECTED; intent-gated reorder PROPOSED | EXP-001 R1 | EXP-006 intent rule |
| LD-06 | Push placement via hook feedback rather than a new `runtime_notice` row | PROPOSED | Code reading, [04](../04-target-architecture.md) §4.1 | EXP-002 shows `[hook]` text is not used |
| LD-07 | Experiment IDs as in [15](../15-implementation-roadmap.md) §2: an assigned ID is never renumbered or reused; new experiments take the next free ID (EXP-008, EXP-009 added 2026-12-01) | FROZEN for this program | — | — |
| LD-08 | Query mining strips runtime bookkeeping; one random stream per query type; methods ordered only on ≥ 3 query draws; thresholds chosen on a dev split | FROZEN for this program ([13](../13-experiment-methodology.md) §2–4) | EXP-001 §2.1 C1–C4: deadline numbers fingerprinted 40/40 tb2 error queries; a second draw moved MRR by up to 0.18 | — |
| LD-09 | No identical-repeat monitor (the 2/3 ladder of [04](../04-target-architecture.md) §4.2); the failure signature is kept as an identity for de-duplication, learning and belief revision *(amended 2026-12-02: not for push de-duplication, which uses the class, [06](../06-attention-architecture.md) §5.4 gate 3, EXP-008 dev run 1)* | Ladder REJECTED; signature PROTOTYPED, precision supported | [EXP-003](../experiments/EXP-003-repeated-failure-monitor.md) §7: 0/90 failed TB2 trials reach three identical failures; signature precision 0.957, exit status 0.733 | A loop definition at strategy level with measured precision, or model-in-loop runs (another model or harness) where identical failing repeats are frequent |

Revisions: 2026-12-01 first package; same day, D-01, D-02, LD-01..03 restated and LD-08 added after the EXP-001 challenge review (R4). The superseded evidence is kept in EXP-001 §10. Same day, after EXP-003: D-04 narrowed to the attention push, LD-07 restated, LD-09 added.
