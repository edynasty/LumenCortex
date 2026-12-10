# Runtime reliability: local candidate, gates on hold

**CORE_RUNTIME_REMEDIATION_EVIDENCE_HOLD**. This is an implementation handoff, not an independent verdict.

| Identity | Value |
|---|---|
| Native implementation worker | gpt-6.2-astra; reasoning effort ultra |
| Dedicated local branch | fix/core-runtime-reliability-astra-20261210 |
| Source + permanent tests | 058e1e2b41952e8f30125f30654cc619685c6c09 |
| Source tree | 6832c9749dfe884750802074cc08fbb92be0c06e |
| Parent (unchanged published D5) | d7711826c91ff487d1f6d6e4ca9d99aecf95159b |
| Parent tree | 6929ad6ab11093dbab2f3cde7bb6219fda645eb8 |
| D5 reviewed candidate / underlying production | cac6b671d12e4ce31c1615b0c560662632e0c0d0 / 1d19e3df5edca8848ed7d62f520f52c92b1b14f8 |
| HP2 anchor (not integrated) | 604db79988d06eabe055a69958cd40dfa9d00e5a |
| Main (unchanged) | 955e3f2a5cdd25088c7660c09d31521c3739d421 |

**Three different verdicts.** R1 is corrected in this local candidate and demonstrated by deterministic baseline RED/candidate GREEN. R2 and R3 show historical exhaustion of the **package** budget, not a demonstrated hang in the final fixture. R3 additionally had one genuine R1 assertion failure and no reported race detector finding. No scheduling, timeout, Cognitive, pruning, D5/catalog, API or database schema change was made.

The four closed D5 findings and six earlier engineering closures are carried forward from the verified adjudication. The three named D5 preservation checks passed in both modes. This is not a new independent D5 certification.

**Not run:** both unfiltered Runtime suites, full repository Normal/Race, Hosted CI and native Linux/Windows. The exact Runtime package includes a separate historical adversarial replay outside this execution scope. Its exclusion cannot be called an unfiltered PASS. The branch is local; **no push was attempted** because the owner's gating condition was not met. No release, merge, external review dispatch, paid request, or deployment was made.

See REMAINING_GATES.json (12 verdicts), TEST_RECEIPT.json (commands and per-test outcomes), the unchanged historical raw file references, and individually hashed supporting files. The evidence-only successor's identity and source/evidence parity are emitted by clean Git-object export in the detached local freeze receipt; a commit cannot embed its own hash.
