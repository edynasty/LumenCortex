# Cognitive control plane

This document defines the target architecture for adaptive cognitive-mode routing, configurable model bindings, failure-aware reasoning, and long-horizon Context Graph governance in LumenCortex.

> **Status: Historical design and implementation record; not the current Go production contract.** This document preserves the earlier Node.js cognitive-control design and implementation details. Owner decision (2026-11-11): Go is the sole production Runtime; Node.js is historical reference only and is not a second production authority or a parity target. Current Go mainline provides only the capabilities confirmed by Go source and tests. In particular, Go Graph Governor Analyze / Plan / Validate is read-only, model Curator fails closed before provider invocation, and Graph Apply / Cortex Epoch execution are not claimed in Go main. The expanded Cognitive Core P0 candidate remains unmerged.

Related documents:

- [Architecture](../architecture/architecture.md)
- [Attention Light algorithm](../reference/attention-light-algorithm.md)
- [Agent runtime](../reference/agent-runtime.md)
- [Execution flow](../architecture/execution-flow.md)
- [ADR-0003 — Adaptive cognitive control plane](../adr/0003-adaptive-cognitive-control-plane.md)

## 1. Design goal

LumenCortex separates four concerns that must not be collapsed into one model:

1. **Decision judgment** — fast bounded judgments such as uncertainty, evidence sufficiency, likely task category, progress, and retrieval direction.
2. **Framework routing** — deterministic runtime authority that decides what the system does next, including whether deliberate Think is needed and how much reasoning effort to spend.
3. **Category model chains** — user-configurable ordered lists of generative models for different kinds of work.
4. **Long-horizon Cortex governance** — pruning, branching, promotion, canonicalization, summarization, tiering, and cognitive versioning.

The target components are:

| Component | Responsibility |
|---|---|
| Cognitive Kernel / Router | final deterministic routing, budgets, legality, Think decision, reasoning effort |
| Decision Layer | advisory bounded judgments from the always-on algorithm plus optional Jev/Laya-compatible System One or bounded generative Decision providers |
| Category Resolver | choose an ordered generative-model chain from the selected Category |
| Think | deliberate reasoning using the selected generative model and framework-selected effort |
| Graph Governor | long-horizon Context Graph maintenance |
| Cognitive Profile | configure Decision providers and Category model chains |

## 2. Core invariants

```text
Graph is Memory.
Light is Attention.
Decision is Judgment.
Think is Deliberation.
Category is Model Preference.
Governor is Cognitive Maintenance.
Agent is Execution.
```

The runtime follows these rules:

1. **The framework owns the final decision.**
2. Jev/Laya do not execute the task and do not directly decide that the runtime must Think.
3. Jev/Laya are Decision Layer implementations that return bounded judgments/signals to the framework.
4. Category configuration contains ordered **generative model chains** only; it does not need a `mode` field.
5. Category selection and Think effort are separate framework decisions.
6. Think effort is dynamic and framework-controlled.
7. A Category may contain multiple models. List order is explicit user preference.
8. Category models generate/reason/execute through the Agent runtime; Decision Layer models do not.
9. Models may propose judgments, strategies, or graph plans; deterministic runtime code owns legality, budgets, persistence, and durable mutation.
10. Durable graph mutation must preserve provenance and remain auditable through Cognitive Git.

## 3. Target control flow

```text
                        Current State
                             |
              +--------------+--------------+
              |                             |
              v                             v
       Runtime Metrics                Decision Layer
       deterministic              algorithm / Jev / Laya / bounded generative decision
              |                             |
              +--------------+--------------+
                             |
                             v
                    Cognitive Kernel
                    Framework Router
                             |
                +------------+------------+
                |                         |
                v                         v
          Category choice           Think decision
                                      + effort
                |                         |
                +------------+------------+
                             |
                             v
                    Category Resolver
                             |
                             v
                 Ordered Model Chain
                 [Model A, B, C, ...]
                             |
                             v
                 first eligible/healthy
                     generative model
                             |
                             v
                    Agent / Think / Tools
```

The Decision Layer is advisory.

The Cognitive Kernel consumes:

- deterministic runtime state,
- Decision Layer judgments,
- Progress Monitor state,
- Graph/Light state,
- Workflow constraints,
- provider health,
- current budgets.

It then makes the final routing decision.

## 4. Decision Layer

Decision Layer models are not task-execution models.

Typical questions are bounded and typed:

- what Category best describes the current work,
- whether evidence is sufficient,
- whether the current strategy is stuck,
- whether retrieval should become causal/historical/dependency-oriented,
- whether ambiguity is high,
- whether observed progress is meaningful.

### 4.1 DecisionProvider

```ts
interface DecisionProvider {
  decide(input: {
    state: DecisionState
    questions: TypedQuestion[]
    signal?: AbortSignal
  }): Promise<DecisionResult>
}
```

Possible implementations:

```text
DecisionProvider
├── AlgorithmDecisionProvider
├── JevDecisionProvider
├── LayaDecisionProvider
├── GenerativeDecisionProvider
└── other compatible decision model
```

Jev and Laya are interchangeable System One implementations of this layer, not entries in Category model chains. A normal generative model may also be wrapped as a bounded `GenerativeDecisionProvider` when a dedicated System One model is unavailable or when the user explicitly wants that route. It remains a Decision provider: it receives compressed state and typed questions, has no tools, and never executes the coding task.

Conceptually:

```text
D : compressed_state -> probability distributions / typed judgments
```

Example:

```json
{
  "category": {
    "general": 0.11,
    "deep": 0.38,
    "visual-engineering": 0.04,
    "research": 0.07,
    "ultrabrain": 0.40
  },
  "evidence_sufficient": 0.22,
  "stuck": 0.81,
  "retrieval": {
    "causal": 0.64,
    "historical": 0.12,
    "dependency": 0.24
  }
}
```

The framework may accept, override, or ignore these judgments.

### 4.2 Decision uncertainty

For a probability distribution `p` over `K` answers:

```text
normalized_entropy(p)
  = - sum_i p_i * log(p_i) / log(K)

margin(p)
  = p_top1 - p_top2
```

High entropy, low margin, conflicting answers, or unstable repeated judgments are themselves useful framework signals.

They are not task execution and are not direct commands to enter Think.

### 4.3 No Decision model is required

A deployment may use:

- algorithm only,
- Jev only,
- Laya only,
- bounded generative Decision provider only,
- Jev/Laya followed by one or more generative Decision fallbacks,
- multiple DecisionProviders,
- another compatible model.

The deterministic framework remains valid without Jev/Laya or any model-backed Decision provider. These are alternative decision routes, not semantic "degradation levels": availability, ordering, circuit state, and user configuration determine which optional route contributes signals, while the Algorithm DecisionProvider remains the framework baseline.

### 4.4 Bounded generative Decision fallback

A dedicated System One model is optional. The same Decision Layer can wrap a normal generative provider as a bounded judgment route:

```json
{
  "decision": {
    "policy": "first",
    "providers": [
      {
        "type": "laya",
        "baseURL": "http://127.0.0.1:8000"
      },
      {
        "type": "generative",
        "name": "decision-fallback",
        "provider": "deepseek",
        "model": "deepseek-flash",
        "reasoningEffort": "low",
        "maxTokens": 700
      }
    ]
  }
}
```

This does **not** put the model into the Category execution chain. The adapter:

- sends only bounded Decision state plus typed questions,
- supplies no tools and requests no task execution,
- requires strict structured JSON,
- rejects invalid choices/values,
- discounts self-reported choice confidence,
- shrinks scalar judgment scores toward uncertainty,
- participates in the same timeout/circuit/fallback path as Jev/Laya,
- still passes its signals through framework-owned Think and retrieval arbitration.

The Algorithm DecisionProvider is always computed independently. If every optional provider is unavailable, circuit-open, malformed, or omitted, the framework continues with the deterministic algorithmic judgment. Therefore `decision.providers` describes optional ordered judgment routes, not an execution-model failover list and not a required stack.

## 5. Category model chains

A Category describes a kind of generative work and provides an ordered model preference chain.

It does **not** contain `mode: fast/think`.

A minimal configuration is:

```yaml
cognition:
  decision:
    providers:
      - laya
      - jev

  categories:
    quick:
      description: small, bounded tasks with obvious local scope
      models:
        - provider/fast-general
        - provider/general

    general:
      default: true
      description: normal coding and reasoning work
      models:
        - provider/general
        - provider/strong

    deep:
      description: difficult multi-step reasoning and debugging
      models:
        - provider/strong
        - provider/general

    ultrabrain:
      description: exceptionally difficult reasoning or repeated failed strategies
      models:
        - provider/best-reasoning
        - provider/strong

    visual-engineering:
      description: UI, layout, visual implementation and interaction work
      models:
        - provider/visual-specialist
        - provider/general

    research:
      description: broad investigation, evidence gathering and synthesis
      models:
        - provider/research-specialist
        - provider/general
```

Jev and Laya are intentionally absent from `categories.*.models`.

## 6. Category selection

The framework selects a Category from current task/state.

Inputs may include:

- user request,
- current Goal,
- active Work Unit,
- repository context,
- failure history,
- Graph/Light evidence,
- Decision Layer Category distribution,
- previous Category and transition cost.

Built-in Category names may take inspiration from concise work-oriented taxonomies such as:

```text
quick
general
deep
ultrabrain
visual-engineering
research
writing
```

The built-in set should remain small. Users may add custom Categories with a short description and ordered model chain.

### 6.1 Multiple models in one Category

Multiple models are not a scoring problem.

For:

```yaml
deep:
  models:
    - provider/model-a
    - provider/model-b
    - provider/model-c
```

resolution is:

```text
model-a eligible and healthy
    -> model-a

model-a unavailable/incompatible
    -> model-b

model-b unavailable/incompatible
    -> model-c
```

If multiple entries are healthy, the first entry wins.

This makes model choice predictable and lets the user explicitly express preference.

### 6.2 Default Category

If Category classification is uncertain and no stronger framework rule applies:

```text
use category.default == true
```

There must be at most one effective default after configuration precedence is resolved.

### 6.3 Configuration precedence

```text
explicit run/project override
    > project configuration
    > user configuration
    > built-in defaults
```

User-defined Category chains may override built-in chains without changing framework code.

## 7. Runtime model telemetry

Users should not manually describe speed classes.

LumenCortex observes concrete provider/model behavior:

- time to first token,
- total latency,
- output tokens/second,
- tool-round latency,
- timeout/error rate.

A rolling EWMA or percentile summary may be retained.

By default, telemetry does **not** reorder a healthy Category chain. Explicit list order remains authoritative.

Telemetry is useful for:

- timeout selection,
- observability,
- detecting unhealthy routes,
- enforcing an explicit latency budget when one exists,
- future opt-in routing policies.

## 8. Framework Think decision

Think is a framework behavior, not a Category property and not a Jev/Laya command.

The Cognitive Kernel decides whether deliberate reasoning is warranted from runtime state.

Typical signals:

- task complexity,
- important unknowns,
- repeated equivalent failures,
- low progress,
- contradictory evidence,
- retrieval exhaustion,
- high-risk or hard-to-reverse actions,
- Decision Layer uncertainty,
- failed verification after plausible execution.

A target value-of-computation rule is:

```text
Think if:

E[deliberation_gain | state]
  > compute_cost
    + latency_cost
    + transition_cost
```

The first implementation may use deterministic thresholds and bounded heuristics.

A Category can influence model preference, but it does not itself force or disable Think.

## 9. Dynamic Think intensity

Once the framework chooses Think, it independently selects reasoning intensity.

```text
effort in {
  low,
  medium,
  high,
  max
}
```

or internally:

```text
e in [0, 1]
```

A target objective is:

```text
effort* = argmax_e [
    E[deliberation_gain | state, e]
    - lambda * compute_cost(e)
    - mu * latency(e)
]
```

A first implementation may estimate effort from:

```text
z
  = w1 * task_complexity
  + w2 * semantic_uncertainty
  + w3 * repeated_failure
  + w4 * contradiction_density
  + w5 * unknown_density
  + w6 * action_risk
  + w7 * retrieval_exhaustion

effort = discretize(sigmoid(z))
```

The selected generative-model adapter maps the abstract effort to what that provider supports:

- native reasoning-effort controls,
- reasoning/token budget,
- deliberate passes,
- hypothesis count,
- context budget,
- Contrarian review,
- focused Subagents,
- verification depth.

The Category does not need an effort range.

## 10. Think and execution models

Category chains contain normal generative models.

Those models may be used by:

- ordinary Agent execution,
- deliberate Think,
- planning,
- coding,
- review,
- research,
- other generative Work Units.

The distinction is runtime behavior:

```text
same configured model
    + ordinary Agent step
        -> normal generation/execution

same configured model
    + Think selected
        -> deliberate prompt/contract
        -> dynamic effort
        -> structured strategy/hypotheses
```

This keeps Category configuration simple while allowing the same model to serve different cognitive behaviors.

Think should normally return structured strategy/state rather than directly owning persistent graph mutation.

## 11. Progress Monitor and route transitions

Failure count alone is insufficient.

The Progress Monitor records:

- normalized failure signatures,
- repeated failure count,
- attempted strategies,
- verification outcomes,
- progress delta,
- retrieval coverage,
- unknowns,
- contradictions,
- repeated tool/action loops.

Example:

```json
{
  "signature": "hash(error + failing_test + stack_shape)",
  "count": 3,
  "first_step": 4,
  "last_step": 8,
  "attempted_strategies": [
    "edit foo.js",
    "edit bar.js"
  ]
}
```

Possible framework interpretation:

```text
execution_failure
    -> Algorithm / retry

retrieval_failure
    -> Fast + expanded Light

reasoning_failure
    -> Think

environment_failure
    -> Algorithm or targeted Think

unknown
    -> evidence gathering or Think
```

## 12. Work Units

Think may decompose a task into persistent Work Units, but Work Units never select models, providers, Categories, or reasoning effort.

```yaml
work_unit:
  id: repair-transaction
  goal: repair transaction bug
  risk: medium
  required_evidence:
    - production call path
  verification:
    - focused_reproduction
    - unit_test
```

The implemented Work Unit runtime provides:

- dependency ordering with cycle detection: a dependency gates completion, not work. A unit may be active while its dependencies are open, but completes only once each of them has completed. A failed dependency must be reopened and completed; a cancelled one never counts, so its dependents can only be cancelled. The gate reads status only; a completed dependency whose proof went stale is reported by the validity index ([context-evidence.md](../reference/context-evidence.md#validity-index)),
- `pending / active / blocked / verifying / completed / failed / cancelled` state,
- required-evidence gates,
- passed-verification gates,
- persistent Session storage,
- `work_unit_list / work_unit_create / work_unit_update` Agent tools,
- a final-answer gate while non-terminal Work Units remain.

The active Work Unit is included in cognitive routing state, while model selection remains entirely outside the Work Unit contract.

## 13. Provider health

Provider health is operational state, not cognitive competence.

For each configured model-backed route, the implemented shared health registry uses a lightweight circuit breaker:

```text
healthy
  -> repeated operational failures
  -> threshold reached
circuit open
  -> cooldown
  -> bounded probe becomes eligible
successful probe
  -> healthy
```

Current defaults are three consecutive failures and a 30-second cooldown; both are configurable.

Operational failures include:

- timeout,
- provider unavailable,
- authentication failure,
- malformed protocol response,
- incompatible schema.

Semantic uncertainty is different.

A healthy DecisionProvider that returns uncertain probabilities is still healthy. Semantic uncertainty never increments the operational failure circuit.

## 14. Graph Governor

### 14.1 Role

Graph Governor is a separate long-horizon subsystem.

Think optimizes the current task.

Graph Governor optimizes the durable Cortex across tasks and sessions.

Its configured model may be different from Think.

A conceptual objective is:

```text
maximize:
    retrievability
  + consistency
  + compression
  + future_utility
  + provenance_preservation

minimize:
    maintenance_cost
  + duplication
  + stale_structure
  + retrieval_noise
```

### 14.2 Internal decomposition

```text
Graph Governor
├── Analyzer
│   deterministic metrics and candidate generation
├── Curator
│   configured semantic model
├── Planner
│   GraphMutationPlan generation
├── Validator
│   deterministic invariant checks
└── Executor
    graph + Cognitive Git operations
```

The Governor model never writes durable graph state directly. The implemented Curator receives a bounded candidate summary and returns JSON `GraphMutationPlan`; deterministic validation remains the mandatory gate before execution.

### 14.3 Governance operations

The Governor may propose:

- **prune/tier** — hot -> warm -> cold -> archive,
- **branch** — preserve competing hypotheses,
- **promote** — create higher-level abstractions,
- **merge/canonicalize** — identify aliases/duplicates without erasing provenance,
- **reweight** — propose relation-weight changes,
- **summarize** — create structured global Cortex summaries,
- **epoch/version** — create a cognitive version boundary after major reorganization.

Deletion should be rare. Archival, tiering, and provenance-preserving canonicalization are preferred.

The implemented semantic executor is opt-in (`lcx governor apply ... --semantic`):

- canonicalization keeps every alias node, adds `canonicalNodeId`, and creates a `canonicalizes` edge,
- branch creates an abstraction that preserves both competing nodes rather than selecting a winner,
- global promotion creates a higher-level abstraction and `abstracts` edges while retaining all children,
- safe apply without `--semantic` defers these semantic operations.

### 14.4 Storage tiers and safe compaction

SQLite schema v2 adds `graph_node_storage` with indexed:

- `hot / warm / cold` tier,
- last-access time,
- tier-change time,
- archive time,
- derived-cache compaction time,
- access count.

Attention selections update access telemetry without changing the graph revision. Tier changes remain normal graph metadata mutations and therefore remain Cognitive-Git versioned.

`lcx governor compact` only removes derived FTS5/symbol/search rows for retained cold+archived candidates. It does **not** delete Context Graph nodes. Reproduced/runtime evidence is excluded from GC candidates. Cognitive deletion, if introduced later, must remain an explicit graph mutation rather than an out-of-band SQL delete.

## 15. Global Cortex summary

Governor summaries should be structured graph state, not only prose.

```yaml
cortex_state:
  major_concepts: []
  active_projects: []
  current_architecture: []
  unresolved_conflicts: []
  stale_regions: []
  high_value_nodes: []
  redundant_clusters: []
  emerging_patterns: []
  candidate_promotions: []
```

These summaries may become high-level graph nodes so Attention Light can retrieve global structure cheaply.

## 16. Graph metrics for governance

The Analyzer should narrow the search space before semantic model judgment.

Useful signals:

- activation frequency,
- retrieval contribution,
- recency,
- evidence grade,
- trust zone,
- structural centrality,
- contradiction density,
- cluster density,
- duplicate similarity,
- stale ratio,
- abstraction coverage,
- retrieval hit rate.

A simple node-value model:

```text
Value(node)
  = a * activation_frequency
  + b * retrieval_contribution
  + c * structural_centrality
  + d * evidence_quality
  - e * staleness
```

Low-value nodes become prune/tier candidates, not automatic deletion targets.

## 17. Branching and conflict

For two graph regions `C1` and `C2`:

```text
Conflict(C1, C2)
  = weighted_contradiction_edges(C1, C2)
    / weighted_cross_edges(C1, C2)
```

A high score means “consider a cognitive branch”, not “branch automatically”.

The Governor should distinguish:

- genuinely competing hypotheses,
- historical phase changes,
- alias/duplicate confusion,
- bad ingestion,
- temporary stale evidence.

## 18. Promotion and compression

Local Active Promotion remains task-local.

Governor adds global promotion across sessions.

An MDL-style target:

```text
PromotionGain
  = Cost(children)
    - (
        Cost(abstraction)
        + Cost(references)
        + InformationLoss
      )
```

Promotion is attractive when it reduces cognitive description cost without destroying drill-down to evidence.

## 19. Cortex Epochs

Cognitive Git versions ordinary graph mutations.

A **Cortex Epoch** represents larger semantic reorganization.

Possible triggers:

- large-scale stale abstractions,
- major architecture changes,
- accumulated canonicalization,
- persistent retrieval degradation,
- graph density beyond configured limits,
- hot/warm/cold restructuring.

An epoch records:

- source Cognitive Git commit,
- Governor plan,
- validation report,
- structural metrics before/after,
- resulting root abstractions,
- rollback target.

Epoch creation is implemented as a normal Cognitive Git mutation. An epoch creates a durable `cortex-epoch` abstraction recording source commit, rollback target, reasons, and structural metrics before/after. The same governance mutations and epoch marker are committed together, so `lcx revert <epoch-commit>` reverses the epoch through the existing Cognitive Git diff mechanism.

## 20. Relationship to Attention Light

Attention Light remains a deterministic graph-selection engine.

A configured DecisionProvider in the Decision Layer may produce a bounded Attention policy signal:

```text
pi_t = DecisionProvider(compressed_state_t)
```

Attention propagation may then become policy-conditioned:

```text
activation_next
  = activation_current
    * edge_weight(pi_t)
    * direction_weight
    * decay(pi_t)
    * reliability
    * relevance
```

The framework decides whether and how to use that signal.

The configured DecisionProvider supplies bounded policy judgment only.

Attention Light performs the actual graph search.

Deployments without Jev/Laya or any model-backed DecisionProvider remain valid because deterministic Attention and algorithmic decision paths remain independently usable.

## 21. Status

| Capability | Status |
|---|---|
| Current deterministic Attention Light | Implemented |
| Current Active Promotion | Implemented |
| Cognitive Git | Implemented |
| Cognitive Profile / Category model chains | Implemented baseline |
| Framework Cognitive Router | Implemented baseline with confidence-gated and relation-applicability-constrained retrieval arbitration |
| DecisionProvider interface | Implemented |
| Bounded generative Decision fallback | Implemented in Node + Go; strict structured output, confidence discount, circuit/fallback integration |
| Jev decision provider | Implemented HTTP adapter; live credentialed Jev validation still needed |
| Laya decision provider | Implemented Jev-compatible HTTP adapter; local live validation still needed |
| Think provider contract | Implemented baseline; existing generative provider contract plus cognitive policy prompt |
| Provider-specific Think-effort adapters | Implemented baseline for OpenRouter, Groq and DeepSeek; generic endpoints remain provider-default |
| Dynamic Think effort policy | Implemented baseline |
| External routing calibration contract | Implemented: canonical unlabeled prompt generator + external JSON/JSONL scorer + captured DeepSeek V4.1 Flash 12/12 calibration artifact |
| Progress Monitor / failure signatures | Implemented |
| Work Unit structure/runtime | Implemented baseline |
| Category classifier + deterministic chain resolver | Implemented baseline |
| Automatic model-speed telemetry | Implemented baseline (EWMA total latency/failure counts) |
| Provider health / circuit breaker | Implemented baseline for Decision and Category routes |
| Graph Governor Analyzer | Implemented baseline |
| Graph Governor Curator/Planner | Implemented baseline with separately configured generative provider |
| Graph mutation validator | Implemented baseline |
| Governor branch/global promotion | Implemented baseline, provenance-preserving |
| Hot/warm/cold graph tiers | Partial: indexed SQLite storage metadata/access telemetry + derived-cache compaction implemented; separate physical stores are not |
| Global canonicalization | Implemented baseline with alias preservation and `canonicalizes` relation |
| Cortex Epochs | Implemented baseline and reversible through Cognitive Git |
| Go control-plane parity | Implemented baseline: Router, System One + bounded generative Decision routes, confidence/relation-constrained retrieval arbitration, Category chains, Think effort, circuit breaker, Work Units, shared profile; Governor Analyze/Plan/Validate is read-only |
| Go Governor graph mutation/executor | Planned; Node remains the sole mutation authority |

Implemented baseline sequence:

```text
1. DecisionProvider + algorithmic decision path
2. Laya/Jev-compatible System One HTTP adapters
3. bounded generative DecisionProvider fallback
4. Cognitive Profile / ordered Category model chains
4. Category classifier + deterministic chain resolver
5. Progress Monitor + failure signatures
6. Framework Think decision + dynamic Think effort
7. Session-level model latency telemetry
8. Graph Governor Analyzer
9. Graph Governor plan validation + safe tier/archive executor
```

Next control-plane work:

```text
1. live Jev/Laya endpoint validation and broader multi-model calibration; one local DeepSeek V4.1 Flash canonical-prompt calibration is captured at 12/12
2. broader provider-specific reasoning-control adapters
3. use storage access/recency telemetry in Governor tier recommendations
4. physical data-plane hot/warm/cold separation only if profiling justifies it
5. explicit cognitive deletion/retention policy built on Cognitive Git, never raw SQL deletion
6. Go Graph Governor executor / Cognitive Graph mutation parity after a single shared transaction authority is defined
```

The deterministic Algorithm and Attention paths must remain independently usable throughout the migration.


### Retrieval policy timing

The cognitive Router may choose `associative` in addition to lexical/dependency/causal/historical directions. The Node Agent does not recursively re-run retrieval after making that decision in the same reasoning step. Instead, it persists a bounded `nextRetrievalMode`; the next Agent turn applies that mode when constructing context. Session resume preserves this field.

`associative` selects bounded Personalized PageRank. `dependency`, `causal`, and `historical` select bounded deterministic weighted-Attention profiles with fixed relation/lifecycle overrides; `lexical` preserves the default weighted path. `hybrid` is an optional async path that fuses symbol/FTS and configured embedding exact-cosine ranks through RRF before normal Attention. Unknown labels fall back to `weighted`.


### Optional embedding controller configuration

Embedding recall is explicitly opt-in in the shared cognition profile:

```json
{
  "retrieval": {
    "embeddings": {
      "enabled": true,
      "provider": "generic",
      "model": "your-embedding-model",
      "baseURL": "http://127.0.0.1:11434/v1",
      "batchSize": 32,
      "candidateLimit": 64,
      "rrfK": 60,
      "lexicalWeight": 1,
      "semanticWeight": 1
    }
  }
}
```

The Node runtime consumes this configuration. The Go profile parser accepts the same fields for configuration compatibility, but Go embedding/Hybrid execution is not currently claimed as implemented.


## Graph Governor scheduler

The Governor remains separate from Think and from Jev/Laya. The Node reference runtime now has an opt-in scheduler that decides **when to ask the existing Governor to produce a plan**.

The scheduler is deliberately non-destructive:

```text
completed Agent run
        ↓
revision-delta gate
        ↓
cooldown gate
        ↓
global Analyzer
        ↓
governance pressure?
   no ───────→ persist check state only
   yes
        ↓
deterministic safe plan
or explicitly enabled Curator
        ↓
Validator
        ↓
persist one pending plan + journal
        ↓
explicit apply / dry-run / clear
```

The scheduler uses graph revision rather than individual node counts for change gating. Current pressure signals include:

- Cortex Epoch recommendation,
- archive-candidate backlog,
- canonicalization backlog,
- competing-branch backlog,
- global-promotion backlog,
- hot/warm/cold tier drift.

A pending plan records the graph revision on which it was produced. If the graph revision changes before application, application fails closed with `GOVERNOR_PLAN_STALE`; the plan must be regenerated.

The scheduler does **not** silently invoke the semantic Curator. `useCurator` defaults to false and must be explicitly enabled under `governor.scheduler`. This keeps Governor-model cost independent from Think-model cost.

By default, scheduling does not mutate the graph. An explicit `governor.scheduler.autoApplySafe=true` option can auto-apply **only deterministic safe-plan tier/archive mutations** after a dry-run preview confirms real safe changes. If Curator is enabled, or if the useful work is semantic branch/canonicalize/promotion/Epoch work, the plan remains pending and requires explicit application.

```json
{
  "governor": {
    "scheduler": {
      "enabled": true,
      "useCurator": false,
      "autoApplySafe": false
    }
  }
}
```

```bash
lcx governor scheduler status
lcx governor scheduler run --force
lcx governor scheduler apply --dry-run
lcx governor scheduler apply --yes
lcx governor scheduler apply --semantic --epoch --yes
lcx governor scheduler clear --yes
```

When enabled in the cognition profile, the standard Node Agent harness runs one scheduler evaluation after a successfully completed Agent run and after task cognition has been recorded. Interrupted, max-step, and waiting-gate runs do not trigger global governance. Safe auto-apply never turns on implicitly and is suppressed for Curator-backed plans.


### External routing calibration contract

The routing benchmark exposes the same canonical Category/Think/retrieval rubric used by the runtime Decision Layer. This avoids maintaining a separate hand-written prompt for model calibration.

```bash
lcx cognition benchmark --prompt
lcx cognition benchmark --prompt --ids quick-readme-typo,deep-concurrency-root-cause
lcx cognition benchmark --predictions predictions.jsonl --strict --json
```

Retrieval arbitration remains framework-owned even when a model supplies a choice:

- explicit deterministic dependency/causal/historical cues take precedence,
- model escalation from lexical to dependency/causal/historical must be both high-confidence and semantically applicable to the task state,
- associative/hybrid require a higher confidence threshold,
- repeated failure or graph contradiction may make causal retrieval applicable,
- task difficulty by itself never implies a more expensive retrieval operator.

On 2026-09-26 a local OMP run using `local/deepseek-v4.1-flash`, low OMP thinking, and the canonical unlabeled prompt scored 12/12 on the current fixture. The captured predictions are versioned under `benchmarks/predictions/`. This is a calibration sample, not a Jev/Laya live-endpoint result and not a full coding-agent proof.
