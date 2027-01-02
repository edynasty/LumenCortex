# DAP Program Debugger

Program debugging is separate from Agent safe-boundary stepping. The original P0 experiment is retained unchanged. Production transport is `internal/debugger/dap`.

## CLI and ACP sessions

Set `features.dap` in `lumencortex.yaml` or legacy `lumencortex.json`. For example, to let an ACP user opt in without granting attach or arbitrary expression evaluation, put this in the global configuration:

```json
{
  "features": { "dap": "on-demand" },
  "dap": {
    "discover": true,
    "maxSessions": 4,
    "lifetimeSeconds": 900,
    "allowAttach": false,
    "allowEvaluate": false
  }
}
```

- `off` (default): no debugger manager, adapter discovery or session grant. `/debug on` cannot override it.
- `on-demand`: in a trusted workspace, ACP `/debug on` grants the current session access. A normal prompt, including one asking to debug a program, does not. The non-interactive CLI has no slash commands, so `agent` and `resume` do not grant access in this mode.
- `auto`: a trusted full-access session with an available adapter may activate debugging with `use_extension` (`action: "describe"`, `extension: "debugger"`), then invoke a listed method using `action: "call"`. `/debug off` prevents automatic activation.
- `always`: grant access automatically in trusted CLI `agent`/`resume` and ACP sessions. This does not launch a target.

In ACP, `/debug status` checks the current state. `/debug off` revokes access and closes owned adapters, including in `always` mode. The override lasts for the current session binding, not a future binding, and never edits the configuration. `/debug on` can enable it again if permitted. Grants do not carry over to other sessions. The Agent sees `debug_start` and related tools only with a grant, workspace trust and `full` policy, subject to normal tool filters.

Only the global `dap` settings supply adapter commands and permissions. When enabled in a trusted workspace, discovery probes installed LLDB, Delve, debugpy and js-debug at engine open, even before an on-demand grant. It installs nothing. Set `discover` to `false` to use only `dap.adapters`: give each entry a unique `id`, a `language` and an absolute executable `command` (or see IntelliJ MCP below). A configured ID takes precedence over the matching preset. The manager defaults to 4 concurrent targets (1–16) and a 3600-second lifetime (1–3600) in trusted projects. Expression evaluation defaults on there; set `allowEvaluate: false` to disable it. Discovery does not guarantee that the platform sandbox will admit a launch.

`allowAttach` permits only a target prepared by the same run in its sandbox, never an arbitrary PID or endpoint. With `allowEvaluate` off, the Agent can still read a visible variable by name, but cannot evaluate arbitrary expressions or set conditional breakpoints. Both permissions default to false.

## Transport and lifetime

Strict CRLF Content-Length framing bounds headers to 8 KiB and messages to 4 MiB. At most 64 requests are outstanding. Response command and sequence must match their request. Events use a bounded queue: output may be dropped with a counter, critical-event overflow closes the connection rather than silently lose state. Reverse terminal/target requests are refused, never executed. Cancelled pipe writes are interrupted by deadlines. Adapter stderr retains bounded head/tail, not unbounded output.

The transport uses the existing `shell.StartManaged` admission and crash-guard lifetime. It reaps on adapter exit, connection failure, owner cancellation and close. Linux cgroup containment is required by the manager; process-group-only environments must not claim complete detached-descendant cleanup.

## Sandbox

`evalruntime.ProgramCommand` reuses the Eval launcher without creating a new kernel or RPC. Host configuration names executable, installation read paths, workspace, private directory and exact environment. Defaults do not inherit host credentials. Linux program mode requires verified caller isolation; unavailable isolation fails closed.

On Linux, set `LCX_EVAL_BUBBLEWRAP` to the absolute path of a dedicated, root-owned Bubblewrap executable and `LCX_EVAL_REQUIRE_CALLER_ISOLATION=true` in the CLI or ACP host environment. The launcher must verify that other callers cannot borrow its isolation grant. Setting the variables does not bypass this check or the cgroup requirement.

On macOS, program mode alone adds `mach-priv-task-port` and `system-debug` restricted to `target same-sandbox`. Ordinary Eval workers do not receive these permissions. The kernel originally denied both operations against LLDB's own fixture; narrow grants were driven by recorded denial logs, not a global sandbox exemption. Outside workspace writes and network remain denied. Foreign-sandbox attach is not implied by these grants. Every program profile (adapter, debuggee, command hook) may signal only processes of its own sandbox.

## Stops and session end

Every reference the Manager hands out carries the stop epoch that minted it: stack frames, including the top frames of a continue/step stop report, scopes and variables. After the next stop the reference is refused as stale, never forwarded to an adapter that may answer an unknown reference with an empty list. Frame ids and variables references are tracked separately: adapters such as Delve reuse one number in both, so a frame minted at the new stop does not make an old variables reference current.

An empty `exception_filters` list reaches the adapter and clears its exception breakpoints.

`debug.session.lost` means the adapter exited on its own. A stop the host chose (disconnect, revocation, run end, Manager close, lifetime expiry) ends as `debug.session.stopped`.

## Current verified behavior

`raw/dap-transport-race.json`: out-of-order request correlation, interleaved events, malformed/oversized/truncated frames and cancellation.

`raw/dap-five-adapter-integrated.json`: real sandboxed LLDB, Delve, debugpy and Node; real IntelliJ MCP Java session; initialized `value=42`, stack and owned stop. Engine tests cover separate Attach authorization, pinned prepared same-sandbox target, revocation and durable lifecycle. `raw/dap-real-ui.json` covers Desktop backend → Core → LLDB, including step into/out. Native Wails build/self-check passed; native interactive and Linux adapter acceptance are not claimed.

## IntelliJ MCP

Configure an adapter with `id`, `language` and `mcpServer`, not a command or DAP transport. The server must be a global MCP entry with `hostOnly: true`, an explicit endpoint, and `IJ_MCP_SERVER_PROJECT_PATH` pinned to the workspace. Core reuses the existing MCP registry; `hostOnly` excludes raw tools from Agent catalogs and rejects session-bound raw calls. It does not grant arbitrary IDE control to models.

The endpoint must be dedicated and empty before launch. Core permits one active session per configured server, retains IDE IDs internally, polls bounded status, and removes its breakpoints on stop. IDE sessions run under the external IDE's host authority, not the DAP process sandbox. Lost launch responses are reconciled without another launch. Unprovable cleanup retains `cleanup_failed` and prevents endpoint reuse in the manager. No IDE Attach or arbitrary target selection is exposed.

The existing control epoch, workspace path checks and evaluation grants apply. Read-only watches read visible frame values; arbitrary evaluation requires a separate grant. IntelliJ hit conditions are rejected when its toolset cannot represent them.

## Host configuration

Desktop reads only the absolute host `LCX_DEBUG_CONFIG` path. Oversized input, unknown fields, concatenated JSON and relative paths are rejected. Adapter commands/environment are not model or UI inputs. `raw/dap-host-config-regression.json` and `raw/dap-mcp-regression.json` record the targeted configuration and MCP checks.

Final transport evidence: `raw/dap-real-adapter-crash-matrix.*` kills the actual
LLDB/Delve/debugpy/Node adapter and observes process reaping, closed transport and
rejected subsequent requests. `raw/dap-stderr-drain.*` proves a 2 MiB stderr stream
drains without stalling and retains no more than 8 KiB. The four-language fault
experiment observes initialized input=41/value=40 and independently executes the
repaired program to PASS; it is not an LLM accuracy benchmark.

Effective Prompt and capability/schema-cost reports bind the same worker messaging
and authorized DAP tools as execution. Inspecting a catalog does not launch an
adapter, send a message or acquire a debug grant.
