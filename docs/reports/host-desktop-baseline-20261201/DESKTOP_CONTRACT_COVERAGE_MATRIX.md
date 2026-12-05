# Desktop capability coverage — binding-to-use-case map

Design supplement, not implementation or parity proof. Exact Desktop: 5721539c755472fe6af64b59bb743c345a40cc4e; exact Host candidate: e1b169e7ae6d69a9bf35dd12bd0d85ff516b581c.

191 historical Wails bindings are inputs, not a count of proposed RPCs. 177 have production callers; 14 do not. All rows are assigned to a semantic group and phase. Existing methods are listed only where they implement all or part of that use case; a partial mapping is not a substitute.

## Summary

| Phase | All bindings | Production-used |
|---|---:|---:|
| DESKTOP | 7 | 7 |
| HP-P1 | 8 | 8 |
| HP-P1C | 20 | 16 |
| HP-P2 | 25 | 22 |
| HP-P3 | 65 | 61 |
| HP-P4 | 66 | 63 |

## Use-case groups

| Group | Phase | Status | Gate inputs | Requirements |
|---|---|---|---|---|
| native_ui | DESKTOP | DESKTOP_ONLY | HP-G19, HP-G20 | No host method. Do not move OS UI to daemon. |
| session_basic | HP-P1 | MAPPED_NEEDS_PARITY | HP-G01, HP-G02, HP-G05, HP-G20 | Preserve list [] vs null, goal/title and stable projections. Create needs durable mutation reconciliation at P2. |
| session_delete | HP-P1C | PARTIAL | HP-G03, HP-G14, HP-G15, HP-G20, HP-G23 | Preserve typed refusal/dependent and cleanup disposition; never turn refusal into success. Durable receipt/reconciliation before IPC. |
| workspace_view | HP-P1C | PARTIAL | HP-G09, HP-G12, HP-G15, HP-G20 | WS-01 single workspace composition first; explicit attachment, active-run inventory and multi-workspace switching in P3, no atomic full snapshot. |
| workspace_native_selection | HP-P3 | GAP | HP-G14, HP-G15, HP-G20 | Native UI stays Desktop; host canonicalizes workspace/session path; selection is not write authority. |
| session_creation_context | HP-P3 | GAP | HP-G14, HP-G15, HP-G20, HP-G23 | Do not copy internal metadata; typed attachment/worktree intent, trusted host derives execution authority. |
| message_history | HP-P1C | PARTIAL | HP-G02, HP-G05, HP-G20, HP-G22 | Pin nested content/origin/tool pairing; HB-RC3-03 and 04; no raw Core JSON as UI contract; oversized row visible and not skipped. |
| start_run | HP-P1C | PARTIAL | HP-G03, HP-G04, HP-G09, HP-G14, HP-G20, HP-G23 | Explicit budget/steps/tool limits/denylist/delegation and interactive intent; debug via negotiated capability P4; no dropping a safety constraint. |
| stop_run | HP-P1C | PARTIAL | HP-G10, HP-G14, HP-G20, HP-G23 | Existing UI stop reaches descendants even with idle parent; do not fall back to unbound cancel for stale epoch; later P3 bind subtree to current authorized inventory. |
| workflow_approval | HP-P1C | GAP | HP-G03, HP-G14, HP-G20, HP-G23 | APR-01; explicit gate identity/version and trusted actor. checks.approve is a different operation. |
| check_result | HP-P1C | GAP | HP-G03, HP-G14, HP-G20, HP-G23 | Distinct from project check-set approval; keep result/epoch/evidence binding. |
| check_evidence | HP-P3 | GAP | HP-G14, HP-G20, HP-G21, HP-G22 | Read scoped artifacts; no path or raw sensitive data escape. |
| tool_policy | HP-P1C | GAP | HP-G14, HP-G20, HP-G24 | PERM-01/02; existing Desktop tool-permissions.json policy must move to one host-owned authority, merge with per-run narrowing; fail closed on invalid policy. |
| workspace_trust | HP-P2 | GAP | HP-G12, HP-G14, HP-G15, HP-G24 | Host owns config writer; explicit local user confirmation; stale digest fails; selection not implicit trust. |
| task_view | HP-P1C | PARTIAL | HP-G02, HP-G05, HP-G06, HP-G07, HP-G20, HP-G21 | Map nested Task State/TaskMark to stable DTO; preserve pending edits, result/ACK/disposition distinction, opaque revisions. |
| task_edit | HP-P3 | GAP | HP-G10, HP-G14, HP-G20, HP-G23 | Reuse original task inbox/version/authority; ResolveThread actor server-derived; no client lifecycle ledger. |
| task_control | HP-P3 | GAP | HP-G10, HP-G11, HP-G12, HP-G14, HP-G20, HP-G23 | Original launch contract, command receipts, budgets, result pull and disposition; idle-parent Stop and no replay; HB-RC3-04/05. |
| subagent_tree | HP-P1 | MAPPED_NEEDS_PARITY | HP-G05, HP-G14, HP-G20, HP-G21 | Scope, withdrawn content, run generation and explicit recovery unavailable until P3. |
| child_model | HP-P3 | GAP | HP-G11, HP-G14, HP-G20, HP-G23 | No model switch on same immutable launch contract unless existing authorized semantics allow; explicit successor when required. |
| session_events | HP-P1C | PARTIAL | HP-G02, HP-G05, HP-G06, HP-G07, HP-G08, HP-G20, HP-G22 | Do not expose internal event data wholesale. Apply cursor only after authoritative update. P3 adds multi-scope live recovery and budgeted re-verification. |
| hub_events | HP-P3 | GAP | HP-G06, HP-G07, HP-G08, HP-G12, HP-G16, HP-G20 | Stop subscription not Hub/runtime; one logical view with bounded replay/resync. |
| file_read | HP-P1 | MAPPED_NEEDS_PARITY | HP-G14, HP-G15, HP-G20, HP-G22 | CORE-REQ-02 read implementation integrated into RC3. Keep read-only, revision and symlink/state denial. |
| file_navigation | HP-P3 | GAP | HP-G14, HP-G15, HP-G20, HP-G22 | Reuse Core filesystem guards, cap search results, return metadata-only revision without whole-file fetch where needed. |
| repository | HP-P3 | GAP | HP-G12, HP-G14, HP-G15, HP-G20, HP-G23 | Respect session checkout, inspect head/status and lease for mutation; preserve unknown effects of external push; no retry blindly. |
| worktree | HP-P3 | GAP | HP-G11, HP-G14, HP-G15, HP-G20, HP-G23 | Reuse Core owner/borrower/fence/cleanup and digest confirmation. HB-RC3-05 never bypass launch contract. |
| editing | HP-P3 | GAP | HP-G12, HP-G14, HP-G15, HP-G16, HP-G20 | Existing lease APIs are not permission to implement file save. CORE-REQ-02 write remains separate Owner authorization; no new write path. |
| cognitive | HP-P3 | GAP | HP-G14, HP-G20, HP-G21 | Cognitive and recovery remain Core-owned. No hidden reasoning/provider echo/secret or raw internal graph exposure; reset preserves approved semantics. |
| agents_config | HP-P2 | GAP | HP-G03, HP-G14, HP-G20, HP-G24 | Single writer, host validation; no raw internal profile override. |
| configuration | HP-P2 | GAP | HP-G03, HP-G12, HP-G14, HP-G20, HP-G24 | Canonical schema negotiation, generation/conflict, one writer. Eval/DAP availability and opt-in not implied by configuration. |
| credentials | HP-P2 | GAP | HP-G03, HP-G14, HP-G20, HP-G21, HP-G24 | HP-20; reuse host resolver/store, no secret readback, no echo/log/persistence in receipts or WebView state. Probe explicit and separately consented if billable. |
| tools_skills | HP-P3 | GAP | HP-G14, HP-G15, HP-G20, HP-G24 | Use existing skill authority, no new runtime plugin system; bounded content and config revision. |
| mcp_runtime | HP-P4 | GAP | HP-G13, HP-G14, HP-G16, HP-G20, HP-G24 | Trust, capabilities, deadlines, desired/observed configuration; use existing registry. |
| plugin_catalog | HP-P1 | MAPPED_NEEDS_PARITY | HP-G04, HP-G13, HP-G20 | Separate supported/available/permitted; same plugin identity and API version. |
| plugin_management | HP-P4 | GAP | HP-G13, HP-G14, HP-G16, HP-G20, HP-G24 | One registry, one desired-state writer, disable stops/drains correctly; declarative UI contributions per HP-21. |
| resources | HP-P4 | GAP | HP-G12, HP-G16, HP-G20, HP-G22 | P2 drain needs internal inventory earlier; P4 expose bounded stable user view. |
| shell | HP-P4 | GAP | HP-G14, HP-G16, HP-G20, HP-G23 | Reuse Core shell/jobs policy; identity, deadlines and cancellation; no direct client process control. |
| pty | HP-P4 | RESOURCE_MIGRATION | HP-G09, HP-G12, HP-G14, HP-G16, HP-G18, HP-G20, HP-G22 | HP-16; keep current 8-PTY limit as baseline to ratify; output sequence/gap, control lease and generation; no input replay; Desktop view detaches. |
| notebooks | HP-P4 | GAP | HP-G12, HP-G14, HP-G16, HP-G20, HP-G23 | Reuse notebook and eval APIs; native import/export picker stays UI; scoped content and mutation receipts; no implicit kernel shutdown on tab close. |
| kernels_artifacts | HP-P4 | GAP | HP-G09, HP-G12, HP-G14, HP-G16, HP-G20, HP-G21, HP-G22, HP-G23 | Existing kernel grants/resource ownership; interruption and restart distinct; no unrestricted artifact path or replay. |
| lsp | HP-P4 | GAP | HP-G09, HP-G12, HP-G14, HP-G15, HP-G16, HP-G20 | HP-17; disk-state first; view close not StopAll; CORE-REQ-06 overlays separate scope. |
| agent_debug | HP-P4 | GAP | HP-G12, HP-G14, HP-G16, HP-G20, HP-G21 | Preserve scoped grant, epoch and control authority; disconnect never auto-approves. |
| dap | HP-P4 | GAP | HP-G09, HP-G12, HP-G14, HP-G15, HP-G16, HP-G18, HP-G20, HP-G22, HP-G23 | HP-17; explicit grant/controller lease/run epoch/stop generation; stale variables/frame refs rejected; evaluate effects classified; no silent resume on disconnect. |

## Binding-level traceability

| Binding | Domain | Group | Existing method(s), if any | Phase | Production caller count |
|---|---|---|---|---|---:|
| AcceptCheck | permissions | check_result | — | HP-P1C | 1 |
| AcquireWriteLease | workspace | editing | — | HP-P3 | 0 |
| AddExecutionCell | execution | notebooks | — | HP-P4 | 1 |
| ApplySessionWorktree | workspace | worktree | — | HP-P3 | 1 |
| ApproveWorkflowGate | permissions | workflow_approval | — | HP-P1C | 1 |
| AttachProgramDebug | debug | dap | — | HP-P4 | 0 |
| CancelSubtree | execution | stop_run | execution.cancel | HP-P1C | 3 |
| CloseEvalKernel | execution | kernels_artifacts | — | HP-P4 | 1 |
| CloseExecutionKernel | execution | kernels_artifacts | — | HP-P4 | 1 |
| ConfigureHub | task | task_control | — | HP-P3 | 1 |
| ContinueAgent | execution | start_run | execution.start, execution.get, execution.receipt | HP-P1C | 1 |
| ControlAgentDebug | debug | agent_debug | — | HP-P4 | 1 |
| ControlAndWaitProgramDebug | debug | dap | — | HP-P4 | 1 |
| ControlHub | task | task_control | — | HP-P3 | 1 |
| ControlProgramDebug | debug | dap | — | HP-P4 | 0 |
| CreateEvalKernel | execution | kernels_artifacts | — | HP-P4 | 1 |
| CreateExecutionNotebook | execution | notebooks | — | HP-P4 | 1 |
| CreateSession | session | session_basic | session.create, session.get, session.list, session.updateUi | HP-P1 | 1 |
| CreateSessionWithContext | session | session_creation_context | — | HP-P3 | 0 |
| CreateSessionWithRuntime | session | session_creation_context | — | HP-P3 | 1 |
| DeleteAgent | agent | agents_config | — | HP-P2 | 1 |
| DeleteExecutionCell | execution | notebooks | — | HP-P4 | 1 |
| DeleteExecutionNotebook | execution | notebooks | — | HP-P4 | 1 |
| DeleteMCPConfig | configuration | configuration | — | HP-P2 | 0 |
| DeleteMCPConfigScope | configuration | configuration | — | HP-P2 | 1 |
| DeleteSession | session | session_delete | session.delete | HP-P1C | 1 |
| DeleteSkill | tools | tools_skills | — | HP-P3 | 1 |
| DiscoverProviderModels | configuration | credentials | — | HP-P2 | 1 |
| DismissAgentImport | agent | agents_config | — | HP-P2 | 1 |
| EditTaskNote | task | task_edit | — | HP-P3 | 3 |
| EditTaskReference | task | task_edit | — | HP-P3 | 1 |
| EvalKernels | execution | kernels_artifacts | — | HP-P4 | 1 |
| EvaluateProgramDebug | debug | dap | — | HP-P4 | 1 |
| ExecuteEvalKernel | execution | kernels_artifacts | — | HP-P4 | 1 |
| ExecutionArtifact | execution | kernels_artifacts | — | HP-P4 | 2 |
| ExecutionKernels | execution | kernels_artifacts | — | HP-P4 | 1 |
| ExecutionNotebook | execution | notebooks | — | HP-P4 | 1 |
| ExecutionNotebookRuns | execution | notebooks | — | HP-P4 | 1 |
| ExecutionNotebooks | execution | notebooks | — | HP-P4 | 1 |
| ExecutionResources | execution | resources | — | HP-P4 | 1 |
| ExecutionRuntimes | execution | resources | — | HP-P4 | 1 |
| ExportExecutionNotebook | execution | notebooks | — | HP-P4 | 1 |
| FindFiles | workspace | file_navigation | — | HP-P3 | 1 |
| GetAgentDebugSnapshot | debug | agent_debug | — | HP-P4 | 1 |
| GetAgentPresets | agent | agents_config | — | HP-P2 | 1 |
| GetAgents | agent | agents_config | — | HP-P2 | 1 |
| GetBuildInfo | desktop | native_ui | — | DESKTOP | 1 |
| GetCheckArtifact | task | check_evidence | — | HP-P3 | 1 |
| GetCheckResults | task | check_evidence | — | HP-P3 | 1 |
| GetConfigState | configuration | configuration | — | HP-P2 | 1 |
| GetContextGraph | cognitive | cognitive | — | HP-P3 | 1 |
| GetEditDiff | workspace | editing | — | HP-P3 | 1 |
| GetEditSnapshot | workspace | editing | — | HP-P3 | 0 |
| GetEffectivePrompt | agent | cognitive | — | HP-P3 | 1 |
| GetEvalConfig | configuration | configuration | — | HP-P2 | 2 |
| GetExecutionTimeline | events | session_events | events.query, events.subscribe, execution.get | HP-P1C | 0 |
| GetFileRevision | workspace | file_navigation | — | HP-P3 | 1 |
| GetHubView | task | task_control | — | HP-P3 | 2 |
| GetLSPDiagnostics | workspace | lsp | — | HP-P4 | 1 |
| GetLSPStatus | workspace | lsp | — | HP-P4 | 1 |
| GetMCPConfigs | configuration | configuration | — | HP-P2 | 0 |
| GetMCPConfigsScope | configuration | configuration | — | HP-P2 | 1 |
| GetMCPStatuses | tools | mcp_runtime | tools.capabilities | HP-P4 | 1 |
| GetMCPTools | tools | mcp_runtime | tools.capabilities | HP-P4 | 1 |
| GetProgramDebugHost | debug | dap | — | HP-P4 | 2 |
| GetProgramDebugState | debug | dap | — | HP-P4 | 2 |
| GetProviderCatalogScope | configuration | configuration | — | HP-P2 | 1 |
| GetProviderCredentialStatus | configuration | credentials | — | HP-P2 | 1 |
| GetReasoningEfforts | configuration | configuration | — | HP-P2 | 1 |
| GetReasoningFormats | configuration | configuration | — | HP-P2 | 1 |
| GetRunSnapshot | events | session_events | events.query, events.subscribe, execution.get | HP-P1C | 0 |
| GetRuntimeEventDetails | events | session_events | events.query, events.subscribe, execution.get | HP-P1C | 1 |
| GetSession | session | session_basic | session.create, session.get, session.list, session.updateUi | HP-P1 | 1 |
| GetSessionCheckpoints | session | cognitive | — | HP-P3 | 2 |
| GetSessionChecks | task | check_result | — | HP-P1C | 2 |
| GetSessionRuntime | workspace | worktree | — | HP-P3 | 1 |
| GetSkillContent | tools | tools_skills | — | HP-P3 | 1 |
| GetSkills | tools | tools_skills | — | HP-P3 | 1 |
| GetState | workspace | workspace_view | workspace.describe, host.handshake, session.list, execution.get | HP-P1C | 5 |
| GetSubagentTree | agent | subagent_tree | subagents.tree | HP-P1 | 2 |
| GetTaskState | task | task_view | task.state.get | HP-P1C | 3 |
| GetToolPermissions | permissions | tool_policy | tools.capabilities | HP-P1C | 1 |
| GetWorkerMessages | task | task_control | — | HP-P3 | 1 |
| GetWorkerTree | agent | task_control | — | HP-P3 | 0 |
| GetWorkflowSummary | task | workflow_approval | — | HP-P1C | 2 |
| GitCommit | workspace | repository | — | HP-P3 | 1 |
| GitDiff | workspace | repository | — | HP-P3 | 1 |
| GitPush | workspace | repository | — | HP-P3 | 1 |
| GitRevert | workspace | repository | — | HP-P3 | 1 |
| GitStage | workspace | repository | — | HP-P3 | 1 |
| GitStatus | workspace | repository | — | HP-P3 | 2 |
| GitUnstage | workspace | repository | — | HP-P3 | 1 |
| HideWindow | desktop | native_ui | — | DESKTOP | 1 |
| ImportExecutionNotebook | execution | notebooks | — | HP-P4 | 1 |
| ImportSession | plugins | plugin_management | — | HP-P4 | 1 |
| ImportSources | plugins | plugin_management | — | HP-P4 | 1 |
| InspectEvalKernel | execution | kernels_artifacts | — | HP-P4 | 1 |
| InspectProgramDebug | debug | dap | — | HP-P4 | 1 |
| InspectSessionWorktree | workspace | worktree | — | HP-P3 | 3 |
| InterruptEvalKernel | execution | kernels_artifacts | — | HP-P4 | 1 |
| InterruptExecutionNotebook | execution | notebooks | — | HP-P4 | 1 |
| ListDir | workspace | file_navigation | — | HP-P3 | 2 |
| ListImportSessions | plugins | plugin_management | — | HP-P4 | 1 |
| ListSessions | session | session_basic | session.create, session.get, session.list, session.updateUi | HP-P1 | 1 |
| MessagePage | session | message_history | session.messages | HP-P1C | 1 |
| MigrateSubagentModel | agent | child_model | — | HP-P3 | 1 |
| MissingDirectories | desktop | native_ui | — | DESKTOP | 1 |
| MoveExecutionCell | execution | notebooks | — | HP-P4 | 1 |
| OpenWorkspace | workspace | workspace_view | workspace.describe, host.handshake, session.list, execution.get | HP-P1C | 1 |
| PickContextDirectory | workspace | workspace_native_selection | — | HP-P3 | 1 |
| PickContextFiles | workspace | workspace_native_selection | — | HP-P3 | 1 |
| PickNotebookExportPath | desktop | native_ui | — | DESKTOP | 1 |
| PickNotebookFile | desktop | native_ui | — | DESKTOP | 1 |
| PickWorkspace | workspace | workspace_native_selection | — | HP-P3 | 1 |
| Plugins | plugins | plugin_catalog | plugins.list | HP-P1 | 1 |
| PreviewImport | plugins | plugin_management | — | HP-P4 | 1 |
| ProcessCensus | execution | resources | — | HP-P4 | 1 |
| QueryRuntimeEvents | events | session_events | events.query, events.subscribe, execution.get | HP-P1C | 0 |
| ReadWorkspaceFile | workspace | file_read | files.read | HP-P1 | 1 |
| RecentMessages | session | message_history | session.messages | HP-P1C | 0 |
| RefreshMCPTools | tools | mcp_runtime | tools.capabilities | HP-P4 | 1 |
| ReleaseWriteLease | workspace | editing | — | HP-P3 | 1 |
| RemoveProviderCredential | configuration | credentials | — | HP-P2 | 1 |
| RemoveSessionWorktree | workspace | worktree | — | HP-P3 | 1 |
| ResetContext | task | cognitive | — | HP-P3 | 1 |
| ResetEvalKernel | execution | kernels_artifacts | — | HP-P4 | 1 |
| ResetExecutionKernel | execution | kernels_artifacts | — | HP-P4 | 1 |
| ResolveThread | task | task_edit | — | HP-P3 | 1 |
| RestartEvalKernel | execution | kernels_artifacts | — | HP-P4 | 1 |
| ResumeRuntimeEvents | events | session_events | events.query, events.subscribe, execution.get | HP-P1C | 1 |
| RevealInFinder | workspace | workspace_native_selection | — | HP-P3 | 2 |
| RunExecutionCell | execution | notebooks | — | HP-P4 | 1 |
| RunExecutionNotebook | execution | notebooks | — | HP-P4 | 1 |
| RunShell | execution | shell | — | HP-P4 | 1 |
| SaveAgent | agent | agents_config | — | HP-P2 | 1 |
| SaveConcurrency | configuration | configuration | — | HP-P2 | 1 |
| SaveExecutionNotebook | execution | notebooks | — | HP-P4 | 0 |
| SaveMCPConfig | configuration | configuration | — | HP-P2 | 0 |
| SaveMCPConfigScope | configuration | configuration | — | HP-P2 | 1 |
| SaveProviderCatalogScope | configuration | configuration | — | HP-P2 | 1 |
| SaveProviderCredential | configuration | credentials | — | HP-P2 | 1 |
| SaveSkill | tools | tools_skills | — | HP-P3 | 1 |
| SaveToolPermissions | permissions | tool_policy | tools.capabilities | HP-P1C | 1 |
| SearchText | workspace | file_navigation | — | HP-P3 | 1 |
| SendWorkerMessage | task | task_control | — | HP-P3 | 1 |
| SessionFindFiles | workspace | file_navigation | — | HP-P3 | 1 |
| SessionGitCommit | workspace | repository | — | HP-P3 | 1 |
| SessionGitDiff | workspace | repository | — | HP-P3 | 1 |
| SessionGitPush | workspace | repository | — | HP-P3 | 1 |
| SessionGitRevert | workspace | repository | — | HP-P3 | 1 |
| SessionGitStage | workspace | repository | — | HP-P3 | 1 |
| SessionGitStatus | workspace | repository | — | HP-P3 | 2 |
| SessionGitUnstage | workspace | repository | — | HP-P3 | 1 |
| SessionListDir | workspace | file_navigation | — | HP-P3 | 1 |
| SessionReadWorkspaceFile | workspace | file_read | files.read | HP-P1 | 1 |
| SessionRevealInFinder | workspace | workspace_native_selection | — | HP-P3 | 1 |
| SessionSearchText | workspace | file_navigation | — | HP-P3 | 1 |
| SessionTerminalStart | execution | pty | — | HP-P4 | 1 |
| SetMenuLocale | desktop | native_ui | — | DESKTOP | 1 |
| SetPluginEnabled | plugins | plugin_management | — | HP-P4 | 1 |
| SetProgramBreakpoints | debug | dap | — | HP-P4 | 1 |
| SetProgramDebugDiscovery | configuration | configuration | — | HP-P2 | 2 |
| SetProgramDebugGrant | permissions | dap | — | HP-P4 | 1 |
| SetProgramExceptionBreakpoints | debug | dap | — | HP-P4 | 1 |
| SetSkillEnabled | tools | tools_skills | — | HP-P3 | 1 |
| SetTaskBrief | task | task_edit | — | HP-P3 | 1 |
| StartAgent | execution | start_run | execution.start, execution.get, execution.receipt | HP-P1C | 1 |
| StartHubEvents | events | hub_events | — | HP-P3 | 1 |
| StartLSP | workspace | lsp | — | HP-P4 | 1 |
| StartMCP | tools | mcp_runtime | tools.capabilities | HP-P4 | 1 |
| StartProgramDebug | debug | dap | — | HP-P4 | 1 |
| StartProposedTask | task | task_control | — | HP-P3 | 2 |
| StopHubEvents | events | hub_events | — | HP-P3 | 1 |
| StopLSP | workspace | lsp | — | HP-P4 | 1 |
| StopMCP | tools | mcp_runtime | tools.capabilities | HP-P4 | 1 |
| StopProgramDebug | debug | dap | — | HP-P4 | 1 |
| StoredExecutionArtifact | execution | kernels_artifacts | — | HP-P4 | 2 |
| TakeoverProgramDebug | debug | dap | — | HP-P4 | 1 |
| TerminalClose | execution | pty | — | HP-P4 | 1 |
| TerminalResize | execution | pty | — | HP-P4 | 1 |
| TerminalStart | execution | pty | — | HP-P4 | 1 |
| TerminalWrite | execution | pty | — | HP-P4 | 1 |
| TestProviderConnection | configuration | credentials | — | HP-P2 | 1 |
| ThreadNotes | task | cognitive | — | HP-P3 | 1 |
| TitleBarDoubleClick | desktop | native_ui | — | DESKTOP | 1 |
| TrustWorkspace | permissions | workspace_trust | — | HP-P2 | 1 |
| UpdateExecutionCell | execution | notebooks | — | HP-P4 | 1 |
| UpdateSessionUI | session | session_basic | session.create, session.get, session.list, session.updateUi | HP-P1 | 1 |
| WorktreeConflicts | workspace | worktree | — | HP-P3 | 2 |
| WorktreeHandoffPlan | workspace | worktree | — | HP-P3 | 1 |
| WriteLeases | workspace | editing | — | HP-P3 | 1 |

## Push events

| Event | Phase | Group | Requirement |
|---|---|---|---|
| runtime:event | HP-P1C | session_events | stable host event projection; live/durable distinction; P3 reconnect |
| hub:event | HP-P3 | hub_events | scoped Hub subscription and read reconciliation |
| terminal:output | HP-P4 | pty | generation + monotonic byte offset; explicit gaps |
| terminal:exit | HP-P4 | pty | host-confirmed terminal outcome, not view exit |
| menu:command | DESKTOP | native_ui | native UI command; no host event |

Exact signatures, Core types and frontend callers are preserved in the [machine-readable matrix](DESKTOP_CONTRACT_COVERAGE_MATRIX.json). Regeneration reads immutable Git objects rather than the working tree.
