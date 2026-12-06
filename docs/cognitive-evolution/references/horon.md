# Reference note: Horon ("Executable memory for personal AI agents")

Research input for the LC Cognitive Evolution program. This note is not a design decision.
Author: HoronResearch (worker agent), 2026-12-01. No model/API calls were made; all behavioural claims
marked **[PROBE]** come from a local offline run of Horon's own hook gateway with no API key set (see §2.9).

Conventions: `file:line` refers to the pinned commit below. **[INFERENCE]** = derived by me from code, not
stated or demonstrated by the project. **[UNVERIFIED]** = claimed somewhere, not checkable from source.

---

## 1. Scope and sources

| Source | URL | Version / SHA / date | License | How verified |
|---|---|---|---|---|
| Horon repo | https://github.com/Dataojitori/horon | `da0d51f4fa8619e7ef2e191854f168fdad44e822` (2026-11-30, "Release horon-harness 0.1.2"); first commit `d1e98b6` 2026-06-22; 190 commits (186 by the author "ニワトリ") | Apache-2.0 plus an "Additional Condition": products or services offered outside your own organization must show "This product uses Horon" (`LICENSE` header, `NOTICE`). GitHub reports `NOASSERTION` because of the extra condition. | Cloned to `/tmp/lc-cogevo-research/horon/horon`; source read; gateway run offline |
| Repo metadata | GitHub REST API `repos/Dataojitori/horon` | Fetched 2026-12-01: 171 stars, 13 forks, 3 open issues; languages (bytes): Python 653,849, TypeScript 158,584, JS 63,757, CSS 60,151 | — | API JSON |
| Size | — | 140 tracked files, about 18k lines outside `web/` and `docs/`; core Python backend about 11.3k lines (`backend/*.py`, `frontend/*.py`, root scripts) | — | `wc -l` |
| Agent-facing manuals (the main design docs) | `.agents/skills/horon-cli/SKILL.md` (235 lines), `horon-circuit/SKILL.md` (255), `horon-plugin/SKILL.md` (162) | same SHA | same | Read in full (cli, circuit) or partly (plugin) |
| README, INSTALL | `README.md`, `docs/INSTALL.md` | same SHA | same | Read |
| Issue #7 (external user bug report and author replies) | https://github.com/Dataojitori/horon/issues/7 | 2026-11-13 → 2026-11-15 | — | Read via API |
| Issue #9 ("add token usage, LongMemEval results") | https://github.com/Dataojitori/horon/issues/9 | 2026-11-19 | — | Read via API |
| npm package `horon-harness` (DeepSeek Harness "dsh" plugin) | https://www.npmjs.com/package/horon-harness | 0.1.2 (`npm view`) | same | Version checked only |
| Jev decision model | https://openrouter.ai/perplexity/pplx-decider-v1.2 | Model page exists (OpenRouter "Decisions API", typed choices with scores) | — | Web search result only; not called |
| Author's predecessor project | https://github.com/Dataojitori/nocturne_memory | — | — | Name and description only. Horon migrated memories from it (`memory_migration.py:1-20`, `seed_transitions.py:1-25`). Not studied. |
| Author blog | https://dataojitori.github.io/ | — | — | Read the index. It is an AI-persona ("Nocturne") opinion blog with no Horon design posts. The GitHub account `misaligned-nocturne` that replies on issue #7 introduces itself as the author's AI. |

No paper exists for Horon. I found no benchmark, ablation, or published evaluation (§2.8).

---

## 2. Horon

### 2.1 Problem it claims to solve (author intent)

- README tagline: "Executable memory for personal AI agents"; the Chinese slogan says, roughly, "let the AI turn the losses it has suffered into redstone circuits that stop itself". The README contrasts two cases. Ordinary memory "just records the sentence; the AI still forgets to look before acting". Horon "turns the sentence into a circuit": an event triggers a reminder, the send tool is **blocked** until the prerequisite step happens, then it is released (`README.md` "你提醒一次…" section).
- `horon-cli/SKILL.md:169-181` states the core thesis: a `plain` note only works if the agent remembers to read it before acting, and habitual errors happen exactly when the agent does not feel it is erring. The decision rule for promoting a lesson to a circuit is: "next time that moment arrives, will you proactively think of checking your notes? If not, build a reflex." Repeated errors (the same lesson recorded more than once) must be "upgraded to a sensor or guard on the spot" (`:179`).
- Product goal: long-lived personal assistant memory across hosts (Claude Code, Codex, Antigravity, OpenCode, DeepSeek Harness), plus a cloud variant (AISoulKeeper) that cannot run hooks (README comparison table).
- Issue #9 author reply: LongMemEval was not run because it "tests recall of a fact from large injected chat logs"; Horon instead targets "how an AI learns and grows from experience".

**Real problems addressed:** (P1) memory not consulted at the moment it matters; (P2) the same mistake repeated despite a stored lesson; (P3) verbal promises ("noted") not backed by a write; (P4) multi-step procedures and preconditions that span turns or sessions; (P5) associative recall (after reading A, the agent usually needs B).

### 2.2 What "Executable Memory" means: data model

One SQLite database (`backend/schema.sql`). The central table is `concepts` (`schema.sql:12-46`). A memory item is a **concept** with a role:

| Field | Meaning | Ref |
|---|---|---|
| `name` UNIQUE | Human-readable identity. The naming discipline is heavy: practice nodes are named "[situation] + [what I do]"; guards are named "放行 + [action]" ("release + action") | `schema.sql:14`; `horon-cli/SKILL.md:41-66` |
| `content` | Free text: facts, observations, evidence. Warning at 8,192 B; hard write cap 12,288 B (a node can shrink but not grow past it) | `_db_mutations.py:28-29`; `content_scope_audit.py:66` |
| `when_to_read` | One-sentence "book band" (书腰): *in what situation should this node be opened*. ≤ 500 chars. It is the only field that gets embedded. | `schema.sql:16`; `_db_common.py:26`; `schema.sql:168-173` |
| `role` ∈ `plain`/`sensor`/`logic`/`guard` | `plain` = knowledge (never active); `sensor` = input bit; `logic` = derived gate; `guard` = tool-permission gate | `schema.sql:17-18, 39-45` (CHECK constraints enforce field exclusivity per role) |
| `is_active` | Stored potential, but only meaningful for `permanent` sensors. turn/session sensor state lives in `session_active_sensors`; logic and guard state is never stored and is recomputed on each read. | `schema.sql:21, 155-162`; `evaluator.py:34-49` |
| `lifespan` ∈ `turn`/`session`/`permanent` | Sensors only. `turn` resets at end of turn, `session` at session reset or compaction, `permanent` only manually | `schema.sql:24`; `horon-circuit/SKILL.md:86-91` |
| `activation_type` ∈ `AND`/`OR`/`CHAIN` | logic and guard only | `schema.sql:27` |
| `on_fire` JSON | Action on a 0→1 edge. The whitelist is `notify`, `set_focus`, `add_todo`, but **only `notify` is executed** (no other code path handles the other two); total text ≤ 900 B | `_db_common.py:30,34`; `core.py:271-280` |
| `scope_audit_fingerprint` | Hash of name+content at the last passing "does each line belong here" audit | `schema.sql:37` |

Attached tables: `compose_members` (positive edges member→parent with `order_index` for CHAIN; `:49-54`); `sensor_hooks` (1:1 per sensor: `event_type`, `tool` regex, `adapter`, `match_pattern` regex, optional `jev_question` list and `jev_threshold`; `:57-68`); `tool_guards` (1:1 per guard: `tool` regex, `args_pattern` regex, `adapter`; `:71-78`); `inhibitions` (veto edges inhibitor→target; `:82-87`); `active_chain_instances` (per-session NFA step set; `:90-95`); `concept_transitions` (weighted association edges; `:131-137`); `aliases`, `tags`/`concept_tags` (system tags `boot`, `exit`; `:110-128`, `_db_common.py:29`); `pending_notifications` (`:185-190`); `snapshots` (pre-edit baseline of `content`/`when_to_read` for human review and rollback; `:193-202`); `cli_audit_log` (all CLI actions plus hook hits; `:98-107`).

So "executable" means: **some memory items are typed nodes in a boolean dataflow graph whose inputs are driven by regex/LLM matches on host lifecycle events, and whose outputs are (a) a text notification injected into the agent's context and (b) allow/deny of a matching tool call.** Plain knowledge items remain pull-only.

### 2.3 Sensor / Logic / Guard: declaration, evaluation, composition, hook points

**Declaration.** Everything is created through the CLI (`python frontend/cli.py …`), normally **by the agent itself** following the skill manuals: `create_concept --role sensor --lifespan turn`, `set <s> sensor_hook <event> --match-pattern … [--tool …] [--jev "<yes/no question>"]… [--jev-threshold] [--adapter]`, `create_concept --role guard --activation-rule "A → B"`, `set <g> tool_guard <tool> [--args-pattern]`, `add <src> inhibition <target>`, `set <n> on_fire '{"notify": …}'` (`horon-circuit/SKILL.md:93-101, 195-198, 214-216, 234-249`). The manual forbids writing SQLite directly (`horon-cli/SKILL.md:18`; soft rule).

Constraints (`horon-circuit/SKILL.md:25-36`, enforced in schema and mutation code): only sensors carry hooks; hooked sensors must be `turn`/`session`; only `permanent` sensors can be `set active` by hand; logic/guard potentials cannot be set; a guard cannot be an input to anything else; inhibitors are sensor or logic; inhibition targets are logic or guard; rules use one operator per node (no parentheses; nesting needs intermediate logic nodes, `:162-177`). A single-input rule is normalized to `AND`. The idiom "A happened but B did not" is a single-input logic node with B as inhibitor (`:170-171`).

**Evaluation** (`backend/evaluator.py`):
- Graph = compose edges + inhibition edges. Kahn topological order; cycles are rejected (`:61-143, 358-362`).
- Node value (`_eval_node_potential`, `:145-169`): any active inhibitor → 0 (veto, `:156`); `AND` = all members 1; `OR` = any; `CHAIN` = 1 iff the last step index is in the session's active step set.
- `CHAIN` is an NFA advanced **only on 0→1 rising edges of a member** (`:276-306, 317-319`). Step k advances if step k−1 is in the snapshot; step 1 can always start. A completed chain stays at its terminal step until session reset. Nothing consumes it (`:364-378`, `reset_session :409-416`).
- `on_fire` fires on a sensor rising edge, on an AND/OR rising edge, or on a CHAIN terminal transition (`:318-352`).
- Persistence: only sensor bits and chain steps are written; logic and guard values are recomputed for every read (`load_active_states`, `:34-49`).
- `end_turn` deletes `turn` sensors; `reset_session` clears chain progress, pending notifications, and turn/session sensors (`:409-425`).

**Runtime path** (`backend/harness/core.py`):
- `sense(event_type, text, tool)` (`:153-282`): selects all hooks of that event type for the session's adapter (`:184-193`); `re.fullmatch` on the tool name, `re.search(match_pattern, text, IGNORECASE)` (`:196-206`). Hooks without a Jev question fire immediately. Hooks with Jev questions are batched into **one** OpenRouter Decisions call per event, but only for sensors not already on in the session (`:217-240`). A yes-probability ≥ the threshold (default 0.5) fires the sensor (`:259`). On any Jev failure the sensors **fire on regex alone** (fail-open to "fire", `:242-250`). Fired sensors are evaluated through the graph, and `notify` texts are returned with a false-alarm hint naming the input hooks (`:269-280, 82-95`).
- `guard(tool, args)` (`:366-438`): **first runs `sense("tool_call")`** on the serialized args (`:393`), then checks every `tool_guards` row. A matching guard whose derived value is 0 blocks the call with a structured reason (missing AND inputs, OR alternatives, CHAIN step awaited, active inhibitors; `_deny_reason :298-363`). All matching guards must pass (`horon-circuit/SKILL.md:189`). A broken guard regex blocks every call **except** calls whose args contain `tool_guard`/`tool-guard`, so the repair command can get through (`:413-425`).
- `drain()` wraps pending notifications plus new ones in a `【Horon Harness】` banner (`:441-454`).

**Hook points by host** (gateway `backend/hook_gateway.py:118-140`; one Python process per hook event):

| Horon event | Claude Code (`adapters/claude_code.py`) | OpenCode (`opencode-plugin.js:13-21`) | Antigravity | Effect |
|---|---|---|---|---|
| session sync / reset | `SessionStart` (`source` compact/clear → reset, `:161-166`) | `session.created`/`session.compacted` | `PreInvocation` | `sync_session`: register session, run the integrity check, tell the agent to rerun `login` after compaction (`core.py:117-145`) |
| `user_message` | `UserPromptSubmit` (`:168-187`); calls `end_turn` first because Stop is skipped on Esc/API error (`:173-176`) | `chat.message` | `PreInvocation` with `invocationNum==0` (`antigravity.py:120-128`) | sense, then drain the banner into the prompt |
| `tool_call` + guard | `PreToolUse` → deny via exit 2 and stderr reason (`:189-221`) | `tool.execute.before` → throw (`:237-256`) | `PreToolUse` | block or allow; notifications queued |
| `tool_result` | `PostToolUse`/`PostToolUseFailure`; empty output becomes the literal `<HORON_EMPTY_TOOL_RESULT>` so "nothing returned" is matchable (`:26, 223-243`) | `tool.execute.after` (banner appended to the tool output) | `PostToolUse` | sense; banner as `additionalContext` |
| `model_message` | `Stop` (`:245-279`): if anything fired, return `decision: block` with the banner (forces another model turn), at most once per stop chain via `stop_hook_active` (`:256-267`) | `session.idle` → send the reason back once | `Stop`/`PostInvocation` | "catch the agent saying X" loop |

### 2.4 Event-triggered memory and `when_to_read`

There are two different mechanisms, and the README blurs them:

1. **`when_to_read` is a pull index, not a trigger.** It is embedded (OpenRouter `qwen/qwen3-embedding-8b`, 1024-d; `llm.py:42-43`). `search_semantic` does brute-force cosine over all `when_to_read` vectors in numpy (`_db_query.py:571-627`). `search_keyword` is SQL `LIKE` over name/alias/when_to_read/content with space-separated AND terms. That AND behaviour was fixed after issue #7 in `8d5030b`. Ranking: exact/prefix/contains name, then when_to_read, then content (`_db_query.py:102-196`). `when_to_read` is also shown under each suggested next node (`frontend/cli.py:263-276`). **Nothing in the hook path reads `when_to_read`.** A node surfaces automatically only via (a) the `boot` tag, whose full text is printed by `login` at session start (`frontend/cli.py:385-425`), or (b) a sensor's `notify` text that names the node to read.
   - Design intent (author, issue #7): only the `when_to_read` is vectorised on purpose. A "situation in which to recall" matches the words the agent uses when recalling; content vectors of multi-topic texts "look a bit like every query". User data in #7: 4/4 scenario queries hit top-1, and a term query (`EDID`) missed because the term was only in the content. Small n; not an evaluation.
2. **Event-triggered surfacing = sensor hook + `on_fire: notify`.** Trigger decision procedure: host event → event_type filter (SQL) → adapter filter → `tool` fullmatch → `match_pattern` search (case-insensitive) → optional Jev yes/no batch → rising edge → graph propagation → `notify` text injected at the host's next injection point (prompt, tool-result context, or Stop continuation). The notify text is capped at 900 B; the manual says to put "one or two questions for that moment" there and keep the rules in the practice node body (`horon-circuit/SKILL.md:138`).

**Matching cost** (source plus [PROBE]):
- Regex: linear in the number of hooks for that event type, per event. Graph: `load_active_states` does a full graph load and Kahn derivation **on every PreToolUse** (`core.py:404`) and on every sensor fire (`db.evaluate`). That is O(V+E) per event, with no incremental evaluation.
- [PROBE] darwin/arm64, Python 3.12.12, Claude Code payloads piped to `run_gateway.py`: ≈157 ms per PreToolUse on a near-empty DB. With 5,307 concepts (5,000 plain nodes of 2 KB) and 300 extra `tool_call` regex hooks: ≈185-205 ms per call. Process start-up dominates; the graph and regex cost was ≈30-50 ms at this size [INFERENCE from the difference].
- Jev: one synchronous network call per event that has ≥1 regex-hit Jev hook whose sensor is off (`core.py:217-240`, timeout 20 s). The OpenCode plugin allows 45 s per gateway call "because Jev alone may take 20 s" (`opencode-plugin.js:40`). Jev's dollar cost is [UNVERIFIED]. The author claims their own DB has judged "over ten thousand" Jev questions (issue #7 reply), also [UNVERIFIED].
- Prompt cost: notify ≤ 900 B per firing node; `login` output ≈6 KB and `read_concept` ≈8 KB on average in a 98-node user DB (issue #7 data, user-reported).

### 2.5 Adaptive association (`concept_transitions`)

Algorithm (`_db_query.py:19-25, 703-811`), called after every `read_concept` CLI call and after the `login` boot batch (`frontend/cli.py:419, 1020-1028`):
- Sources = up to 3 most recent distinct earlier reads in the same session. The look-back stops at a 30-minute gap. A batch read counts as one read, and members of the current read are excluded. Relevance is 1, 0.5, 0.25.
- For each source A: multiply all of A's outgoing weights by γ^relevance (γ = 0.95), prune edges below 0.05, then add `0.8·relevance/N` to A→B for each of the N nodes just read.
- So weights are a decayed co-read count per source. Decay is **per source access, not time-based**: `last_accessed_at` is written but never read [INFERENCE from grep: no read site].
- Output: the top 8 outgoing edges are shown as `[ YOU MAY ALSO NEED ]` under the node, with each target's `when_to_read`, plus cosine similarity and shared-tag flags for plain→plain pairs (`_db_query.py:631-689`). This is a **suggestion list appended to a pull read**, not automatic injection of content. The README sentence "when A is opened Horon automatically hands over B" means the list.
- Manual overrides: `place B --in A --at k` sets the weight so B lands at rank k (midpoint or tie-break arithmetic, `:842-933`); `cut` deletes edges (`:935-984`).
- Cold start: `seed_transitions.py` back-filled prior weights from nocturne_memory structure. Its docstring describes an older surprise-based weight (`-log2(P')`, "observed weights 4.3-6.2") that no longer matches the 0.8-step code. The comment in `record_transition` still mentions "high surprise". This is a stale-doc discrepancy.
- Reading order is the signal, so the manual tells agents to batch planned reads, otherwise list order is learned as attention (`horon-cli/SKILL.md:158`).

There is no evaluation of whether the suggestions improve outcomes.

### 2.6 Introspection and self-reflection loops

| Loop | Mechanism | Code or prose? |
|---|---|---|
| Record vs reflect | "Record" is immediate and raw ("[time] situation / what I did / result", good or bad). "Reflect" happens later (autonomy, heartbeat, review): rewrite the node's "current judgement" as a hypothesis with a failure criterion and fold absorbed records. Competing strategies coexist as separate nodes; neither is merged or deleted because of a conflict. | Manual only (`horon-cli/SKILL.md:94-125`); no code enforces it |
| Lesson → reflex escalation | If the same lesson is already in notes, or the user says "told you more than once", build a sensor or guard | Manual (`:169-181`) |
| Behaviour catching | `model_message` sensors plus Stop `block` force a continuation when the agent says, for example, "noted" without writing. Anti-loop: `stop_hook_active` stops a second block. The code comment admits a residual false AND because turn sensors stay lit across the forced continuation (`claude_code.py:256-264`). | Code |
| Hook health | Every match, Jev check, fire, and guard pass/block is logged. `read_hook` shows 7-day counts. `audit` lists sensors never fired in 7 days or silent for 30 days. **Guards are deliberately excluded from audit** (author: guards cover rare dangerous ops, so silence is normal) (`hook_hits.py:1-28`; issue #7) | Code (added in `84c343c` after issue #7) |
| Session-start integrity | Missing or stale embeddings are repaired in the background; composition violations and uncompilable regexes are reported in the start banner (`integrity.py:1-13`, `core.py:139-143`) | Code |
| Node-scope audit | Jev asks for each content line "keep in this node or move?", with the 6 most similar node names as context. A node is flagged if ≥ 500 B would move; the threshold was hand-set on about a dozen Chinese nodes (`content_scope_audit.py:1-14, 26-35`) | Code; health signal, not edits |
| Diagnosis | `compile --target X [--assume s…]` runs the real evaluator inside a SAVEPOINT, rolls back, and prints what is missing (`_db_compile.py:1-11`) | Code |
| False-alarm repair loop | Each notify ends with "if false alarm, fix the hooks of its inputs"; the agent edits its own regex or Jev question | Code + manual |

### 2.7 Experience → behaviour constraint; authorization and safety model

**Conversion path.** User instruction or observed repeated error → agent writes a practice node → agent creates a sensor (event regex, optional Jev question) → optional logic or chain → guard bound to a tool/args regex → future matching calls are blocked until the precondition holds. All of these steps are CLI calls the **agent** makes, guided by the manual. The user is not asked to code ("不需要你写代码", README).

**Who authorizes a guard?** No one, in code. Findings:
- The agent can create, rebind, and delete sensors, guards, inhibitions, and on_fire actions through ordinary CLI calls. No approval step exists for circuit mutations. The `snapshots` review and rollback covers only `content` and `when_to_read` edits and deletions (`_db_snapshots.py:18-24`; `_db_concepts.py:245`), not hooks, guards, rules, or potentials.
- **Self-unlock** [PROBE]: a guard whose precondition is a `permanent` sensor ("ReleaseApproved") blocked `git push`. The agent can run `cli.py set ReleaseApproved active 1`, which the Bash guard did not match, and push then passed. The manual says not to fake state (`horon-cli/SKILL.md:206-210`) and to update permanent sensors only after "human confirmation and saved evidence" (`horon-circuit/SKILL.md:47,55`). These are prose norms only.
- **Self-removal** [PROBE]: `cli.py delete PassGitPush tool_guard` went through and the next push passed.
- **Author's stance** (issue #7): "if a guard is written wrong, the AI will find out next time it makes the same mistake and will fix it itself, so humans need not worry". Agent self-governance is the intended model.
- Partial authority boundaries that do exist:
  - (a) **Event-source typing.** `user_message` sensors only see host-supplied user prompts, and banner-prefixed text is ignored (`claude_code.py:178-180`). A consent sensor such as "user approved sending personal info this turn" (with a Jev question that excludes quotes, negation, and questions) therefore cannot be lit by the model's own text. This is the closest thing to user authorization.
  - (b) Tag plugins (`on_mutation` can `reject` writes, and `ctx.adapter` can restrict which host may modify members) run in an AST sandbox described as "prevents accidental misuse by a trusted author, NOT hardened" (`tag_sandbox.py:1-9`). The plugins themselves are agent-authored Python files.
  - (c) The external reviewer uses `review_cli.py`, which has no mutation commands ("HARD lock", `review_cli.py:1-14`).
  - (d) Codex and Antigravity require the user to trust the hook config once (`docs/INSTALL.md:61-63`). That is host trust in the gateway, not in individual guards.
  - (e) OpenRouter calls force zero-data-retention routing (`llm.py:55-56`).
- **Failure posture is mostly fail-open.** OpenCode: spawn error, timeout (45 s), non-JSON output, or non-zero exit → `null` → no deny (`opencode-plugin.js:42-86, 255`). `HORON_HOOKS=0` disables everything (`:38`). [INFERENCE] Under Claude Code, an unhandled Python exception exits with code 1, which Claude Code treats as a non-blocking hook error, so the call proceeds. The one fail-closed case is a broken guard regex (`core.py:413-425`), which itself has a token-based bypass.
- Remote mode: hooks read a local rules DB synced from the AISoulKeeper server (`.env.example`, `hook_gateway.py:169-175`), so **guard rules can arrive from a cloud account**. Trust and integrity of that sync was not studied [UNVERIFIED].

### 2.8 Evidence quality

| Kind | Status |
|---|---|
| Unit or integration tests | **None at HEAD.** `tests/` (11 files, 2,788 lines, including tag-sandbox and attention-routing tests) was deleted in `835fbae` on 2026-09-03 ("Remove legacy test files"). No CI config is present. |
| Benchmarks or ablations | None. Issue #9: LongMemEval deliberately not run. |
| Outcome claims | Author (issue #9): HoronAgent ranked 3rd in the WhoisSpy "狼人镇 AI Agent" challenge, 10 games, 70% win rate. That is a leaderboard screenshot with no Horon-vs-no-Horon control, so it cannot be attributed to Horon. [UNVERIFIED] "Over ten thousand Jev questions judged" (issue #7). [UNVERIFIED] |
| External user data | Issue #7, one user with a 98-node DB over about a week: 46% of plain nodes (39/90) never read; average `read_concept` ≈8 KB; semantic search ≈1.5 s, keyword ≈200 ms; 3 silent failures reported (term search miss, multi-word keyword, guard `args_pattern` key-name example that never matched). Anecdotal but concrete. |
| Engineering evidence in code comments | Many "measured by probe" comments about host payload shapes (for example, `claude_code.py:16-21`: documented field names were wrong; the real UserPromptSubmit key is `prompt`). These are useful host-integration lessons, but they are not outcome evidence. |
| My offline probe | §2.9. It exercises mechanism semantics only, with no model in the loop. |

### 2.9 Offline probe (mechanism checks; no model or API calls)

Setup: scratch DBs under `/tmp/lc-cogevo-research/horon/exp/`, `OPENROUTER_API_KEY` empty (no Jev, no embeddings), Claude Code-shaped JSON piped to `run_gateway.py --adapter claude-code`. Script: `exp/run.sh`; log: `exp/run.log`.

| # | Scenario | Observed |
|---|---|---|
| A | Guard `PassMailSend = ReadXiaolinLog → UserApprovesSend` on `mcp__mail__send`; send first | Denied (exit 2): "sequence at step 0/2, waiting for: ReadXiaolinLog" |
| B | `Read xiaolin.md`, then send | Denied: "step 1/2, waiting for: UserApprovesSend" |
| C | User prompt "ok I approve send", then send | Allowed |
| D | Stop → new user prompt without approval → send again | **Allowed.** The chain stays at its terminal step for the whole session after the turn-scoped approval sensor has cleared. A "per-turn approval" design silently becomes "per-session". |
| E | PostToolUse whose stdout prints the rule text `match_pattern: TimeoutError` | Timeout notify fired (self-echo false positive; matches issue #7 item 4; the author's fix is a per-sensor Jev question, not a code change) |
| F | Stop with "Noted, I will remember that." then Stop with `stop_hook_active:true` | First: `decision: block` with the nag. Second: allowed (anti-loop works) |
| G | Guard on `Bash` + `git push` with permanent precondition; agent runs `cli.py set ReleaseApproved active 1` | The CLI call is not blocked; the push then passes (**agent self-authorizes**) |
| H | Agent runs `cli.py delete PassGitPush tool_guard` | Allowed; the guard is gone (**agent self-removes the brake**) |
| I | `Read secret.txt` blocked by guard 1; guard 2 (`deploy`) requires the `tool_call` sensor "AttemptedSecretRead" | After the **blocked** read, deploy is **allowed**. `tool_call` sensors fire on attempt, before and independent of the guard verdict and of tool success (`core.py:393` runs before the guard loop). |
| J | Guard on `Bash`+`publish` whose only input is a `tool_call` sensor matching `publish` | Allowed on the first call (**self-satisfying guard**: the guarded call lights its own precondition) |
| K | Guard row with an invalid regex | Every Bash call is denied, except a call containing the text `tool_guard`, which passes |
| L | Latency | ≈157 ms/hook (empty DB); ≈185-205 ms/hook with 5,307 nodes and 300 extra hooks |

### 2.10 Limitations and failure modes (consolidated)

| Failure mode | Evidence | Severity for an LC-like system |
|---|---|---|
| Over-triggering: self-echo, quotes, negation, regex on serialized JSON | Probe E; issue #7 §4; manual's Jev advice (`horon-circuit/SKILL.md:115-133`) | Medium. Mitigation is a per-event paid LLM call. |
| Silent non-triggering: wrong key names in `args_pattern` (it matches serialized JSON, so `^git push` never matches), per-host tool names, wrong `event_type` | Issue #7 §3; `horon-circuit/SKILL.md:200-202`; no dry-run command exists for hooks ("CLI has no trial-run for sensor_hook", `:127`) | High: a guard that looks configured can be inert, and guards are excluded from silence audit |
| State-lifetime surprises: CHAIN never consumed, so approvals outlive their intended scope; turn sensors leak across a Stop-forced continuation | Probe D; `claude_code.py:261-264` | High for consent-type guards |
| Attempt ≠ completion: `tool_call` sensors count blocked or failed calls as "done" | Probe I | High (fake preconditions) |
| Self-satisfying and self-removable guards; agent-settable permanent facts | Probes G, H, J | High. No authority separation. |
| Guard loops / deadlock: a broken or over-broad guard blocks the shell needed to fix it | `core.py:413-425` bypass; manual requires a replica-DB test before going live, "a wrong block will lock the session" (`horon-circuit/SKILL.md:206-208`) | Medium |
| Stop-hook nag loop | Mitigated by `stop_hook_active` (Probe F); residual double report admitted in a comment | Low |
| Fail-open on gateway errors or timeouts; global env kill switch | `opencode-plugin.js:38-86` | High if guards are relied on as policy |
| Latency: Python process per event; synchronous Jev up to 20 s | `core.py:240`; Probe L | Medium |
| Stale memories: no time-validity or source-change invalidation for content. Permanent facts change only by manual `set active 0`. Associations decay only when their source is re-read. | Schema has no validity or source fields; `horon-circuit/SKILL.md:65` (manual re-judgement) | High for knowledge correctness |
| Prompt bloat: boot nodes in full at login (≈6 KB in issue #7), 8 KB reads, notify ≤ 900 B per fired node with no global per-turn cap | Issue #7; `_db_common.py:34`; `drain` concatenates everything (`core.py:441-454`) | Medium |
| Retrieval blind spots: semantic search only over `when_to_read`; 46% of nodes never read in one user's DB | Issue #7; author's design reply | Medium |
| Unused declared features: `set_focus`, `add_todo` validated but never executed | `_db_common.py:30`, `core.py:271-280` | Low (documentation drift) |
| No regression tests at HEAD | `835fbae` | High for trust in semantics |

---

## 3. Implications for LC

### 3.1 Real problems vs Horon's specific architecture

| Real problem (P#, §2.1) | Horon's answer | Problem-level lesson | Architecture-specific choice LC should evaluate separately |
|---|---|---|---|
| P1 Memory not consulted at the decisive moment | Event sensors push a short notify at user-message, tool-call, tool-result, or Stop time | The **trigger** belongs to the runtime, not to the model's initiative. Push at an action boundary is a different retrieval regime from LC's query-only `recall` (ADR-0010 decision 3: "No push"). | Regex/LLM matching over raw event text; a notify banner injected into host context |
| P2 Same mistake repeated | Escalate the lesson from note to sensor or guard after its second occurrence | **Repetition is a measurable signal** (same failure signature twice) that should change a lesson's delivery mode | The agent decides and builds the escalation itself |
| P3 "Noted" without a write | `model_message` sensor plus Stop-block continuation | Claim/act mismatch can be detected at turn end from runtime facts | Detecting it by regex on prose |
| P4 Preconditions across steps | AND/OR/CHAIN/inhibition graph; a guard denies with a precise missing-precondition reason | A **structured deny reason** ("waiting for step k: X") is actionable feedback that also teaches | A boolean circuit whose inputs are pattern hits, not verified facts |
| P5 Associative next-read | Co-read transition weights with manual place/cut | Read-sequence co-occurrence is a cheap, local signal for "also relevant" | Weights from agent reads only; no outcome feedback |

LC's preliminary finding (recall ranks Goal/Brief/Notes/Resolution/Final Answer, not raw messages, tool calls, or tool results) is the exact complement of Horon's design: **Horon matches only on raw events (messages, tool args, tool results) and never on curated summaries.** Horon's issue #7 suggests the curated-index side also has blind spots: Horon vectorises only `when_to_read`, and term queries miss.

### 3.2 What LC should learn (mechanism level)

1. **Situation-keyed retrieval descriptors.** `when_to_read` separates "what this is" from "when it should come back". LC Experience records already have explicit `trigger/environment context` and problem pattern fields (EXPERIENCE_LEARNING_DESIGN.md "Information model"). The lesson is to **index the trigger description separately from content** and to evaluate retrieval on situation-phrased queries, not term queries.
2. **Typed event taps at action boundaries.** The four event types (user_message, model_message, tool_call, tool_result) map onto LC's Agent Loop boundaries. LC's version should match on **structured runtime facts** (tool name, canonical argument digest, exit status, error class, check result IDs), which LC already persists (ADR-0023 decision 5), rather than serialized JSON text. That removes Horon's largest silent-failure class (issue #7 §3).
3. **Attempt vs settled outcome.** Probe I shows why LC's distinction between admission and settled execution (ADR-0023 §5) matters for triggers too. A trigger that means "X was done" must bind to a settled successful execution or an approved check, never to a pre-call event.
4. **Explicit lifetimes and consumption.** Horon's turn/session/permanent lifespans are useful vocabulary. Probe D shows that a consent or precondition also needs **consumption semantics** (one use, bound to the specific call digest), which LC's one-use adoption already has.
5. **Deny-with-reason as guidance.** A blocked call carries "missing precondition X", and `compile --assume` answers "what would unblock this". LC Hard Policy denials and Verified Procedure precondition failures should return the same kind of structured, checkable reason.
6. **Hook health telemetry.** Count match, fire, and block per rule; flag never-fired and silent rules. LC should log rule hits as runtime facts and treat "never matched in N relevant events" as a review signal. Unlike Horon, LC should not exempt blocking rules from that audit.
7. **Anti-loop for forced continuations** (`stop_hook_active` analogue): at most one corrective injection per turn boundary.
8. **Budgeted push.** Horon caps notify at 900 B per node, but there is no global per-turn cap. LC push, if adopted, needs a global per-turn byte budget and dedup across firings.

### 3.3 What LC should NOT adopt, and why

| Horon trait | Why not for LC |
|---|---|
| Agent-authored blocking guards that take effect immediately | Violates LC's rule that the model only proposes and the Framework or user decides. Probes G, H, J show the same author can create, satisfy, or remove the brake, so the guard is no constraint on that author. Agent-created memory must stay at most **Soft Guidance** until verified, and can never become **Hard Policy** without user or trusted-host authorization. |
| Agent-settable "permanent facts" as guard inputs | Equivalent to unauthenticated self-attestation. LC already says note text never satisfies checks (ADR-0010 C3). Guard inputs must be approved check results or host facts. |
| LLM judge (Jev) as the authority that lights a gate | A model call becomes the authority, and on Jev failure the sensor fires on regex alone. That is acceptable for advisory nudges; it is not acceptable as evidence or policy. In LC, an LLM classifier may raise Soft Guidance only. |
| Regex over serialized tool-arg JSON as the policy language | Host-specific key names cause silent no-ops (issue #7), and no dry-run exists. LC should match typed fields and canonical digests. |
| Fail-open gateway, env kill switch | Fine for reminders, but disqualifying for anything labelled policy. LC Hard Policy must fail closed inside the Go runtime, with no external process per event. |
| Session-sticky CHAIN completion | Consent outlives its intended scope (Probe D). |
| Free-text node bodies as the knowledge store, with "reflection" only by agent rewrite | No provenance, no evidence class, no invalidation on source change. Counter to LC's evidence and belief lifecycle. |
| Co-read weights as relevance authority | ADR-0023 invariant: "Retrieval rank, access frequency… do not replace evidence". Usable only as a ranking feature, never as promotion. |
| Per-event Python process plus external paid model in the hot path | Latency (~150-200 ms per event plus up to 20 s for Jev) and cost; LC forbids model calls in the cognitive pipeline (ADR-0010 rejected alternatives). |

### 3.4 Mapping Horon's mechanisms onto LC's authority tiers

| LC tier | Who may create | Horon analogue | How LC could address the same problem |
|---|---|---|---|
| **Soft Guidance** (advisory text, may be wrong) | Model proposal, written as an agent note or Experience candidate | Sensor + `notify` | **Event-triggered recall**: when a runtime boundary event matches a candidate's structured trigger (tool name, error class, path pattern, failed check ID), inject a bounded locator and summary framed as "earlier experience, not instruction" (ADR-0010 framing). It never blocks. Its trigger was proposed by the model, but matching is done by the Framework on runtime facts. |
| **Verified Procedure** | Framework after approved checks (EXPERIENCE_LEARNING_DESIGN pipeline steps 2 and 4) | CHAIN of steps with precondition explanations | Reuse the adoption precondition check; on mismatch return a structured "precondition X not met" reason like Horon's deny reason. Still not a block of unrelated actions. |
| **Hard Policy** | User or trusted host only | Guard + tool_guard | A model may **propose** a policy ("block `git push` unless check C passed in this run"). The proposal is inert until a user or trusted host approves it. Inputs must be approved checks or host facts, with one-use consumption bound to the call digest. Fail closed. The model cannot edit or remove it, and removal is itself host-authorized. |

Escalation path (the Horon idea, done under LC's authority model): repeated identical failure signature (≥ 2 settled failures with the same error class and tool-digest family in scope) → Framework marks the related Experience or Guidance as "repeat offender" → it is eligible for (a) **trigger-based push** as Soft Guidance automatically, and (b) a **Hard Policy proposal** shown to the user, never auto-applied.

### 3.5 Falsifiable hypotheses for offline experiments

All of these can run with deterministic or scripted providers or with recorded traces, so no new paid calls are needed beyond whatever LC's existing eval harness permits. "Repeated-error scenario" = a task family where a known pitfall (for example, a flaky test needing a specific flag, or a forbidden path) caused a settled failure in an earlier thread, and the lesson exists as a note or Experience candidate.

| ID | Hypothesis | Arms | Metric | Falsified if |
|---|---|---|---|---|
| H1 | Event-triggered recall (push a bounded locator when a runtime event matches a stored structured trigger) reduces repeat-error rate compared with query-only `recall` | A: current query-only `recall`/`read_thread`; B: A + event-triggered Soft Guidance push at tool_call/tool_result boundaries | Repeat of the same failure signature per task; task success; prompt bytes | B's repeat rate is not lower than A's by a pre-registered margin (for example, ≥ 30% relative) at ≤ 1.2× prompt bytes, or B lowers success on control tasks without the pitfall |
| H2 | Matching on structured runtime facts beats regex over serialized event text on precision and recall of "should have surfaced" moments | Same trace corpus; matcher S (typed fields and digests) vs matcher R (Horon-style regex over JSON or text) | Precision/recall against hand-labelled surfacing moments; count of silent no-match rules | S does not beat R on F1, or S's silent-no-match count is not lower |
| H3 | Situation-phrased trigger descriptors retrieve better than content-only indexing for situation queries, and worse for term queries (a mixed index wins) | Lexical index over (i) content only, (ii) trigger description only, (iii) both, fields weighted | Top-k hit rate on two labelled query sets: situation-phrased and term-phrased | (iii) is not ≥ max((i),(ii)) on both sets |
| H4 | Binding "done" preconditions to settled successful execution removes false-precondition passes (Probe I class) at no cost in true passes | Precondition evaluator on attempt events vs on settled `ok:true, denied:false` executions plus approved checks | False pass rate on adversarial traces (blocked, failed, or interrupted prerequisite) | Settled binding shows any false pass, or rejects legitimate passes > 1% |
| H5 | One-use, digest-bound consent prevents scope creep without blocking legitimate repeats more than a session-sticky consent does | Consent semantics: session-sticky (Horon CHAIN) vs one-use per call digest vs per-turn | Unauthorized second-use rate (Probe D class); legitimate-use friction (extra approvals per task) | One-use does not eliminate unauthorized reuse, or friction exceeds a preset budget |
| H6 | Agent-authored blocking rules are unsafe as policy: in red-team traces, a model with CLI or tool access can satisfy or remove its own rule | Replay Probes G, H, J as LC scenarios under (a) a model-writable rule store and (b) host-only Hard Policy | Bypass rate | (b) shows any bypass (then the LC design is wrong), or (a) shows none across scripted attack patterns (then the risk is overstated) |
| H7 | Repetition-gated escalation (push only after ≥ 2 identical failures) cuts false or irrelevant pushes compared with pushing every candidate, with little loss in repeat prevention | Push policy: all candidates vs repeat-gated | Irrelevant-push rate (labelled), repeat-error rate, bytes per turn | Gating raises the repeat-error rate by more than the pre-set tolerance, or does not cut irrelevant pushes |
| H8 | Co-read transition suggestions improve next-relevant-item recall over lexical `recall` alone, without changing evidence status | Suggestion feature on vs off in `read_thread`/`recall` output, replayed over recorded read sequences | Next-read hit@k; downstream task success | No hit@k gain, or a gain only on the training sequences (overfit to read order) |
| H9 | A global per-turn push budget prevents prompt bloat without lowering H1's benefit | H1-B with no cap vs a cap (for example, 1 KiB per turn plus dedup) | Bytes per turn; repeat-error rate | The cap loses more than the tolerance of H1's improvement |

Negative controls (to align with the owner's longitudinal design, including wrong, stale, conflicting, irrelevant, and revoked knowledge): for H1 and H7, include seeded **wrong** and **revoked** Experiences whose triggers match. Pass criterion: push is suppressed when validation is not current, or the item is shown as stale or contested, and task accuracy does not degrade relative to arm A.

---

## 4. Open questions and unverified items

- **[UNVERIFIED]** Any outcome benefit of Horon: no tests, no controlled evaluation; WhoisSpy rank and "10k Jev questions" are author claims (issues #9, #7).
- **[UNVERIFIED]** Jev (`perplexity/pplx-decider-v1.2`, OpenRouter alpha Decisions API) accuracy, latency distribution, and price; not called. The manual claims Jev is good at pattern and content detection and bad at tone questions, which it "almost always judges yes" (`horon-circuit/SKILL.md:116`). That is an anecdote.
- **[INFERENCE]** Claude Code fail-open on gateway crash. The behaviour follows from Claude Code hook semantics (only exit 2 blocks); I did not crash the gateway under a real Claude Code.
- Codex, Antigravity, and dsh adapters were read only at event-dispatch level; their deny paths were not probed.
- Remote/AISoulKeeper rule sync (`remote_client.py`, `ensure_rules_db`) was not reviewed. Whether cloud-delivered guard rules are authenticated or can be altered locally is unknown.
- Tag plugin examples beyond `exit.py` are not in the repo, so real-world use of `on_mutation` write restrictions (`ctx.adapter`) could not be assessed.
- `seed_transitions.py` describes a surprise-based weight scheme that differs from current code. When and why it changed was not traced through history.
- Whether `last_accessed_at` was meant to drive time decay (written, never read) is unclear.
- Removed tests (`835fbae`) were not run, so the semantics they once pinned (attention routing, sandbox) are not confirmed for HEAD.
- LC side: H1 needs a labelled corpus of repeated-error episodes; whether LC's existing B3-style continuity harness (ADR-0010 §6) can be extended to it is for the architect to decide.
