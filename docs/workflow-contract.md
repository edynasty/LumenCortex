# Workflow Contract

The Workflow Contract is LumenCortex's deterministic task-control layer.

It answers:

> What stage is the task in, which actions are legal, what evidence changes state, and what must be proven before the Agent may finish?

It is deliberately separate from the Cognitive Graph.

## Relationship to cognition

<p align="center">
  <img src="assets/architecture/workflow-cognitive-dual-plane.png" alt="Workflow and Cognitive Graph dual control plane" width="100%">
</p>

_Maintainable topology source: [`diagrams/workflow-cognitive-dual-plane.mmd`](diagrams/workflow-cognitive-dual-plane.mmd)._

Workflow is not long-term semantic memory. Cognitive memory is not an authorization engine.

## Quick start

Choose a short, reproducibly failing test. The [example](../examples/workflows/verified-code-fix.json)
expects `bash scripts/test.sh` to exit 1 for failure and 0 for success. Adapt the description and both
exact command comparisons to your project **before** starting. Use an isolated, trusted workspace:
`full` permits arbitrary shell execution. The command comparisons select evidence, not an execution sandbox.

```bash
LCX_POLICY=full LCX_MAX_MODEL_REQUESTS=16 LCX_DEADLINE=10m \
  LCX_WORKFLOW=examples/workflows/verified-code-fix.json \
  lcx-go agent "Repair the failing test and report the verification result"
```

The Go CLI reads `LCX_WORKFLOW` on start. Inspect the result's `status` and `workflow` or use
`Engine.SessionWorkflow`. Approval and resume are separate operations. For example, **only** if the
baseline passed unexpectedly and the failing setup has been restored:

```bash
lcx-go approve SESSION_ID retry-baseline NAME
LCX_POLICY=full LCX_MAX_MODEL_REQUESTS=16 LCX_DEADLINE=10m lcx-go resume SESSION_ID
```

Resume uses the stored contract. Limits apply per run; do not automatically restart a run that hit a limit.

## Schema

Top level:

```json
{
  "version": 1,
  "id": "verified-code-fix",
  "title": "Verified code repair",
  "entry": "diagnose",
  "facts": {},
  "actions": {}
}
```

### Top-level fields

| Field | Required | Meaning |
|---|---:|---|
| `version` | no | defaults to 1; unsupported versions fail |
| `id` | yes | stable Workflow identity |
| `title` | no | display title; defaults to id |
| `entry` | no | first Action; defaults to first Action key |
| `facts` | no | initial deterministic state |
| `actions` | yes | map of Action ID to Action definition |

## Action

```json
{
  "title": "Independent verification",
  "description": "Run the relevant tests.",
  "terminal": true,
  "allowedTools": ["read_file", "bash"],
  "requires": { "fact": "implementation.changed", "equals": true },
  "outcomes": [],
  "routes": [],
  "gates": [],
  "completeWhen": { "fact": "tests.passed", "equals": true }
}
```

| Field | Meaning |
|---|---|
| `title` | display title |
| `description` | human/model guidance |
| `terminal` | this Action may finish the Workflow |
| `allowedTools` | tools visible and executable in this Action; `null` adds no restriction, `[]` denies all tools |
| `requires` | precondition for entering this Action |
| `outcomes` | tool-result rules that write Facts |
| `routes` | conditional next Action choices |
| `gates` | condition or human gates |
| `completeWhen` | evidence required for Action completion |

## Outcome

Outcome example:

```json
{
  "id": "tests-pass",
  "when": {
    "all": [
      { "tool": "bash", "ok": true },
      { "arg": "command", "equals": "bash scripts/test.sh" },
      { "result": "exitCode", "equals": 0 }
    ]
  },
  "set": {
    "tests.passed": true
  }
}
```

An Outcome:

1. observes the current tool, arguments, wrapper result, and parsed tool content,
2. evaluates `when`,
3. writes each dotted Fact path in `set`,
4. records provenance in `factSources`.

Refused and interrupted calls cannot write facts. An executed command that fails can still supply
failure evidence. A call later in the same batch must obey the new action, including a human pause.

## Route

```json
{
  "to": "verify",
  "when": { "fact": "implementation.changed", "equals": true }
}
```

When the current Action is satisfied, the first matching Route is selected.

Routes are deterministic and ordered.

Automatic Route transitions are bounded. A cycle that keeps transitioning without external progress fails closed.

## Gates

### Condition Gate

```json
{
  "id": "quality",
  "type": "condition",
  "title": "Quality checks passed",
  "condition": {
    "fact": "quality.passed",
    "equals": true
  }
}
```

### Human Gate

```json
{
  "id": "release-approval",
  "type": "human",
  "title": "Approve release"
}
```

A Human Gate defaults to the Fact path:

```text
gates.release-approval
```

The fact must have a matching **human** decision for this action and gate. Initial values, tool writes,
a missing fact (even for `equals: null`) and approvals for other actions do not count. Re-entering an
action or replacing the approved value, its parent or a child requires fresh approval. Resuming the same
visit preserves its approval. Within an action, gate IDs must be unique and human fact paths cannot overlap.
Use a condition gate for an ordinary fact predicate.

## Condition DSL

Logical operators:

- `all`,
- `any`,
- `not`.

Selectors:

- `fact`,
- `tool`,
- `ok`,
- `mutatesWorkspace`,
- `arg`,
- `result`.

Comparators:

- `equals`,
- `notEquals`,
- `exists`,
- `contains`,
- `matches`,
- `in`,
- `gt`,
- `gte`,
- `lt`,
- `lte`.

Use one logical operator per object, with no sibling keys. `all` and `any` need a non-empty
array of conditions. Only outcome `when` has a live tool observation. In `requires`, route `when`,
condition gates and `completeWhen`, test the **facts** written by outcomes instead.

A path selector accepts at most one comparator. For example, use
`{"all":[{"fact":"score","gte":90},{"fact":"score","lte":100}]}` to require both bounds.
`ok`, `mutatesWorkspace` and `exists` take booleans. A single `set` cannot write both a fact
and one of its descendants. These rules are checked on load and restore; ambiguous contracts
that used to ignore part of a condition are rejected, not reinterpreted. Start a new session
with the corrected definition rather than replacing a stored contract.

### Selector semantics

#### `tool`

Matches the tool name.

```json
{ "tool": "bash" }
```

May also be an array.

#### `ok`

Matches the LumenCortex tool wrapper success flag.

A successful job submission is not a test pass. For a foreground test, require the expected command,
`ok: true` and `exitCode: 0` together.

#### `mutatesWorkspace`

Boolean from the runtime wrapper, not the tool's content. File edits use the write receipt; a preview or
no-op is not a write. For other tools the flag may mean a change **cannot be ruled out**. A failed call
can have effects too. Pair this selector with a named editing tool and `ok: true` when requiring a repair.

#### `arg`

Reads a dotted path from tool arguments.

```json
{ "arg": "command", "contains": "test" }
```

#### `result`

Reads a dotted path from parsed tool content first, then wrapper result metadata.

```json
{ "result": "exitCode", "equals": 0 }
```

For `result`, `arg` and `fact`, missing values do not satisfy comparisons, including `notEquals`.
Use `exists: false` to match a missing or null value; `equals: null` requires an explicit null.
A background job ID without an exit code is neither a passing nor a failing test.

#### `fact`

Reads deterministic Workflow state.

```json
{ "fact": "tests.passed", "equals": true }
```

## Runtime order

For every tool call:

```text
check tool legality
      ↓
execute tool
      ↓
record cognitive observation
      ↓
evaluate current Action Outcomes
      ↓
write Facts + provenance
      ↓
evaluate completion / Routes / Gates
      ↓
possibly change current Action
      ↓
next tool call is checked against new Action
```

The last line is important for multi-tool assistant turns.

## Completion semantics

A final model answer is accepted only if:

```text
current Action.terminal == true
AND current Action completion is satisfied
AND every Gate is satisfied
```

Otherwise LumenCortex persists the premature answer, emits `workflow.blocked_final`, appends a corrective runtime message, and continues.

Before each request, Core checks whether the **current** action can still obtain evidence. A
non-terminal action without routes or an action with no usable fact writer ends the run as
`failed/config` without another model request (including the auto-effort judge). The same applies
when the current facts and possible writes cannot satisfy `completeWhen`, a condition gate or
any eligible route. For example, recording `inspected` by reading a script cannot supply `passed`
when only a forbidden `bash` call can set it. Resume with the required authorized tools to
continue from the stored action. The check allows chains of writes and treats uncertain tool
results, overlapping paths and combinations of facts conservatively. It cannot certify success or
prove that later actions are reachable. A satisfied terminal action may report without tools.

A human pause needs no extra step. Even if the last permitted step reaches it, the run returns
`waiting_gate`, not `max_steps`. A top-level run keeps its background jobs. Queued inputs remain
for the next step after approval; the pause does not approve anything or start another request.
`apply_experience` reports its inner tools, not the wrapper. `use_extension` needs at least one
permitted method even to describe an extension; calls are observed under the method name.

## Persistence

Workflow state is persisted in the session's versioned Task State.

Conceptual snapshot:

```json
{
  "version": 1,
  "definition": {},
  "currentAction": "verify",
  "facts": {},
  "factSources": {},
  "history": [],
  "status": "running"
}
```

Statuses include:

- `running`,
- `waiting_gate`,
- `blocked`,
- `ready_to_finish`.

The session has its own status. Reaching the step cap ends the run as `interrupted` with cause `max_steps`.

## Definition drift protection

The original Workflow definition is persisted with the Session.

When resuming, supplying a different definition is rejected.

This prevents an in-progress task from silently changing its completion contract.

## Fact path safety

Dotted paths reject:

- `__proto__`,
- `prototype`,
- `constructor`.

This prevents prototype-pollution-style state paths.

## Example coding contract

The repository includes:

`examples/workflows/verified-code-fix.json`

Use this template for a short **foreground** regression test. Set `timeout_sec` and `yield_sec` to 60
so a slow command times out instead of automatically moving into the background. A timeout, denial,
job submission or unrelated command is not a verdict. The template does not certify background results.

- Baseline fails → edit → run the same test. A failed retest returns to repair and requires another write.
  Repair keeps `bash` because `read_output` requires it. Inspect `middle.handle` for truncated diagnostics;
  rerunning a command during repair does not replace an editing tool's write receipt.
- Baseline passes without an edit → `waiting_gate` (`retry-baseline`), not a claim that a fix was made.
- Retest passes → `report` with no tools. The agent can answer but cannot keep editing. Other required
  checks and host gates still apply. Use approved required checks for authoritative acceptance; the
  example does not protect a project-owned test script from edits or verify its coverage.

For unattended work, stop at verified acceptance unless the task also names an optimization target.
Then compare against the verified baseline, keep only measured gains that still pass the checks, and
stop on no improvement or budget exhaustion. This template does not start a post-acceptance loop.

## What Workflow should not contain

Do not put into Workflow Facts:

- large source files,
- long model reasoning,
- semantic memory,
- every tool output,
- repository knowledge.

Those belong in the Cognitive Graph, Session messages, or tool observations.

Workflow Facts should remain compact deterministic task state.
