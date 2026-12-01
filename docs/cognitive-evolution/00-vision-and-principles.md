# 00 — Vision and principles

- **Status:** PROPOSED (program rules), revised by evidence. Date 2026-12-01.
- **Scope:** why LumenCortex has a cognitive architecture, what counts as progress, and the rules every design in this tree follows.

## 1. Vision

LumenCortex is not meant to be another tool-calling loop. The Harness and Runtime are the substrate; the product goal is an agent that, over weeks of work in one workspace,

1. **remembers what happened** and can show the original record (memory);
2. **notices the right record at the moment it matters**, not only when it thinks to ask (attention);
3. **decides from evidence** it can point to, and knows which of its statements are unverified (reasoning);
4. **gets better at recurring work** by reusing what was checked to work, and by not repeating what failed (learning);
5. **detects error, conflict and uncertainty** in its own state (metacognition, belief revision);
6. **finishes long tasks reliably** because the above keep it on track.

Each item is a behaviour of the running agent, measurable in its transcripts. None of them is a module count.

## 2. What the Framework can and cannot do

The model's weights are frozen, its reasoning is private and its self-reports are not reliable evidence ([01](01-theoretical-foundations.md) §3.9, P1). The Framework therefore works only with what it can observe and verify: messages, tool calls, tool results, check outcomes, workspace state, explicit decisions and their sources. It does not read hidden reasoning, does not implement general human reasoning, and does not treat model-written text as evidence.

The levers the Framework has are few and concrete:

| Lever | Example |
|---|---|
| What is stored and how it is addressed | Visible transcript, notes with citations, locators |
| What is retrieved, ranked or withheld | Recall lanes, abstention |
| What enters the prompt, where, and at what byte cost | Task State block, a bounded triggered note |
| Which runtime events cause any of the above | Error result, repeated failure, user correction |
| Which checks gate claims and completion | Required checks, claims, verification |
| Which authority a lesson can have | Soft guidance, verified procedure, host policy |

A cognitive mechanism that does not move one of these levers changes nothing measurable and does not belong in LC (P8).

## 3. Principles

The ten cross-cutting principles are derived in [01](01-theoretical-foundations.md) §5 with their evidence grade; summarized:

| # | Principle | Status |
|---|---|---|
| P1 | External grounding over self-report: monitors trigger on runtime facts | EXPERIMENTALLY_SUPPORTED (external, C) |
| P2 | Raw episodes are the evidence base; abstractions are derived, cited and revisable | EXPERIMENTALLY_SUPPORTED for retrieval (EXP-001); PROPOSED for promotion |
| P3 | Retrieve at the moment of need, driven by runtime signals | HYPOTHESIS (EXP-002, EXP-003) |
| P4 | Bound the working state; price every injected byte | HYPOTHESIS |
| P5 | Need is not truth: a score may order, cap or abstain, never validate | PROPOSED invariant (ADR-0023) |
| P6 | Abstain instead of returning weak matches | EXPERIMENTALLY_SUPPORTED as a requirement (EXP-001, directional); the lexical signal is weak (R4) and never licenses a push alone |
| P7 | Small k for guidance, larger k for evidence | EXPERIMENTALLY_SUPPORTED (external, C) |
| P8 | No brain simulation for its own sake: a theory enters only with a mechanism, a metric and a falsifier | FROZEN for this program |
| P9 | Learning is check-gated, append-only and audited | PROPOSED |
| P10 | Substrate drift (model change) is a first-class hazard | HYPOTHESIS |

Program rules that are not cognitive claims:

- **One loop, one authority.** Everything runs on the existing Engine, Agent Loop, Session Store and Harness. No second agent loop, no second permission system, no separate memory database (task brief §11; [14](14-core-2.0-integration.md)).
- **The model proposes; the Framework or the host decides.** No memory, score or lesson can raise its own authority (ADR-0023; [11](11-executable-memory.md) when written).
- **Design, prototype, experiment, revise.** Every core design states its falsifier and the experiment that tests it; a rejected hypothesis is kept with its evidence ([13](13-experiment-methodology.md)).
- **Experiment success is not a production freeze.** PROTOTYPED and EXPERIMENTALLY_SUPPORTED designs stay off every production path until a FROZEN decision and the Core 2.0 integration in [14](14-core-2.0-integration.md).
- **Fewer mechanisms, used, beat more mechanisms, dormant.** The audit found four tool-gated feature groups with no use in ordinary runs ([02](02-current-architecture-audit.md) §4); the default answer to "add a memory type" is no.

## 4. Status vocabulary

| Status | Meaning |
|---|---|
| RESEARCHING | Collecting theory and evidence; no design claim |
| HYPOTHESIS | Design claim with a falsifier, not yet tested |
| PROTOTYPED | Runs as research code under `internal/cogevo`; not on any production path |
| EXPERIMENTALLY_SUPPORTED | An experiment in `experiments/` failed to falsify it, at the stated level (mechanism offline, or task with a model) |
| REJECTED | An experiment or analysis falsified it; evidence kept |
| PROPOSED | Recommended design, awaiting the evidence or decision named with it |
| FROZEN | Owner-approved design ready for production integration |

## 5. Non-goals

- Reproducing Claude Code, OMP, Codex or Horon features for parity.
- Claiming task-level benefit from offline mechanism results.
- Using paid model runs or formal TB2 without an approved protocol and budget.
- Changing the Stable Host Contract v1 or other frozen Core 2.0 decisions.
