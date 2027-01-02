# Go providers

The Go runtime supports three wire protocols and a dispatcher that selects one per
catalog provider:

```text
github.com/edynasty/LumenCortex/provider          # dispatcher: FromModel, Options
github.com/edynasty/LumenCortex/provider/openai    # Chat Completions and native Responses
github.com/edynasty/LumenCortex/provider/anthropic # Anthropic Messages
```

`provider.FromModel(m, provider.Options{})` is the Engine's default `ProviderFactory`: it reads the
provider's `package` from `lumencortex.yaml` and builds the matching adapter. `openai-compatible`
(absent, empty and the legacy ids included) selects the chat-completions client for OpenAI-compatible
gateways, local vLLM servers and compatible providers; `openai-responses` selects the native
Responses client; `anthropic-messages` selects the Anthropic
Messages client. Any other package value is refused by `config` (schema and `NormalizePackage`)
and by the dispatcher.

## Runtime properties

The provider is designed for long-running agent sessions:

- reuses a caller-supplied or shared `http.Client`,
- uses SSE streaming by default via the single shared bounded WHATWG SSE framer (`provider/internal/sse`),
- validates HTTP `Content-Type` separately from body shape on 2xx responses (wrong/missing/malformed headers produce dedicated diagnostics; mislabeled non-SSE bodies never silently succeed),
- bounds the raw/assembled response size and enforces non-resettable post-terminal streaming bounds (OpenAI `1500ms`/`64 KiB` post-`finish_reason` grace for trailing usage-only `choices: []` chunks and pre-terminal errors while rejecting any subsequent non-empty `choices` with `POST_FINISH_NON_EMPTY_CHOICES`, plus `250ms`/`4 KiB` post-terminal EOF drain in both OpenAI and Anthropic, counting bytes already buffered by the framer; parent cancellation stays authoritative and cap-success never flushes a partial frame or executes incomplete tool calls),
- supports cancellation through `context.Context`,
- makes one HTTP attempt per `Complete`: the agent loop owns retrying (below),
- reports the provider's `retry-after-ms` / `Retry-After` (seconds or HTTP date, at most a day) without sleeping,
- assembles streamed function/tool calls by non-negative index, refuses missing/whitespace tool names and invalid Anthropic `input_json_delta` chunks, and passes completed malformed/truncated tool-call arguments untouched to the runtime's structured invalid-argument feedback path without execution,
- enforces intra-stream response identity consistency (rejecting mid-stream model or response-ID drift with `CONFLICTING_RESPONSE_MODEL` / `CONFLICTING_RESPONSE_ID` before returning partial content, usage, or tool calls, without leaking raw response IDs, while allowing consistent echoed model aliases) and records per-response provenance and diagnostics in `ProviderResponse.Meta` (echoed model, SHA-256 of response ID, termination/drain status, optional unverified inline cost hint, and closed canonical diagnostics),
- distinguishes proven local pre-send failures (`ProviderError.PreSend`) from sent or delivery-ambiguous failures and reports observed output token estimates (`ProviderError.ObservedOutputTokensEstimate`) on interrupted streams,
- can disable streaming for compatibility testing.

Provider response size is bounded independently from Session history. Session history remains SQLite-backed and the Agent Loop only loads its recent working window.

Provider usage preserves ordinary input, cache-read and cache-write buckets alongside inclusive
prompt, completion and total tokens, plus wire-total provenance (`RawWireTotal`, discrepancy counters,
and `OutputUsage.Reasoning`). Cache tokens are not added to an inclusive prompt total a
second time, and a null or absent field in a later streaming snapshot never clobbers an earlier
valid value. Invalid counters and invalid totals are sticky for the response; malformed input or
output invalidates the reported total without erasing a separately valid component. OpenAI-compatible
responses accept `prompt_cache_hit_tokens`, `prompt_cache_miss_tokens` and `prompt_tokens_details.cached_tokens`;
the detailed cached-token field is an alias for hits, an absent side of a complete split is derived
from the prompt total, and contradictory or malformed cache counters are marked invalid. Anthropic
Messages usage preserves `input_tokens`, `cache_read_input_tokens` and `cache_creation_input_tokens`
as disjoint input buckets; its normalized prompt total is their sum. Stream counters merge cumulatively
by field.

Model `cost` configures effective USD-per-million list prices (Plane 3a catalog estimates, never
upstream actual billing / Plane 3c) for ordinary input and output, with optional `cacheRead` and
`cacheWrite` rates for the configured model/cache TTL. A configured cache rate is one effective rate
for that model/TTL; any provider inline cost hint stays isolated in `ProviderResponse.Meta` and never
enters `PriceUsage`, `Spend`, or actual billing. Errant usage (`HasErrantUsage`: invalid total or any
invalid ordinary/read/write bucket) never receives cache discounts and prices all input at
`MaxInputRate()`. Half-reported or errant splits are floored by local input/output estimates, while
pure total-only reports stay single-counted at maximum configured rate. Missing cache tariffs keep the
affected request estimated and its cost unknown for hard-limit admission; an explicit zero rate is a
known free rate.

## Prompt caching and session affinity

Set `providers.<id>.settings.promptCache` once or override it with `models.<key>.promptCache`. Empty inherits. Only trusted workspaces can override provider settings. `off` disables automatic headers and cache fields, not explicit headers or a provider's own transparent cache. Session keys are opaque, stable across steps and reloads, and distinct across sessions. Never put credentials in a session identifier.

| Package | Default on main requests | Other policies |
|---|---|---|
| `anthropic-messages` | `X-Claude-Code-Session-Id` and `X-Session-ID`; `5m` ephemeral markers on the last fixed tool (before a replaceable MCP page), last system block and last blocks of the two most recent user messages (including tool results) | `1h` adds the premium TTL; `off` |
| `openai-compatible` | `X-Session-ID` and `session_id`; no new JSON fields | `5m` opts into `prompt_cache_key`; `24h` also requests `prompt_cache_retention: "24h"`; `off` |
| `openai-responses` | Same headers and `prompt_cache_key` | `5m` means standard in-memory retention, `24h` requests extended retention; `off` |

Configured headers win regardless of case. The upstream decides eligibility, actual retention and hit rate. A hard USD budget without **both** cache tariffs disables automatic caching and affinity. Independent verification requests opt out. A specific HTTP 400 rejection of a sent cache parameter allows a newly admitted request in the same step. Rejecting only extended retention keeps the standard OpenAI key or the default `5m` Anthropic markers. Rejecting the key or markers removes the cache fields from the body but keeps the same opaque routing headers on that route for the run. Unrelated failures do not trigger this adaptation. Requests do not follow redirects; configure the final destination.

## OpenAI Responses

```json
{
  "roles": {"default": "native/coder"},
  "providers": {
    "native": {
      "package": "openai-responses",
      "settings": {"baseURL": "https://api.openai.com/v1", "apiKey": "{env:OPENAI_API_KEY}"},
      "models": {
        "coder": {"modelID": "gpt-5", "reasoning": {"efforts": ["low", "medium", "high"]}}
      }
    }
  }
}
```

Choose a model ID, context, output limit, input modalities and effort list supported by your endpoint. `baseURL` may end in `/v1` or its parent; Core appends `/responses` or `/v1/responses`, and uses the corresponding `/models` path for discovery. An explicit `endpoint` wins. `store` is always false. System rows become ordered developer input. Images use `input_image`; function calls and results use `call_id`. An absent effort sends no `reasoning` option. Both `reasoning-object` (default) and `reasoning-effort` encode `reasoning.effort`. Declare only supported levels: `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`.

SSE text and reasoning deltas are distinct. A completed response supplies inclusive `input_tokens` (including `input_tokens_details.cached_tokens`), `output_tokens` (including `output_tokens_details.reasoning_tokens`) and `total_tokens`. A cut at `max_output_tokens` cannot authorize a partial tool batch. In a stateless tool turn only the originating model receives its reasoning items back. The complete item, signatures and encrypted payloads never enter storage or logs. Only streamed, user-visible summary text is eligible for the separate history display column.

`ProviderRequest.OnDelta` optionally receives synchronous SSE text and thought fragments. A live OpenAI-compatible request treats leading thinking tags as private, including on final answers. Anthropic signatures and redacted blocks are not display text. The loop signals discarded attempts and commits separately; only the committed public response is authoritative. Callbacks are not serialized. Set `reasoning.persist: false` to disable saving the accepted attempt’s display text. No historical display column is used in provider requests, handoffs or recovery.

## Image input

Set `"modalities": {"input": ["text", "image"]}` on each tool-calling model that accepts pictures. Missing `modalities` means text only. A request with images can use an eligible fallback instead of its text-only primary. If no candidate can accept the images, the turn fails explicitly rather than stripping them or sending them to a text route. This also applies to images still in the history window.

In-process callers can attach `[]protocol.Image` (`MIMEType`, raw base64 `Data`) to `SessionOptions` or `AgentOptions`. Use PNG, JPEG, WebP or GIF, at most four images per message and 10 MiB per decoded file. The runtime checks the declared format and estimates image tokens from dimensions, not base64 length. OpenAI-compatible user content uses `image_url` data URLs; Anthropic Messages uses base64 `image` source blocks. Text-only requests keep their existing wire format. Images are user input and are stored with their transcript row, unlike transient model reasoning.

An authorized `read_file` recognizes PNG, JPEG, GIF and WebP by content, not suffix (10 MiB per image; a batch still has a 4 MiB source limit). The receipt contains path, `mediaType`, `width`, `height` and `bytes`. Line ranges, revisions and anchors are for text. A successful top-level read on an image-capable route can attach pixels within the shared four-image tool-group limit and result budget. Text-only routes, nested evaluations and exhausted slots get metadata. Only `read_file` and native MCP calls may supply tool images. Unlike user attachments, these pixels are live-only: not transcript text, hooks, diagnostics or cold replay.

## Anthropic Messages adapter

`package: "anthropic-messages"` selects `provider/anthropic`. Differences from the chat-completions
adapter, all inside the adapter:

- authentication is `x-api-key` plus `anthropic-version: 2023-06-01`; configured `headers` override
  any default, the version included, and no `Authorization` bearer is ever sent;
- the endpoint is `endpoint`, else `baseURL` + `/v1/messages`;
- system messages become the top-level `system`; tool rows become `tool_result` blocks of one user
  message (consecutive results and a following user row merge, in order); assistant tool calls
  become `tool_use` blocks. A protocol tool row carries no success flag, so `is_error` is omitted
  rather than guessed - the result text states failures;
- `max_tokens` is required by the API, so it is always sent: the run's value, else the model's
  `limit.output`, else the inferred family limit or 16384. A run's value above a configured `limit.output` is refused before sending.
  For a legacy budget-encoded model the runtime plans the output from the effort the request sends. An
  explicit effort (a run's `AgentOptions.Effort` or a locked override) is never fitted: it is refused with
  `cannot faithfully represent` when the candidate's `reasoning.efforts` or adapter does not carry that exact
  level, and refused when its minimum output (budget + 1024) does not fit. A configured default is only
  lowered to the highest listed level at or below it. For a legacy budget encoding, high is 8192 thinking
  tokens; the adapter does not claim a native max level. An `auto` effort is lowered only among the levels that fit the output the request reserves,
  and the run's token and cost limits reduce that reserve (never raise it). A list with no level at or
  below `effort.auto.max` has no auto level to lower: the request carries no reasoning parameter
  (`effort.auto_unavailable`, below) and is planned as the request without thinking that it is. An effort
  the request's own output cannot hold is a `bad_request`; when that output holds it and only the run's
  remaining token or cost budget does not, the request is not sent and the run ends `interrupted` with
  `budget:tokens` or `budget:cost` (ADR-0019 §6). An auto judge is skipped, with its reason recorded, when
  the run has a numeric budget or the judge model cannot take its 64-token output;
- thinking is encoded by the model's `reasoning.format`, because the accepted encoding is a property
  of the model and not of a family of models (ADR-0004 amendment, 2026-10-22):
  - `""` (the package default, and what a model that declares no format resolves to) is the budget
    encoding: low, medium and high map to 1024, 4096 and 8192 thinking tokens. A locked
    `none` explicitly disables thinking; an unspecified level omits the parameter. Fixed budgets
    do not implement native `xhigh` or `max`, and `minimal` has no distinct encoding. The request's `max_tokens`
    must be at least budget + 1024, else the request is refused as `bad_request` before it is sent:
    the budget is never clamped, thinking is never silently dropped, and `max_tokens` is never raised.
    For example high needs 9216 and low needs 2048. While thinking is on,
    `temperature` is dropped and a forced `tool_choice` is downgraded to `auto`, as the API requires;
  - `"adaptive"` is adaptive thinking, for models that refuse the budget encoding: low/medium/high/xhigh/max
    are sent as `output_config: {effort}` with `thinking: {type: "adaptive"}`. An empty effort
    sends neither parameter; explicit `none` and `minimal` are refused before HTTP. These
    models refuse a non-default `temperature` even without a level and refuse `thinking: disabled`,
    so `temperature` is always dropped and a forced `tool_choice` is always downgraded to `auto`;
  - any other value is refused before a request is sent (`bad_request`), rather than silently
    ignored: a model that requires adaptive thinking answers HTTP 400 to a budget request;
- thinking and redacted_thinking blocks come back as an opaque `protocol.Echo` (kind
  `anthropic-thinking`) and are resent byte for byte on the current turn's assistant rows, only
  within the active tool flow. They are run memory: never a row, step record, event, log line or
  recovery state (design §4.6). Rows the runtime writes inside a turn (notices, gate feedback) do not end
  it. A block produced without a thinking budget is sent only while the tools and every message before it
  are unchanged, because the service refuses it behind any other prefix (ADR-0024 §5);
- errors map to the same classes as the chat-completions adapter: 401/403 auth, 400 with a capacity
  marker or 413 capacity, 408/409/429/5xx/529 availability, anything else bad request; a mid-stream
  `error` event classifies by its error type; no credential the adapter sends appears in an error text
  (see Security).


## Go API

```go
engine, err := runtime.Open(runtime.Options{
    Workspace: workspace,
    // Optional: build the client of each resolved catalog model yourself. The default is
    // provider.FromModel, which selects the adapter by the provider's package.
    ProviderFactory: func(m config.ResolvedModel) (protocol.Provider, error) { /* ... */ },
})

result, err := engine.RunAgent(ctx, sessionID, runtime.AgentOptions{
    Policy:   "workspace",
    ModelRef: "local/m", // optional; empty keeps the session's pinned model
    Effort:   "auto",    // optional; none|low|medium|high|max|auto
})
```

`Engine.RunAgent` and `RunSupervisor.Start` take no provider. The model comes from the configuration (`lumencortex.yaml`):

| Rule logged | When | Effect on `sessions.model_ref` |
| --- | --- | --- |
| `model.user` | `AgentOptions.ModelRef` differs from the pinned model | written |
| `model.session` | the session is pinned and no different model was requested | none |
| `model.default` | the session has no pin (a new session, or one created before migration 0002) | the configured default is written |

Changing the default therefore never moves an existing session. Failover never writes the pin. Child agents start on their role’s first model, not the last provider that answered the parent.

Each step record in `agent_steps.json` carries a `decisions` list (`model.*`, `model.candidates`, `effort.*`, `failover.<class>`); every entry holds the inputs its rule read and recomputes to its output with `agent.ReplayDecision`. `effort.auto` is the exception: its classifier input (the user and assistant text) is deliberately not persisted, so replay checks the decision's invariants (a known source, a concrete level at or below the ceiling, a non-negative input length) instead of re-running the classification.

### Auto effort

`effort.default: "auto"` or `AgentOptions.Effort: "auto"` resolves one concrete level per Start (one user turn), under the run lock and before the first request. Only `AgentOptions.Effort` is locked: an explicit concrete level the candidate does not carry is refused, while an ordinary configured default is lowered per candidate, never raised, and is not locked. `auto` resolves downward only. Each candidate's `reasoning.efforts` bounds the result; tool results never infer progress or raise effort. The former `effort.escalation` configuration is removed and rejected as an unknown key: remove it from old config files. Historical escalation decisions remain replayable without affecting new runs.

Configuration:

```json
{
  "effort": {
    "default": "auto",
    "auto": {
      "model": "local/judge",   // optional; absent → heuristic only
      "max": "xhigh",           // optional; default xhigh; classifier result is capped here
      "timeoutSeconds": 8       // optional; default 8, 1..60
    }
  }
}
```

The classifier reads the turn's new input plus the previous substantive user request and the last assistant reply, each truncated to 2000 characters, so follow-ups such as "continue" are judged in context. With a judge model, one non-streaming, tool-less request goes through the normal provider factory (both wire protocols); it asks for a short JSON answer `{"level":"none|low|medium|high|max"}`, tolerates a fenced or bare level, and is bounded by `timeoutSeconds` and the run context. The judge call writes no transcript message or response step. If the run is cancelled after the judge request is admitted, its envelope survives as `unknown`; the decision log does not store classifier text. A resumed turn with no new input reuses the level its earlier run recorded (`reused: true`) instead of calling the judge again.

A judge failure, timeout, unusable answer or absent model falls back to the deterministic heuristic. The decision records `source` (`judge` or `heuristic`) and `fallbackReason` (a class only: `no_model`, `timeout`, `unparsable`, `error`, or the adapter's error class); it never records the input text, the assistant text or the judge's reply.

Heuristic rules (deterministic; score → level):

| Signal | Contribution |
| --- | --- |
| length ≥ 600 characters | +1 |
| length ≥ 1500 characters | +2 instead of +1 |
| a fenced code block (```` ``` ````) | +1 |
| a stack trace / compiler-error marker (`panic:`, `Traceback`, `goroutine N [`, `FAIL`, `error TS…`, `at …(file:line:col)`) | +1 |
| a file reference (`path/to/file.go`, `*.ts`, …) | +1 |
| numbered or bulleted items | +1 step |
| a sequence word (`then`, `after that`, `first`, …) | +1 step |
| ≥ 2 distinct imperative verbs (`fix`, `refactor`, `migrate`, `run`, …) | +1 step |
| ≥ 4 distinct imperative verbs | +2 steps instead of +1 |
| 3 or more steps | +2 |
| ≥ 3 distinct imperative verbs | +2 |
| question-only (ends with `?`, ≤ 240 characters, no code/stack/file/list/imperative signal) | −1 |
| short continuation (`continue`, `go on`, `proceed`, …) | the previous request's level |

`score ≥ 3` → `high`, `score ≥ 1` → `medium`, otherwise `low`; the heuristic never returns `none` or `max`. A ceiling of `none` or `low` is therefore honored conservatively.

Auto selects the highest level at or below the classified target and ceiling that both the catalog and adapter support. Without such a level (including missing capability evidence), it sends no reasoning parameter and logs `effort.auto_unavailable`. It never raises a classification to fit a sparse list.

Schema 19 records the requested level, effective level, source, wire encoding and resolved Auto target in `request_envelopes.effort_json` at admission. The same envelope identifies the candidate model. Historical rows retain `NULL`. An answered judge's classification uses a separate `decision_json`. Neither field records the classifier input, raw response text or private reasoning.

The decision log carries `effort.auto` in the first step record (source, fallback class, input length, ceiling, judge model ref, `reused`; output: resolved level) and `effort.default`/`effort.override` or `effort.auto_unavailable` per request. Historical `effort.escalated`/`effort.capped` are replay-only.

Provider errors are classified by the adapter as `protocol.ProviderError{Class, Reason, Status, RetryAfter}`: `auth` and `bad_request` end the run as `failed` and never fail over or retry; `capacity` fails over only to a candidate with a larger context; `availability` fails over to the next candidate and marks the model unavailable in the Engine's in-memory registry for `Retry-After` or 30 seconds. `Reason` refines availability for logs and the final error: `rate_limited` (429), `overloaded` (503, 529, Anthropic `overloaded_error`), `server_error` (other 5xx), `timeout` (408, request and idle timeouts), `conflict` (409), `transport` (connection errors), `stream_incomplete` (a stream cut before its end, an in-band error event, `insufficient_system_resource`/`aborted`), `malformed_response` (an undecodable body, leaked DSML tool-call delimiters). A cancelled run is `interrupted`, never failed over. `max_tokens` is sent only when `AgentOptions.MaxTokens` or the model's `limit.output` is set
(chat-completions; the Anthropic adapter always sends one because the API requires it).

For OpenAI-compatible endpoints, `timeoutSeconds` caps an entire HTTP attempt. The resolved
`idleTimeoutSeconds` defaults to 120 s. It applies before response headers, starts over at headers and
resets on each body read that delivers bytes, including reasoning-only data. It is not a fixed cap on
time to the first visible token. After a finish signal, separate bounded drain timers apply. A timeout
before headers is not proof of non-delivery: the adapter makes no retry, the runtime records uncertain
usage and applies its ordinary recovery allowance and hard spending limits. Host cancellation remains
cancellation.

A completed main-model reply with neither visible text nor tool calls can trigger one same-step resend, shared across candidates. This is not an availability failure and does not consume an outage retry. A length cutoff, provider refusal or identity conflict cannot trigger this resend. See the [loop exit contract](agent-runtime.md#go-loop-exit-contract).

#### Retrying availability failures

After an initial candidate sweep, all steps and candidates share six additional availability recovery sends per execution contract. `execution.retry.maxRetries` may lower that limit; zero means the default, not unlimited. A successful step does not replenish it. A bounded protocol adaptation, such as disabling a rejected cache option, is not an availability retry. All sends are independently admitted and metered. No failed or partial response executes tools.

Backoff starts at `baseDelayMs=1000`, doubles to `maxDelayMs=30000`, and uses 75–100% jitter. A candidate's explicit `Retry-After` remains a lower bound even if longer than that cap. Schema 20 stores its absolute not-before time, the contract's allowance and usage, pending recovery and per-model cache opt-outs. A new Engine opening the same Session restores these facts, not the provider's message or reasoning. Advisory Engine health changes the order of eligible candidates but does not erase a committed provider hint.

A viable candidate keeps its first attempt in the initial sweep. If its cooldown exceeds five minutes or cannot fit the deadline or outage window, a ready alternative may answer. Otherwise Core returns `interrupted` rather than sending early. A cancelled backoff or pre-dispatch admission failure consumes no recovery allowance.

`maxOutageSeconds` is optional, not implicitly 1800 seconds without a deadline. A configured outage window, the run deadline and cancellation still stop recovery. A provider hint may exceed the computed backoff cap; it is never shortened to force an early request. Retry-limit exhaustion ends `interrupted`/`provider:availability` with stop `max_retries`; a wait that cannot fit a deadline/outage also stops before sending. Cancelling a wait ends `cancelled` (or `deadline`) immediately. Whole-run request/token/cost budgets remain independent and optional.

Changing the model alone or resuming without input does not create another free initial request after an availability interruption. The next recovery uses the existing contract or is refused before a send. The debit is committed at the dispatch boundary; a crash with an uncertain dispatch never refunds it. A new Session, or explicit new input after a completed or interrupted top-level turn, starts a fresh allowance without forgetting provider cooldowns or option refusals. Shorter deadlines, disabled recovery, and other explicit host constraints still apply. Children retain their original shared allowance. A Session migrated from before schema 20 has unrecorded counts: a bare Resume grants no fresh allowance for an earlier liability that cannot be proven.

ACP input, `read_file` and MCP attachments keep their original encoding up to 1568 pixels per side and 500 KiB. Larger images are scaled proportionally if necessary. Transparent results use PNG; opaque results use JPEG with a 500 KiB target, not a hard cutoff. Image failure events omit upstream detail but retain HTTP status and class; `failure` distinguishes local `idle` and `request` timers from upstream `timeout`.

Events: `provider.failover` records failed requests; `provider.retry` records scheduled waits (its ordinal is not a sent-request count). `recoveryUsed` and `recoveryRemaining` distinguish contract-wide usage from the current outage. `provider.retry_stopped.stop` can also be `wait_too_long`; the caller may explicitly resume later, subject to the same cooldown and allowance. `provider.cooldown` consumes no allowance.

### Run ownership and host messages

A session run has one owner across processes. `RunSupervisor.Start` and `Engine.RunAgent` take `<state>/runs/<session-id>.lock` (an advisory kernel lock released when the owner exits, `kill -9` included) and return `runtime.ErrRunHeld`, having written nothing, when another Engine in this or another process holds it. Session deletion (`Engine.DeleteSession`) and `Engine.ApproveWorkflowGate` take the same lock. `status = running` is not evidence of a live run: `runtime.Open` reconciles a running session only after it has taken that session's free lock.

Concurrency (ADR-0008): `RunSupervisor.Start` takes one agent slot of the Engine after the lock and lease and before anything is written; a start beyond global `concurrency.maxAgents` (default 4, 1–16) returns `runtime.ErrAgentLimitExceeded` with the running count and the limit. `spawn_subagent` and `start_task` first refuse with `runtime.ErrSubagentLimitExceeded` once the parent's running children of both kinds, in any process, reach `concurrency.maxChildrenPerParent` (default 3, 1–8); the tool result tells the model to let a child finish and retry. Both limits are read from the configuration at every start: a saved change applies to the next start, a lower limit never stops a running agent, and nothing is queued. `Options.Budget.MaxAgents > 0` fixes the process limit for that Engine instead. `Engine.Health().Budget.MaxAgents` reports the limit in force.

At every Start, after the lock and before anything is appended, core reconciles the transcript: unanswered tool calls at the tail get a runtime tool row (`origin: tool_interrupted`), and a session still marked `running` becomes `interrupted` with kind `stale_run_recovered`.

Hosts add transcript rows only through `SessionOptions.Input` (the first row, written when the session is created; the goal when empty) and `AgentOptions.Input` (a user message appended by Start after Reconcile). `ApproveWorkflowGate` changes workflow state only; call Start afterwards to continue.

Rows the runtime writes carry `origin` in their stored JSON (`tool_interrupted`, `completion_blocked`, `resume`, `turn`, `task_result`; an OMP import writes `imported`, `imported_notice` and `imported_marker`, ADR-0011). Provider adapters never send it.

A turn never spans runs or models (design §4.6). A Start without `Input` whose newest row is not a user row appends a `resume` user row in the Start transaction. Before each request the loop appends a `turn` user row, and logs a `turn.boundary` decision, when an assistant row after the last user row that ends a turn was not produced by the target model in this run (failover mid-turn). A user row the runtime writes inside a turn (a notice, gate feedback, a Task State update) does not end it (ADR-0024 §5).

Reasoning echo: with `reasoning.echo: reasoning_content` (the default for `reasoning.format: deepseek`, otherwise `none`) the OpenAI-compatible adapter returns the response's `reasoning_content` as an opaque `protocol.Echo` and sends it back on the current turn's assistant messages, only to the model that produced it. Echo lives in run memory only: it has no JSON, text or log form, is never written to a row, step record, event or checkpoint, and is gone when the run returns. A resumed run therefore starts a new turn and sends none.

Raw `reasoning_content` and private thinking tags are live-only, even with echo disabled. The 64 KiB history allowance applies only to accepted display text such as a public summary and ends on a complete UTF-8 character.

With `echo: reasoning_content`, Chat sends the original reasoning bytes back during the same tool turn. A new user turn ends that echo; tool results and runtime notices do not. For DeepSeek a native field takes precedence over a duplicate leading thinking tag. The echo stays in memory, not session history.

Leaked reasoning: some gateways leave reasoning in the text instead of `reasoning_content`. When a response has tool calls and its text begins with a `thinking` or `think` tag, the adapter moves every such block, and any text between them, into the echo before the step is stored or published, or drops it when `reasoning.echo` is `none`. Tag names are case-insensitive at every depth. Leading whitespace and Unicode format marks (including a BOM or zero-width space) do not count as prose. A block ends only when its own closing tag closes the outermost tag, with every tag nested in it closed in order. Text behind an unclosed block stays reasoning, and one closing tag that is damaged or matches no open tag makes the whole text reasoning. An opening tag counts without its closing bracket too. It then records the diagnostic `PREFIX_THINKING_CANDIDATE`, which holds no text and no length. A response without tool calls is the answer and is never changed.

For non-standard providers, prefer setting `Endpoint` to the exact chat-completions URL. `BaseURL` is also supported and appends `/chat/completions`.

### Thread notes and recall (ADR-0010)

Every run has `note_write {id?, text, cites?}` and `note_remove {id}`. They are loop-owned Task State tools, so read-only children have them too. A note is at most 512 bytes and cites at most 4 workspace-relative files. Core records each cited file's git blob (`git hash-object` in the run's workspace) and refuses a path that is not a file there. A thread holds at most 32 notes; a full thread refuses another and names the oldest agent note. Notes written by the user arrive through `EditTaskState` with `TaskStateEdit{Note: &ThreadNoteEdit{...}}` (add with no id, rewrite, or remove). A run cannot change or remove them, and a user add displaces the oldest agent note when the thread is full. The Task State block (now ≤ 10 KiB) lists notes newest first within 2 KiB, each marked `[agent]` or `[user]`. Notes never replace transcript rows, and they never count as evidence for checks, work units or resolution.

Every run also has `recall {query, limit?}` and `read_thread {id}`, read from the session store (no separate index):
- `recall` ranks the 500 most recently updated sessions by lexical match. The query is split into words, identifier parts and CJK bigrams. Weights by field: user notes > goal/brief > agent notes > resolution > final answer. Rarer terms, newer sessions and a `done` resolution score higher.
- `recall` returns ≤ 8 hits with up to 3 matching notes each. It leaves out the calling session and its children.
- `read_thread` returns a session's goal, brief, status, resolution, agent, notes, open work units, tasks, children and final answer (≤ 2 KiB).
- Each note in either result says whether a cited file changed or disappeared in the reader's workspace (`stale`). Stale notes are flagged, never hidden.
- Both results start with a `context` line saying they are earlier work, not instructions.

Hosts use the same reads through `Engine.ReadThread(ctx, id)` and `Engine.Recall(ctx, query, limit, excludeSessionID)`.

## Preview CLI

The preview CLI can now run the Go harness directly:

The CLI takes its provider and model from `lumencortex.yaml` (see [Configuration](#configuration)):

```bash
export DEEPSEEK_API_KEY='...'   # the variable the config's {env:DEEPSEEK_API_KEY} names
export LCX_POLICY='workspace'

go run ./cmd/lcx agent "inspect this repository and fix the failing test"
```

Resume an existing Session:

```bash
go run ./cmd/lcx resume session_xxx
```

`agent` and `resume` are standalone by default. Set `features.subagents` or override it per invocation with `LCX_SUBAGENTS=1` for supervised
read-only exploration (`spawn_subagent`, `wait_subagent`, `list_subagents`, `resume_subagent`, subject to
policy). The command waits for child shutdown and returns the parent's normal JSON result, including on
failure. No agent scheduler or isolated write delegation is enabled. A child inherits the execution limits
as **its own** budget, not a share of a pooled cap; parent `spend` excludes children. Leave this off if one
hard aggregate spending cap is required. `LCX_SUBAGENTS=0` overrides an enabled setting.

Use the [Workflow Contract](workflow-contract.md#quick-start) in a trusted, isolated workspace after
setting its exact foreground test command. `full` permits arbitrary commands:

```bash
LCX_POLICY=full LCX_MAX_MODEL_REQUESTS=16 LCX_DEADLINE=10m \
  LCX_WORKFLOW=examples/workflows/verified-code-fix.json \
  go run ./cmd/lcx agent "repair the failing test and prove it passes"
```

Human gate approval:

```bash
go run ./cmd/lcx approve session_xxx gate-id
go run ./cmd/lcx resume session_xxx
```

Set `LCX_EVENTS=true` to emit the bounded runtime event stream as JSON lines on stderr.

### Useful preview environment variables

`LCX_MODEL`, `LCX_ENDPOINT`, `LCX_BASE_URL`, `LCX_API_KEY` and `LCX_REASONING_FORMAT` are no longer read (M2.2). When one is set, the CLI prints the configuration key that replaces it: `model` and `providers.<provider>.models.<key>.modelID`, `providers.<provider>.settings.endpoint`, `.baseURL`, `.apiKey` (`"{env:NAME}"`) and `providers.<provider>.models.<key>.reasoning.format`.

| Variable | Purpose | Default |
| --- | --- | --- |
| `LCX_POLICY` | `read-only`, `workspace`, or `full`; the agent's ceiling can only narrow it | `read-only` |
| `LCX_AGENT` | catalog agent of this run; re-pins the session's agent (ADR-0009); `lcx agents` lists the merged catalog | the session's agent, else `agent` |
| `LCX_WORKFLOW` | Workflow Contract JSON path | none |
| `LCX_MAX_STEPS` | response/tool cycles per Start; 0 unspecified, -1 unlimited, positive explicit cap; HTTP retries do not consume steps | -1 |
| `LCX_MAX_TOOL_CALLS_PER_STEP` | positive value caps tools per response; 0/-1 keep the model profile cap if set | model profile, else uncapped |
| `LCX_MAX_TOKENS` | provider output-token request limit; 0 keeps the default | provider default |
| `LCX_DEADLINE` | run deadline (ADR-0019 §2): a Go duration from process start (`870s`) or an RFC 3339 time; the model sees the time left, `bash` commands stop before it, and the run ends `interrupted`/`deadline` at it. A malformed value is an error | none |
| `LCX_DEADLINE_RESERVE` | time before the deadline from which the model is asked to deliver, as a Go duration | a tenth of the budget, 30 s-120 s |
| `LCX_MAX_TOOL_CALLS`, `LCX_MAX_MODEL_REQUESTS`, `LCX_TOKEN_BUDGET` | run budget (ADR-0019 §6), positive integers: tool calls executed, model requests sent (retries and failovers included), tokens used (provider usage, else estimated); reached → `interrupted`/`budget:*`. Malformed → error | `execution.budget` of the global file, else none |
| `LCX_COST_WARNING_USD`, `LCX_COST_LIMIT_USD` | run cost warning (event `budget.warning`) and limit in US dollars, priced at each model's `cost`; a limit refuses any model without a `cost`. The result JSON's `spend` splits known, estimated and unknown cost | `execution.budget`, else none |
| `LCX_EVENTS` | print runtime events to stderr | false |
| `LCX_DISABLE_STREAMING` | use one JSON response instead of SSE | false |
| `LCX_DISABLE_RETRIES` | end the run at the first availability failure no failover candidate answered (`execution.retry.disabled` for this run) | false |

## Configuration

One schema, [`lumencortex.schema.json`](../lumencortex.schema.json), describes both configuration files. Package `config` (`github.com/edynasty/LumenCortex/config`) is the only reader and writer:

| File | Location |
| --- | --- |
| global `lumencortex.yaml`, `mcp.yaml`, `skills/` | `GlobalDir`: `$XDG_CONFIG_HOME/lumencortex` when `XDG_CONFIG_HOME` is an absolute path, else `~/.config/lumencortex`, on every OS |
| workspace `lumencortex.yaml`, `mcp.yaml` | workspace root |

- Use `.yaml`, `.yml` or legacy `.json` in each directory. YAML and JSON together are ambiguous. Saves compare the original SHA-256, preserve YAML comments and block scalars, and replace the file atomically with mode 0600. Unknown keys fail validation. Workspace providers override global fields by ID; `headers` replaces the entire map.
- Only a workspace in global `trustedWorkspaces` may supply providers, instructions or execution settings that require trust. Untrusted model selections must refer to the global catalog. Ignored overrides appear in `Effective().Warnings`. `execution`, `lsp`, `dap` and `concurrency` are global only.
- Agent definitions live in `agents/<id>.md`. Use the `agents` table for `enabled`, `model`, `effort` and `serviceTier` overrides. See [Agent runtime](agent-runtime.md) for discovery and authority.
- Agents at Start (ADR-0009 A2): `AgentOptions.Agent` names the thread's agent and `SessionInfo.Agent` reports it. A session pins its agent like its model (rules `agent.user`/`agent.session`/`agent.default`); switching agent re-pins the model to the new agent's first model (`model.agent`) unless the same Start sets `ModelRef`. An agent that is not in the catalog, a delegation-only agent requested for a thread, and a session whose pinned agent was removed are refused before anything is written (`ErrUnknownAgent`, `ErrAgentNotForConversation`); a removed agent never falls back to another one. Candidates are the pinned model, then the agent's list (a child whose agent has none uses its parent agent's list, else `failover`); each candidate's effort is its list entry, else the agent's `effort`, else `effort.default`, and `AgentOptions.Effort` overrides all of them for that thread only: children do not inherit it. The agent's `policy`/`delegation` ceilings cap the host's grant (one `agent` decision records grant, ceilings and result); its instructions are appended after the default and skills prompts and logged as digest and length only (`instructions.appended`). `AgentOptions.Instructions` was removed: instructions are configuration. The CLI reads `LCX_AGENT`.
- Agents for children (ADR-0009 A3): `spawn_subagent {goal, agent?}` offers the read-only delegation agents, `start_task {objective, agent?}` the workspace ones, as a closed enum plus `- id: description` lines; omitted, they run `explore`/`worker`. The child pins the agent at its first Start. A proposal records the agent and the proposing run's bounds, and `StartProposedTask` applies them. An agent that is no longer eligible is refused (`ErrUnknownAgent`, `ErrAgentUseMismatch`) before anything is created. `SubagentNode.agent` and `TaskResult.agent` name it.
- `subagentModel` is retired: a file that sets it fails to load with `config.ErrSubagentModelRetired`, which names the replacement. `config.MigrateSubagentModel(path)` rewrites such a file (the model becomes the `explore` and `worker` list unless the file already gives one) through `Save` with the read digest.
- Global only: `concurrency` bounds the machine, so it is read from the global file alone; a workspace file that sets it, trusted or not, is reported with code `global_only` and ignored. `Effective().Concurrency` carries the global values with their defaults applied.
- Credentials: `apiKey` must be `{env:NAME}`; literal keys are rejected on load and in `config.Save`. A workspace that changes a global provider's `baseURL` or `endpoint` must give its own `apiKey` (`config.ErrCredentialRedirect`), and a redirected provider never inherits the global `headers`. The variable is read only when the client is built (`ResolvedModel.ResolveAPIKey`).
- Reasoning formats are per package: `reasoning.format` must be a value the provider's `package`
  implements, and `config.ReasoningFormats(pkg)` returns them, the package default `""` first.
  `openai-compatible` accepts `""`, `none`, `reasoning-object`, `reasoning-effort` and `deepseek`;
  `openai-responses` accepts `""`, `reasoning-object` and `reasoning-effort`;
  `anthropic-messages` accepts `""` (the budget encoding: effort becomes `thinking.budget_tokens`)
  and `adaptive` (effort becomes `output_config.effort` with `thinking.type: adaptive`). A model
  that declares no format resolves to its package's default: `none` for `openai-compatible`, the
  budget encoding for `anthropic-messages`. A value the package does not implement, and an `efforts`
  level the format does not accept (`config.ReasoningEfforts(pkg, format)`: `adaptive` accepts only
  low, medium, high, xhigh and max, because adaptive thinking cannot be turned off and has no
  minimal), fail the load with `config.ErrInvalidConfig` naming the key; a host that edits
  providers runs the same check, `config.ValidateProviderReasoning`, before saving.
- Effort levels, lowest first: none, minimal, low, medium, high, xhigh, max (`config.EffortLevels()`),
  plus the request value `auto`. A model's `reasoning.efforts` lists the levels its endpoint accepts
  and the adapter encodes only the levels it can carry exactly; levels it does not carry are not sent. Defaults and Auto only lower; an explicit level is never silently moved. `reasoning-object` and `reasoning-effort` send the
  level verbatim (`reasoning-effort` refuses explicit `none`; before 0.1.2 it sent max as high);
  `deepseek` carries exactly none, low, high and max; other levels are not encoded and are refused.
  A concrete `AgentOptions.Effort` that the candidate's
  `reasoning.efforts` or its adapter does not carry is refused before any request is sent
  (`cannot faithfully represent`), never fitted upward or downward. A configured default is fitted to the
  highest listed level at or below it. Failover skips candidates whose adapter encodes the explicit level
  differently and keeps equivalent ones in order. An adapter that implements `protocol.EffortEncoder`
  declares its encoding; an injected client that does not implement it carries no effort.
  The check runs on the merged catalog, so a trusted workspace that changes the package a global
  model's format is checked against is caught as well.
- `config.Save(path, file, expectedDigest)` validates against the schema, takes a per-file lock, compares the file's digest with `expectedDigest` (`config.ErrConflict`), writes a temporary file and renames it. The digest comes from `Document.Digest` of `ReadDocument`/`Config.Global()`/`Config.Workspace()`; `""` means the file did not exist.
- Files in directories earlier builds used (`os.UserConfigDir()/lumencortex`, `~/.config/lumencortex` when not `GlobalDir`) are reported in `Effective().Warnings` (code `legacy_global_path`) with the path to move them to. They are not read, moved or deleted.

`features` controls tool assembly. Adapter commands remain global-only.

### Role chains and Fast mode

Use a single `provider/model[:effort]` or an ordered list. The first tool-capable catalog model in reference order supplies a missing `default`. Missing roles inherit `default`. Quote `"@role"` in YAML; use model keys, not upstream model IDs.

```yaml
providers:
  native:
    package: openai-responses
    settings:
      baseURL: https://api.openai.com/v1
      apiKey: "{env:OPENAI_API_KEY}"
      serviceTier: default
    models:
      coder: {modelID: gpt-5}
      quick: {modelID: gpt-5-mini}
roles:
  default: [native/coder:high, native/quick:low]
  smol: native/quick:low
  slow: native/coder:high
agents:
  reviewer: {model: "@slow", serviceTier: priority}
```

Availability failures and capacity constraints can move a turn to another candidate. A successful alternate stays preferred through that tool turn; it does not rewrite the session pin. Explicit model picks in ACP or the UI retry only that model. Legacy JSON routes (including the selected profile) are read in memory; new documents use `roles`.

From most to least specific: ACP `service_tier` / `/fast`, agent, model, provider. `none` omits the option. OpenAI accepts `auto`, `default`, `flex`, `scale`, `priority` and `ultrafast`. Anthropic maps `priority` to `speed: fast` plus the Fast beta header. Hard dollar limits suppress nonstandard pricing. A specific 400 refusal retries without the option under normal admission and metering. Standard rates are not exact pricing for a nonstandard tier. Unsupported cross-protocol overrides are omitted.

A refusal applies to the serving route and option, not the catalog alias alone. `Model.WireRouteDigest` identifies the provider protocol, normalized destination and wire model without storing the endpoint in the retry contract. A different tier, extended retention and the cache key are independent. A route change can restore the option; it cannot clear backoff or replenish the recovery allowance. Older contracts still decode.

Known families supply missing limits, input modalities and reasoning levels; explicit settings win. Unknown models reserve 16,384 output tokens in a 128,000-token context by default. These estimates do not guarantee gateway capabilities.

## Security

Do not put API keys in repository configuration or Session metadata. Configuration holds `{env:NAME}` references only; the CLI reads the key from the process environment and the provider only uses it to build the Authorization header.

Both adapters redact the credentials they send from the server text an error carries, because a gateway or logging proxy may echo a request back. The credentials are the API key and the value of each configured header whose name is secret-shaped (the diagnostics log's rule, `diag.IsSecretKey`: `Authorization`, `x-api-key`, `*-api-key`, `*token`, `cookie`, …), together with the credential after an auth scheme (`Bearer <token>`). Each exact occurrence becomes `[redacted]` in an `HTTPError`'s `Status` and `Body`, in non-SSE
content-type/body diagnostics, and in a mid-stream error event's `type`, `code`, `param` and `message`,
before the error is classified, returned, persisted as the session's error or published as an event. Redaction is an exact match: an encoded, split or partial copy of a credential is not recognized. Other headers (`anthropic-version`, content type, a client version) and the error's typed metadata (status code, class, `RetryAfter`) are unchanged.
