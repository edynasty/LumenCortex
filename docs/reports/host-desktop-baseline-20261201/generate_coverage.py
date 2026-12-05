"""Generate a reviewed, exhaustive requirement-to-contract map, not RPC stubs."""
import argparse, collections, hashlib, json, pathlib, re, subprocess

parser = argparse.ArgumentParser()
parser.add_argument("--desktop", required=True, type=pathlib.Path)
args = parser.parse_args()
out = pathlib.Path(__file__).resolve().parent
core = out.parents[2]
DESKTOP = "5721539c755472fe6af64b59bb743c345a40cc4e"
CORE = "e1b169e7ae6d69a9bf35dd12bd0d85ff516b581c"
OLD = "618034763c447570b7d0cf207fa6fd5b04406a8c"
RC3 = "d0e631d4830ee82b2f1e91bc1367e8b1915928da"
prefix = "docs/desktop-2.0/host-integration/"
def show(repo, rev, file):
    return subprocess.check_output(["git", "-C", str(repo), "show", rev+":"+file])
b = json.loads(show(args.desktop, DESKTOP, prefix+"wails-binding-baseline.json"))
f = json.loads(show(args.desktop, DESKTOP, prefix+"frontend-call-map.json"))
calls = {x["method"]:x for x in f["bindings"]}
bindings = {x["method"]:x for x in b["bindings"]}
assert len(bindings)==len(calls)==191 and bindings.keys()==calls.keys()
assert len(b["emitted"])==len(f["events"])==5
catalog = show(core, CORE, "hostapi/methods.go").decode()
actual_methods = sorted(re.findall(r'^\s*Method\w+\s*=\s*"([^"]+)"', catalog, re.M))
assert len(actual_methods)==25, actual_methods
rows={}
groups={}
def add(g, names, phase, status, usecase, gates, note, existing=()):
    names=names.split()
    assert not set(names)&rows.keys(), (g,set(names)&rows.keys())
    assert set(names)<=bindings.keys(), (g,set(names)-bindings.keys())
    assert set(existing)<=set(actual_methods), (g,existing)
    groups[g]={"delivery_phase":phase,"status":status,"usecase":usecase,"gates":gates.split(),"requirements":note}
    for name in names:
        x=bindings[name]; y=calls[name]
        assert x["domain"]==y["domain"] and x["target"]==y["target"]
        rows[name]={"binding":name,"domain":x["domain"],"current_target":x["target"],
                    "signature":{"params":x["params"],"results":x["results"]},
                    "core_types":x["coreTypes"],"production_callers":y["callers"],
                    "unused_in_pinned_frontend":not y["callers"],"group":g,
                    "delivery_phase":phase,"status":status,"existing_host_methods":list(existing)}
# Mapping is based on user-visible behaviour, not name resemblance.
add("native_ui","GetBuildInfo HideWindow MissingDirectories PickNotebookExportPath PickNotebookFile SetMenuLocale TitleBarDoubleClick","DESKTOP","DESKTOP_ONLY","native window/menu/picker and UI state","HP-G19 HP-G20","No host method. Do not move OS UI to daemon.")
add("session_basic","CreateSession GetSession ListSessions UpdateSessionUI","HP-P1","MAPPED_NEEDS_PARITY","create/read/list/patch session","HP-G01 HP-G02 HP-G05 HP-G20","Preserve list [] vs null, goal/title and stable projections. Create needs durable mutation reconciliation at P2.",("session.create","session.get","session.list","session.updateUi"))
add("session_delete","DeleteSession","HP-P1C","PARTIAL","delete session with inspected worktree decision","HP-G03 HP-G14 HP-G15 HP-G20 HP-G23","Preserve typed refusal/dependent and cleanup disposition; never turn refusal into success. Durable receipt/reconciliation before IPC.",("session.delete",))
add("workspace_view","GetState OpenWorkspace","HP-P1C","PARTIAL","attach/read workspace view and active inventory","HP-G09 HP-G12 HP-G15 HP-G20","WS-01 single workspace composition first; explicit attachment, active-run inventory and multi-workspace switching in P3, no atomic full snapshot.",("workspace.describe","host.handshake","session.list","execution.get"))
add("workspace_native_selection","PickWorkspace PickContextDirectory PickContextFiles RevealInFinder SessionRevealInFinder","HP-P3","GAP","native chooser/reveal plus scoped host path selection/validation","HP-G14 HP-G15 HP-G20","Native UI stays Desktop; host canonicalizes workspace/session path; selection is not write authority.")
add("session_creation_context","CreateSessionWithContext CreateSessionWithRuntime","HP-P3","GAP","session creation with scoped attachments/runtime checkout intent","HP-G14 HP-G15 HP-G20 HP-G23","Do not copy internal metadata; typed attachment/worktree intent, trusted host derives execution authority.")
add("message_history","MessagePage RecentMessages","HP-P1C","PARTIAL","stable transcript projection and pagination","HP-G02 HP-G05 HP-G20 HP-G22","Pin nested content/origin/tool pairing; HB-RC3-03 and 04; no raw Core JSON as UI contract; oversized row visible and not skipped.",("session.messages",))
add("start_run","StartAgent ContinueAgent","HP-P1C","PARTIAL","start or continue conversation with user-selected constraints","HP-G03 HP-G04 HP-G09 HP-G14 HP-G20 HP-G23","Explicit budget/steps/tool limits/denylist/delegation and interactive intent; debug via negotiated capability P4; no dropping a safety constraint.",("execution.start","execution.get","execution.receipt"))
add("stop_run","CancelSubtree","HP-P1C","PARTIAL","run-bound stop vs explicit session-subtree stop","HP-G10 HP-G14 HP-G20 HP-G23","Existing UI stop reaches descendants even with idle parent; do not fall back to unbound cancel for stale epoch; later P3 bind subtree to current authorized inventory.",("execution.cancel",))
add("workflow_approval","GetWorkflowSummary ApproveWorkflowGate","HP-P1C","GAP","typed workflow summary and human-gate decision","HP-G03 HP-G14 HP-G20 HP-G23","APR-01; explicit gate identity/version and trusted actor. checks.approve is a different operation.")
add("check_result","GetSessionChecks AcceptCheck","HP-P1C","GAP","session check summary and result acceptance","HP-G03 HP-G14 HP-G20 HP-G23","Distinct from project check-set approval; keep result/epoch/evidence binding.")
add("check_evidence","GetCheckResults GetCheckArtifact","HP-P3","GAP","bounded session verification evidence","HP-G14 HP-G20 HP-G21 HP-G22","Read scoped artifacts; no path or raw sensitive data escape.")
add("tool_policy","GetToolPermissions SaveToolPermissions","HP-P1C","GAP","effective denied-tool policy and validated update","HP-G14 HP-G20 HP-G24","PERM-01/02; existing Desktop tool-permissions.json policy must move to one host-owned authority, merge with per-run narrowing; fail closed on invalid policy.",("tools.capabilities",))
add("workspace_trust","TrustWorkspace","HP-P2","GAP","trusted user decision with current config digest","HP-G12 HP-G14 HP-G15 HP-G24","Host owns config writer; explicit local user confirmation; stale digest fails; selection not implicit trust.")
add("task_view","GetTaskState","HP-P1C","PARTIAL","typed task-state and notification read projection","HP-G02 HP-G05 HP-G06 HP-G07 HP-G20 HP-G21","Map nested Task State/TaskMark to stable DTO; preserve pending edits, result/ACK/disposition distinction, opaque revisions.",("task.state.get",))
add("task_edit","EditTaskNote EditTaskReference SetTaskBrief ResolveThread","HP-P3","GAP","typed user task-state edits and resolution","HP-G10 HP-G14 HP-G20 HP-G23","Reuse original task inbox/version/authority; ResolveThread actor server-derived; no client lifecycle ledger.")
add("task_control","StartProposedTask GetWorkerMessages SendWorkerMessage ConfigureHub ControlHub GetHubView GetWorkerTree","HP-P3","GAP","delegation/proposal, worker messages and Hub control/read projection","HP-G10 HP-G11 HP-G12 HP-G14 HP-G20 HP-G23","Original launch contract, command receipts, budgets, result pull and disposition; idle-parent Stop and no replay; HB-RC3-04/05.")
add("subagent_tree","GetSubagentTree","HP-P1","MAPPED_NEEDS_PARITY","child tree projection","HP-G05 HP-G14 HP-G20 HP-G21","Scope, withdrawn content, run generation and explicit recovery unavailable until P3.",("subagents.tree",))
add("child_model","MigrateSubagentModel","HP-P3","GAP","contract-aware model migration or explicit successor","HP-G11 HP-G14 HP-G20 HP-G23","No model switch on same immutable launch contract unless existing authorized semantics allow; explicit successor when required.")
add("session_events","GetRuntimeEventDetails QueryRuntimeEvents ResumeRuntimeEvents GetExecutionTimeline GetRunSnapshot","HP-P1C","PARTIAL","session event replay and stable timeline/evidence projections","HP-G02 HP-G05 HP-G06 HP-G07 HP-G08 HP-G20 HP-G22","Do not expose internal event data wholesale. Apply cursor only after authoritative update. P3 adds multi-scope live recovery and budgeted re-verification.",("events.query","events.subscribe","execution.get"))
add("hub_events","StartHubEvents StopHubEvents","HP-P3","GAP","Hub scoped subscription/reattach","HP-G06 HP-G07 HP-G08 HP-G12 HP-G16 HP-G20","Stop subscription not Hub/runtime; one logical view with bounded replay/resync.")
add("file_read","ReadWorkspaceFile SessionReadWorkspaceFile","HP-P1","MAPPED_NEEDS_PARITY","guarded checkout-relative read","HP-G14 HP-G15 HP-G20 HP-G22","CORE-REQ-02 read implementation integrated into RC3. Keep read-only, revision and symlink/state denial.",("files.read",))
add("file_navigation","ListDir SessionListDir FindFiles SessionFindFiles SearchText SessionSearchText GetFileRevision","HP-P3","GAP","scoped file inventory/search/revision","HP-G14 HP-G15 HP-G20 HP-G22","Reuse Core filesystem guards, cap search results, return metadata-only revision without whole-file fetch where needed.")
add("repository","GitStatus GitDiff GitStage GitUnstage GitCommit GitPush GitRevert SessionGitStatus SessionGitDiff SessionGitStage SessionGitUnstage SessionGitCommit SessionGitPush SessionGitRevert","HP-P3","GAP","scoped repository read/mutation","HP-G12 HP-G14 HP-G15 HP-G20 HP-G23","Respect session checkout, inspect head/status and lease for mutation; preserve unknown effects of external push; no retry blindly.")
add("worktree","GetSessionRuntime InspectSessionWorktree ApplySessionWorktree RemoveSessionWorktree WorktreeConflicts WorktreeHandoffPlan","HP-P3","GAP","worktree identity, ownership, inspection and controlled handoff","HP-G11 HP-G14 HP-G15 HP-G20 HP-G23","Reuse Core owner/borrower/fence/cleanup and digest confirmation. HB-RC3-05 never bypass launch contract.")
add("editing","AcquireWriteLease ReleaseWriteLease WriteLeases GetEditDiff GetEditSnapshot","HP-P3","GAP","lease and edit evidence projection","HP-G12 HP-G14 HP-G15 HP-G16 HP-G20","Existing lease APIs are not permission to implement file save. CORE-REQ-02 write remains separate Owner authorization; no new write path.")
add("cognitive","GetContextGraph GetEffectivePrompt GetSessionCheckpoints ThreadNotes ResetContext","HP-P3","GAP","stable read projections and explicit context reset intent","HP-G14 HP-G20 HP-G21","Cognitive and recovery remain Core-owned. No hidden reasoning/provider echo/secret or raw internal graph exposure; reset preserves approved semantics.")
add("agents_config","GetAgents GetAgentPresets SaveAgent DeleteAgent DismissAgentImport","HP-P2","GAP","agent catalog and versioned configuration intent","HP-G03 HP-G14 HP-G20 HP-G24","Single writer, host validation; no raw internal profile override.")
add("configuration","GetConfigState GetEvalConfig SaveConcurrency GetProviderCatalogScope SaveProviderCatalogScope GetReasoningEfforts GetReasoningFormats GetMCPConfigs GetMCPConfigsScope SaveMCPConfig SaveMCPConfigScope DeleteMCPConfig DeleteMCPConfigScope SetProgramDebugDiscovery","HP-P2","GAP","redacted config projection and digest-checked scope update","HP-G03 HP-G12 HP-G14 HP-G20 HP-G24","Canonical schema negotiation, generation/conflict, one writer. Eval/DAP availability and opt-in not implied by configuration.")
add("credentials","GetProviderCredentialStatus SaveProviderCredential RemoveProviderCredential DiscoverProviderModels TestProviderConnection","HP-P2","GAP","provider credential status/write/remove and explicit probe","HP-G03 HP-G14 HP-G20 HP-G21 HP-G24","HP-20; reuse host resolver/store, no secret readback, no echo/log/persistence in receipts or WebView state. Probe explicit and separately consented if billable.")
add("tools_skills","GetSkills GetSkillContent SaveSkill DeleteSkill SetSkillEnabled","HP-P3","GAP","scoped skill content/catalog and enablement mutation","HP-G14 HP-G15 HP-G20 HP-G24","Use existing skill authority, no new runtime plugin system; bounded content and config revision.")
add("mcp_runtime","GetMCPStatuses GetMCPTools StartMCP StopMCP RefreshMCPTools","HP-P4","GAP","MCP catalog/lifecycle through registry","HP-G13 HP-G14 HP-G16 HP-G20 HP-G24","Trust, capabilities, deadlines, desired/observed configuration; use existing registry.",("tools.capabilities",))
add("plugin_catalog","Plugins","HP-P1","MAPPED_NEEDS_PARITY","plugin catalog/read state","HP-G04 HP-G13 HP-G20","Separate supported/available/permitted; same plugin identity and API version.",("plugins.list",))
add("plugin_management","SetPluginEnabled ImportSession ImportSources ListImportSessions PreviewImport","HP-P4","GAP","plugin lifecycle and session-import capability","HP-G13 HP-G14 HP-G16 HP-G20 HP-G24","One registry, one desired-state writer, disable stops/drains correctly; declarative UI contributions per HP-21.")
add("resources","ExecutionResources ExecutionRuntimes ProcessCensus","HP-P4","GAP","public resource inventory","HP-G12 HP-G16 HP-G20 HP-G22","P2 drain needs internal inventory earlier; P4 expose bounded stable user view.")
add("shell","RunShell","HP-P4","GAP","explicit scoped shell execution","HP-G14 HP-G16 HP-G20 HP-G23","Reuse Core shell/jobs policy; identity, deadlines and cancellation; no direct client process control.")
add("pty","SessionTerminalStart TerminalStart TerminalClose TerminalResize TerminalWrite","HP-P4","RESOURCE_MIGRATION","PTY open/attach/controller/input/resize/explicit terminate","HP-G09 HP-G12 HP-G14 HP-G16 HP-G18 HP-G20 HP-G22","HP-16; keep current 8-PTY limit as baseline to ratify; output sequence/gap, control lease and generation; no input replay; Desktop view detaches.")
add("notebooks","CreateExecutionNotebook DeleteExecutionNotebook ExecutionNotebook ExecutionNotebooks SaveExecutionNotebook AddExecutionCell DeleteExecutionCell MoveExecutionCell UpdateExecutionCell ExecutionNotebookRuns RunExecutionCell RunExecutionNotebook InterruptExecutionNotebook ImportExecutionNotebook ExportExecutionNotebook","HP-P4","GAP","notebook document/operation/run state","HP-G12 HP-G14 HP-G16 HP-G20 HP-G23","Reuse notebook and eval APIs; native import/export picker stays UI; scoped content and mutation receipts; no implicit kernel shutdown on tab close.")
add("kernels_artifacts","CreateEvalKernel CloseEvalKernel ExecuteEvalKernel InspectEvalKernel InterruptEvalKernel RestartEvalKernel ResetEvalKernel EvalKernels ExecutionKernels CloseExecutionKernel ResetExecutionKernel ExecutionArtifact StoredExecutionArtifact","HP-P4","GAP","kernel lifecycle and bounded artifacts","HP-G09 HP-G12 HP-G14 HP-G16 HP-G20 HP-G21 HP-G22 HP-G23","Existing kernel grants/resource ownership; interruption and restart distinct; no unrestricted artifact path or replay.")
add("lsp","StartLSP StopLSP GetLSPStatus GetLSPDiagnostics","HP-P4","GAP","LSP attach/diagnostic/query and explicit service lifecycle","HP-G09 HP-G12 HP-G14 HP-G15 HP-G16 HP-G20","HP-17; disk-state first; view close not StopAll; CORE-REQ-06 overlays separate scope.")
add("agent_debug","GetAgentDebugSnapshot ControlAgentDebug","HP-P4","GAP","agent debug pause/inspection/authorized control","HP-G12 HP-G14 HP-G16 HP-G20 HP-G21","Preserve scoped grant, epoch and control authority; disconnect never auto-approves.")
add("dap","AttachProgramDebug ControlAndWaitProgramDebug ControlProgramDebug EvaluateProgramDebug GetProgramDebugHost GetProgramDebugState InspectProgramDebug SetProgramBreakpoints SetProgramExceptionBreakpoints StartProgramDebug StopProgramDebug TakeoverProgramDebug SetProgramDebugGrant","HP-P4","GAP","DAP target/session/inspection and controller actions","HP-G09 HP-G12 HP-G14 HP-G15 HP-G16 HP-G18 HP-G20 HP-G22 HP-G23","HP-17; explicit grant/controller lease/run epoch/stop generation; stale variables/frame refs rejected; evaluate effects classified; no silent resume on disconnect.")
assert rows.keys()==bindings.keys(), ("unmapped",sorted(bindings.keys()-rows.keys()),"extra",sorted(rows.keys()-bindings.keys()))
event_plan={
 "runtime:event":("HP-P1C","session_events","stable host event projection; live/durable distinction; P3 reconnect"),
 "hub:event":("HP-P3","hub_events","scoped Hub subscription and read reconciliation"),
 "terminal:output":("HP-P4","pty","generation + monotonic byte offset; explicit gaps"),
 "terminal:exit":("HP-P4","pty","host-confirmed terminal outcome, not view exit"),
 "menu:command":("DESKTOP","native_ui","native UI command; no host event")
}
events=[]
for x in f["events"]:
    phase,g,n=event_plan[x["event"]]
    events.append({**x,"phase":phase,"group":g,"requirements":n})
summary={"bindings":len(rows),"production_used":sum(bool(r["production_callers"]) for r in rows.values()),
         "unused":sum(r["unused_in_pinned_frontend"] for r in rows.values()),"events":len(events),
         "status_counts":dict(collections.Counter(r["status"] for r in rows.values())),
         "phase_counts":dict(collections.Counter(r["delivery_phase"] for r in rows.values())),
         "production_used_phase_counts":dict(collections.Counter(r["delivery_phase"] for r in rows.values() if r["production_callers"])),
         "target_counts":dict(collections.Counter(r["current_target"] for r in rows.values())),
         "existing_host_methods":len(actual_methods),
         "exposed_bindings":sum(bool(r["core_types"]) for r in rows.values()),
         "distinct_core_types":len({v for r in rows.values() for v in r["core_types"]}),
         "internal_core_types":len({v for r in rows.values() for v in r["core_types"] if v.startswith("core/internal/")})}
assert (summary["production_used"],summary["unused"],summary["exposed_bindings"],summary["distinct_core_types"],summary["internal_core_types"])==(177,14,127,179,89)
doc={"schema":"lc.host.desktop.coverage.proposal.v1","state":"PROPOSED_DESIGN_ONLY","desktop_commit":DESKTOP,"host_candidate":CORE,"desktop_reference_core":OLD,"rc3":RC3,"summary":summary,"actual_host_method_catalog":actual_methods,"groups":groups,"bindings":[rows[k] for k in sorted(rows)],"events":events,
     "rules":["MAPPED_NEEDS_PARITY is a mapping candidate, not verification.","HP-P1C is a proposed pre-daemon compatibility completion package, not approved production scope.","Unused bindings do not authorize deletion; preserve or explicitly deprecate, and do not create unused RPCs.","Final daemon profile cannot use direct runtime/DB bypasses. Existing read-only editor stays read-only pending CORE-REQ-02 write authorization."]}
(out/"DESKTOP_CONTRACT_COVERAGE_MATRIX.json").write_text(json.dumps(doc,ensure_ascii=False,indent=2)+"\n")
md=["# Desktop capability coverage — binding-to-use-case map","",
    "Design supplement, not implementation or parity proof. Exact Desktop: "+DESKTOP+"; exact Host candidate: "+CORE+".",
    "", "191 historical Wails bindings are inputs, not a count of proposed RPCs. 177 have production callers; 14 do not. All rows are assigned to a semantic group and phase. Existing methods are listed only where they implement all or part of that use case; a partial mapping is not a substitute.", "",
    "## Summary","", "| Phase | All bindings | Production-used |","|---|---:|---:|"]
for phase in ["DESKTOP","HP-P1","HP-P1C","HP-P2","HP-P3","HP-P4"]:
    md.append("| "+phase+" | "+str(summary["phase_counts"].get(phase,0))+" | "+str(summary["production_used_phase_counts"].get(phase,0))+" |")
md += ["","## Use-case groups","","| Group | Phase | Status | Gate inputs | Requirements |","|---|---|---|---|---|"]
for k,g in groups.items():
    md.append("| "+k+" | "+g["delivery_phase"]+" | "+g["status"]+" | "+", ".join(g["gates"])+" | "+g["requirements"]+" |")
md += ["","## Binding-level traceability","","| Binding | Domain | Group | Existing method(s), if any | Phase | Production caller count |","|---|---|---|---|---|---:|"]
for k,r in sorted(rows.items()):
    md.append("| "+k+" | "+r["domain"]+" | "+r["group"]+" | "+(", ".join(r["existing_host_methods"]) or "—")+" | "+r["delivery_phase"]+" | "+str(len(r["production_callers"]))+" |")
md += ["","## Push events","","| Event | Phase | Group | Requirement |","|---|---|---|---|"]
for e in events:
    md.append("| "+e["event"]+" | "+e["phase"]+" | "+e["group"]+" | "+e["requirements"]+" |")
md += ["","Exact signatures, Core types and frontend callers are preserved in the [machine-readable matrix](DESKTOP_CONTRACT_COVERAGE_MATRIX.json). Regeneration reads immutable Git objects rather than the working tree."]
(out/"DESKTOP_CONTRACT_COVERAGE_MATRIX.md").write_text("\n".join(md)+"\n")
paths=[prefix+x for x in ["BASELINE.md","ADAPTER_MIGRATION.md","wails-binding-baseline.json","frontend-call-map.json"]]+[
 "host_baseline_behavior_test.go","host_baseline_bindings_test.go","internal/backend/host_baseline_test.go",
 "internal/backend/lifecycle_test.go","internal/backend/config_test.go","internal/backend/tasks_test.go","internal/backend/worktree_cleanup_test.go",
 "internal/backend/runtime.go","internal/backend/tool_permissions.go","internal/backend/checks.go","internal/backend/config.go",
 "app.go","app_hub.go","terminal.go","quit.go",
 "frontend/src/app/useWorkspaceCommands.test.tsx","frontend/visual-tests/workspace-modes.spec.ts","frontend/src/lib/session-phase.ts",
 "docs/desktop-2.0/README.md","docs/desktop-2.0/IMPLEMENTATION_ROADMAP.md"]
corepaths=["hostapi/methods.go","hostapi/types.go","hostapi/execution.go","hostapi/workspace.go","hostapi/events.go","hostapi/schema/host-api-v1.json",
 "host/handlers.go","host/events.go","host/receipts.go","hostclient/tracker.go","runtime/supervisor.go","runtime/engine.go","runtime/tasks.go",
 "runtime/tasks_test.go","runtime/runlock_test.go","runtime/delegation_agents_test.go","runtime/approvals.go","runtime/checks.go",
 "runtime/workspace_file.go","runtime/editing.go","internal/session/start.go","internal/session/context_epoch.go","internal/session/run_posture.go",
 "internal/session/task_notices.go","protocol/agent.go","internal/taskstate/tasks.go","internal/workflow/types.go","docs/lumencortex.schema.json",
 "docs/adr/0025-subagent-recovery-contract.md","docs/adr/0026-host-platform-and-stable-host-contract.md",
 "docs/reports/host-contract-v1-20261201/HOST_CONTRACT_V1_FREEZE.md","docs/reports/host-contract-v1-20261201/DESIGN_FRONTIER.json",
 "docs/reports/host-platform-20261201/CORE_DESKTOP_COMPATIBILITY.md","docs/reports/host-platform-20261201/CORE_2_0_INTEGRATION_PLAN.md",
 "docs/reports/host-platform-20261201/DESIGN_DECISION_REGISTER.md"]
sources=[]
for repo,rev,files in [(args.desktop,DESKTOP,paths),(core,CORE,corepaths),(core,OLD,["docs/lumencortex.schema.json","runtime/workspace_file.go","internal/taskstate/tasks.go","internal/workflow/types.go"]),(core,RC3,["docs/lumencortex.schema.json","runtime/workspace_file.go","internal/taskstate/tasks.go","internal/workflow/types.go"])]:
    for name in files:
        data=show(repo,rev,name)
        sources.append({"repo":"Desktop" if repo==args.desktop else "Core","commit":rev,"file":name,"sha256":hashlib.sha256(data).hexdigest()})
(out/"SOURCE_INDEX.json").write_text(json.dumps(sources,indent=2)+"\n")
print(json.dumps(summary,ensure_ascii=False,indent=2))
print("source entries:",len(sources))
