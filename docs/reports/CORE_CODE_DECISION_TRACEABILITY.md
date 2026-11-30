# Core code decision traceability

Authoritative starting point for the evolution branch. The JSON beside this file contains the same decisions, exact source anchors, test terminals and SHA-256 input manifest. Source evidence paths are workspace-relative; production paths are Core-relative.

Baseline: `c91cd2be54689a0d8ecabb7820b118169b2ef56a` / tree `f992c902ecd732811516361017364fbba46857c8`. Accepted main: `017488f556c713fac67fbe68092f2120b6194029`.

Initial assessment and its baseline terminals remain bound to the original SHA. Delivery fields identify subsequent published implementations and their measured scope; none is a final L4.

No independent verification of the evolution range. Only E1's reviewed scope is inherited.

A green test on a PARTIAL row covers only the described implemented slice. A row without an actual named terminal is not a test PASS. An original research question or recommendation is not a frozen decision. Gaps in native Windows evidence and original Carbon FI definitions cannot be filled with Unix passes or guessed descriptions.

## Code decisions

### E1 — INDEPENDENTLY_VERIFIED

Retain planner-approved E1 and integrate the exact reviewed tree.

- Current: A4 accepted 017488f; fast-forward did not include the user's edited instructions. Only E1 is accepted.
- Cross-references: EV-01, EV-02, EVO-14, DRM-09
- Sources: `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:359`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:360`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:675`; `CORE_EVOLUTION_TODO.md:438`; `bench/evidence/e1-final-l4-20261129/planner-a4/GPT62_A4_RULING.md`; `bench/evidence/core-post-a4-20261129/main-integration.json`
- Acceptance: Retain planner-approved E1 and integrate the exact reviewed tree.

### E2-01 — IMPLEMENTED_SELF_VERIFIED

Distinguish canonical preview from the latest actual candidate projection.

- Current: EffectivePrompt returns lastProjection separately; per-candidate mode is recorded.
- Cross-references: EV-13, EVO-09, CS-1
- Code: `runtime/prompt.go:488` (`EffectivePrompt`); `internal/agent/send.go:433` (`projectCandidate`)
- Sources: `CORE_EVOLUTION_TODO.md:177`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:381`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:670`
- Baseline terminals: `TestCandidateProjectionReceiptDescribesEachSentMode` pass; `TestFableProbeRuntimeReceiptProjectionEndToEnd` pass
- Acceptance: Distinguish canonical preview from the latest actual candidate projection.

### E2-02 — IMPLEMENTED_SELF_VERIFIED

Window builder owns substitution accounting and preserves transcript boundaries.

- Current: Replacement state goes through the builder rather than patching its result.
- Cross-references: EV-12, EVO-10, CS-2
- Code: `internal/window/window.go:158` (`Build`); `internal/agent/send.go:433` (`projectCandidate`)
- Sources: `CORE_EVOLUTION_TODO.md:178`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:380`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:671`
- Baseline terminals: `TestT1_BidirectionalCandidateProjectionAndFailover` pass; `TestReceiptNotesProjectionUsesTypedHistory` pass
- Acceptance: Window builder owns substitution accounting and preserves transcript boundaries.

### E2-03 — IMPLEMENTED_SELF_VERIFIED

Classify recovery boundaries and preserve unaffected request bytes.

- Current: Typed runtime notices form a receipt boundary. Projection withholds revoked results and preserves the ordinary receipt behavior.
- Cross-references: SR-N4, EVO-11, CS-3
- Code: `internal/agent/receipt_notes.go:145` (`receiptBoundaryOrigin`)
- Sources: `CORE_EVOLUTION_TODO.md:179`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:210`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:672`
- Baseline terminals: `TestReceiptsMatchNotesAndFailClosed` pass
- Delivery: 732ded0e17: TestRuntimeNoticeRefsRejectTextImpersonationAndWithholding, TestReceiptsMatchNotesAndFailClosed, TestContextEpochRealHTTPNoticeACKReopenReset — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-t06/integrated-f48c263/race.jsonl
- Dependencies: SR-04
- Acceptance: Classify recovery boundaries and preserve unaffected request bytes.

### E2-04 — DECISION_FROZEN

Identify the exact approved ADR-0024 revision and preserve its integration conditions.

- Current: The separate November 22 Owner ledger approves rc3.8 draft 2 for the named development integration. Its SHA-256 matches the unmodified draft. The draft’s pending header is not a later refusal; this does not approve another revision, release or production.
- Cross-references: DRM-11, G-13, CS-4
- Sources: `CORE_EVOLUTION_TODO.md:180`; `CORE_EVOLUTION_TODO.md:440`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:191`; `docs/adr/governance/0024-owner-approval-2026-11-22.md:3-6`; `docs/adr/governance/0024-context-space-v0.4-rc3.8-draft2.zh-CN.md`
- Delivery: Document check: docs/adr/governance/0024-owner-approval-2026-11-22.md:3–6,17–21; exact draft SHA-256 4a56762c9b74b5ad2065082f8dc12ad9fd12ca93ab70b56ee510461b0971da9b. No new approval or test claim.
- Acceptance: Match the signed scope to the exact draft hash; retain all original conditions and separate historical finding statuses.

### E2-05 — IMPLEMENTED_SELF_VERIFIED

Stable baseline plus durable changes; never infer paid cache hits from byte similarity.

- Current: Run epoch pins the initial Task State; later changes are transcript deltas. Reopen, explicit context reset and provider failover are distinguished on loopback HTTP.
- Cross-references: E4-07, DRM-03, G-10, EVO-08, CS-5
- Code: `internal/window/window.go:158` (`Build`); `internal/agent/send.go:433` (`projectCandidate`)
- Sources: `CORE_EVOLUTION_TODO.md:181`; `CORE_EVOLUTION_TODO.md:227`; `CORE_EVOLUTION_TODO.md:432`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:188`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:669`
- Baseline terminals: `TestFableProbeRuntimeReceiptProjectionEndToEnd` pass
- Delivery: 732ded0e17: TestContextEpochPinnedAcrossRetentionReopenAndReset, TestContextEpochRealHTTPNoticeACKReopenReset — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-t06/integrated-f48c263/race.jsonl
- Dependencies: SR-04, SR-05
- Acceptance: Reopen, failover and notices preserve the unchanged bytes; compare real wire before/after.

### E3-01 — IMPLEMENTED_SELF_VERIFIED

Executed cognition posture intersected with current authority; off never becomes on.

- Current: resumeCognition narrows a prior admission and previews observe the persisted ceiling.
- Cross-references: EV-16, EVO-04, C-10, CC-1
- Code: `internal/session/run_posture.go:195` (`resumeCognition`)
- Sources: `CORE_EVOLUTION_TODO.md:199`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:393`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:665`; `CORE_EVOLUTION_TODO.md:420`
- Baseline terminals: `TestCognitionPostureResumeCannotExpandAfterEnable` pass; `TestCognitionPostureIndependentProcessesBothOrders` pass
- Acceptance: Executed cognition posture intersected with current authority; off never becomes on.

### E3-02 — IMPLEMENTED_SELF_VERIFIED

Distinguish first child start from a fresh grant on recovery.

- Current: Host and parent-dispatch recovery preserve the original cognition ceiling; an OFF child cannot gain cognition after global enable. Ancestor authority is rechecked by the recovery writer.
- Cross-references: EVO-05, EV-17, CC-2
- Code: `internal/session/run_posture.go:62` (`AdmitLaunch`); `runtime/launch_contract.go:168` (`verifyFirstLaunch`)
- Sources: `CORE_EVOLUTION_TODO.md:200`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:666`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:394`
- Baseline terminals: `TestUnverifiedNativeChildCannotStart` pass
- Delivery: c65e48c87a: TestHostResumeExecutionPolicy, TestParentResumeToolOwnsChildUntilParentEnds — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-sr05/joined-after-import-sEJBLQAD/race.jsonl
- Dependencies: SR-03-PARENT
- Acceptance: Distinguish first child start from a fresh grant on recovery.

### E3-03 — IMPLEMENTED_SELF_VERIFIED

Use the admitted run posture for settlement, including restart.

- Current: One settlement path, no separate child cognition state machine.
- Cross-references: CC-3
- Code: `runtime/experience_execution.go:330` (`finalizeCognitiveRun`)
- Sources: `CORE_EVOLUTION_TODO.md:201`
- Baseline terminals: `TestCognitionPostureDisabledOriginsAndPostRunWritesSurviveRestart` pass
- Acceptance: Use the admitted run posture for settlement, including restart.

### E3-04 — IMPLEMENTED_SELF_VERIFIED

Keep durable activation, current execution and recovery separate.

- Current: The SQLite admission records run posture, independently of global activation.
- Cross-references: EV-19, CC-4
- Code: `internal/session/run_posture.go:56` (`AdmitRun`)
- Sources: `CORE_EVOLUTION_TODO.md:202`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:396`
- Baseline terminals: `TestCognitionPostureSQLiteReceipt` pass
- Delivery: f48c263cf5: TestCognitionPostureSQLiteReceipt — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-t05/integrated-5ef0bfc/race.jsonl
- Acceptance: Keep durable activation, current execution and recovery separate.

### E3-05 — IMPLEMENTED_SELF_VERIFIED

SDK Auto is not a CLI maintenance loop; new child preview must obey parent.

- Current: 15c1008 constrained the unstarted child's preview before admission.
- Cross-references: EV-18, EVO-23, NEON-E1-012, CC-5
- Code: `internal/session/run_posture.go:303` (`PreviewCognition`)
- Sources: `CORE_EVOLUTION_TODO.md:203`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:395`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:684`; `bench/evidence/core-post-a4-20261129/e3-preview-publication.json`; `bench/evidence/core-post-a4-20261129/e3-red-preview.meta.json`
- Baseline terminals: `TestEffectivePromptChildAuthority` pass
- Acceptance: SDK Auto is not a CLI maintenance loop; new child preview must obey parent.

### E4-01 — IMPLEMENTED_SELF_VERIFIED

Common engineering instructions, not benchmark rules; preserve role and failover constraints.

- Current: Task/conversation selection is real; tool projection is independent of prompt prose.
- Cross-references: E4-02, E4-03, EV-10, EV-14, EV-15, EVO-07, EVO-16, DRM-08
- Code: `internal/agent/loop.go:32` (`commonPrompt`); `internal/agent/send.go:433` (`projectCandidate`)
- Sources: `CORE_EVOLUTION_TODO.md:221`; `CORE_EVOLUTION_TODO.md:222`; `CORE_EVOLUTION_TODO.md:223`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:373`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:382`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:383`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:668`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:677`; `CORE_EVOLUTION_TODO.md:437`
- Baseline terminals: `TestSystemPromptFollowsTheRunPurpose` pass; `TestT1_BidirectionalCandidateProjectionAndFailover` pass
- Acceptance: Common engineering instructions, not benchmark rules; preserve role and failover constraints.

### E4-04 — IMPLEMENTED_SELF_VERIFIED

Pin marked Anthropic bytes and TTL; correct prompt ADR and process ownership commentary.

- Current: da9470e tests actual HTTP bytes, not a sorted intermediate struct.
- Cross-references: NEON-E1-011
- Code: `provider/anthropic/cache.go:10` (`cacheControl`)
- Sources: `CORE_EVOLUTION_TODO.md:224`; `bench/evidence/core-post-a4-20261129/e4-wire-publication.json`
- Baseline terminals: `TestMarkedWireRequestGolden` pass
- Acceptance: Pin marked Anthropic bytes and TTL; correct prompt ADR and process ownership commentary.

### E4-05 — IMPLEMENTED_SELF_VERIFIED

Price the actually offered tool schemas, distinguish undiscovered tools.

- Current: ToolSchemaCost uses effective capability query and reports unavailable discovery.
- Cross-references: EV-23, EVO-12
- Code: `runtime/capabilities.go:666` (`ToolSchemaCost`)
- Sources: `CORE_EVOLUTION_TODO.md:225`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:387`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:673`
- Baseline terminals: `TestToolSchemaCost` pass
- Acceptance: Price the actually offered tool schemas, distinguish undiscovered tools.

### E4-06 — IMPLEMENTED_SELF_VERIFIED

One durable Runtime Notice: cite observed unknown effects, not a generated guess.

- Current: BeginRun appends one bounded runtime notice from stored inspection, spawn and removed-tool evidence. Its origin reaches the admitted request; it does not authorize replay.
- Cross-references: SR-N3, G-09, DRM-04
- Code: `protocol/agent.go:71` (`ResumeContent`); `runtime/child_inspector.go:162` (`GetNativeChildInspection`)
- Sources: `CORE_EVOLUTION_TODO.md:226`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:209`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:187`; `CORE_EVOLUTION_TODO.md:433`
- Delivery: c65e48c87a: TestRecoveryNoticeCitesOnlySealedInspectorEvidence, TestRecoveryNoticeIdentifiesOnlyProvenSpawn, TestHostResumeExecutionPolicy — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-sr05/joined-after-import-sEJBLQAD/race.jsonl
- Dependencies: SR-03, SR-04
- Acceptance: One durable Runtime Notice: cite observed unknown effects, not a generated guess.

### E4-08 — IMPLEMENTED_SELF_VERIFIED

Record reason(s) for differences from the preceding admitted main request's prefix shape.

- Current: Main request admission compares the observed projection to the immediately preceding possibly dispatched main request of this session, in one SQLite transaction. Unknown outcomes stay in the chain; legacy NULL stops comparison. Digests describe observed shape, not equality of all bytes or a provider cache hit.
- Cross-references: EV-22
- Code: `internal/session/requests.go:207` (`Store.AdmitRequest`); `internal/session/prefix_shape.go:144` (`prefixForAdmission`)
- Sources: `CORE_EVOLUTION_TODO.md:228`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:386`
- Delivery: b6a5c0eb63: TestPrefixEvidenceMatchesFailoverAndReopenedWire failed on 38f094f after three HTTP requests (no stored comparison), then passed under race. TestPrefixPredecessorIsOrderedDurableAndSessionScoped killed the answered-only predecessor mutant. Darwin: 28 top-level and 12 subtests passed under focused race in five packages; build/vet passed. Raw terminals and checksums: bench/evidence/core-post-a4-20261129/e4-prefix-shape/.
- Still missing: Independent review on the integrated candidate remains pending. SR-04 delivery and ContextEpoch are separate decisions.
- Acceptance: Compare actual consecutive requests, including failover, reordered tools, changed state and legacy unknowns; survive reopen.

### E4-09 — IMPLEMENTED_SELF_VERIFIED

Check offered array order at the actual wire boundary without sorting the test input.

- Current: Reversed order is observable by the HTTP fixture.
- Cross-references: E8-11
- Code: `internal/agent/envelope.go:308` (`toolSpecsDigest`)
- Sources: `CORE_EVOLUTION_TODO.md:229`; `CORE_EVOLUTION_TODO.md:357`
- Baseline terminals: `TestToolWireOrderIsIndependentOfAllowlistOrder` pass
- Acceptance: Check offered array order at the actual wire boundary without sorting the test input.

### E5-V2 — INDEPENDENTLY_VERIFIED

Inherit independently accepted V2 only at its reviewed baseline.

- Current: V2 input attribution closed by Neon/E1; no separate rewrite of orchestration.
- Code: `runtime/prompt.go:488` (`EffectivePrompt`)
- Sources: `bench/evidence/e1-final-l4-20261129/planner-a4/GPT62_A4_RULING.md`; `bench/evidence/core-program-20261129/neon-review/NEON_E1_INDEPENDENT_FINAL_REVIEW.md`
- Acceptance: Inherit independently accepted V2 only at its reviewed baseline.

### E5-01 — IMPLEMENTED_SELF_VERIFIED

Ordinary chat may finish with an explicit background job; tasks retain the gate.

- Current: Q13 supersedes the old interactive wait requirement.
- Cross-references: O-04
- Code: `internal/agent/jobgate.go:46` (`jobsCorrection`)
- Sources: `CORE_EVOLUTION_TODO.md:246`
- Baseline terminals: `TestJobGateRefusesFinalWhileARunJobIsActive` pass; `TestInteractiveConversationAcrossTurns` pass
- Acceptance: Ordinary chat may finish with an explicit background job; tasks retain the gate.

### E5-02 — IMPLEMENTED_SELF_VERIFIED

Child prompt does not promise unavailable capabilities.

- Current: Effective child base prompt is tested against actual role limits.
- Cross-references: O-05
- Code: `runtime/prompt.go:488` (`EffectivePrompt`)
- Sources: `CORE_EVOLUTION_TODO.md:247`
- Baseline terminals: `TestEffectivePromptChildBasePrompt` pass
- Acceptance: Child prompt does not promise unavailable capabilities.

### E5-03 — IMPLEMENTED_SELF_VERIFIED

Unknown work remains visible without re-executing it.

- Current: Interrupted tool has typed durable history.
- Cross-references: O-10
- Code: `runtime/child_reconciliation.go:23` (`ReconcileNativeChild`)
- Sources: `CORE_EVOLUTION_TODO.md:248`
- Baseline terminals: `TestKilledAroundAToolIsUnknownAndNotReplayed` pass
- Acceptance: Unknown work remains visible without re-executing it.

### E5-04 — IMPLEMENTED

Retain distinct budget refusal causes.

- Current: Deterministic gates distinguish refusal from completion.
- Cross-references: O-11
- Code: `internal/agent/effort_plan.go:178` (`budgetShortfall`)
- Sources: `CORE_EVOLUTION_TODO.md:249`; `bench/evidence/core-candidate-remediation-20261129/CORE_HISTORICAL_ASSET_COVERAGE.md`
- Acceptance: Retain distinct budget refusal causes.

### E5-O07 — DECISION_MISSING

Erasure of historical Note transcript rows requires explicit privacy policy.

- Current: No retroactive transcript rewriting authorized.
- Cross-references: DRM-12
- Sources: `CORE_EVOLUTION_TODO.md:441`
- Still missing: Keep current behavior pending a recorded policy.
- Acceptance: Erasure of historical Note transcript rows requires explicit privacy policy.

### Q1 — DECISION_FROZEN

Research proportional to risk; no new default monetary caps; formal TB2 has its own explicit profile.

- Current: Governance only. No paid probe, BENCH, or cost gate change.
- Cross-references: Q3, Q4, Q10
- Sources: `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:46`; `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:48`; `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:49`; `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:55`
- Acceptance: Research proportional to risk; no new default monetary caps; formal TB2 has its own explicit profile.

### Q2 — IMPLEMENTED_SELF_VERIFIED

Layered timeouts. At 300s yield the foreground bash process in place; preserve group/output/owner.

- Current: Inline bash promotion hands the same running process, output streams and owner to a Job at 300 seconds; it never reruns the command.
- Cross-references: Q5
- Code: `internal/toolset/shell.go:31` (`shellTimeout`); `internal/toolset/jobs.go:128` (`runShellBackground`); `internal/shell/managed.go:24` (`StartManaged`)
- Sources: `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:47`; `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:50`; `bench/evidence/core-post-a4-20261129/q12-foreground-cutoff-red.stdout`
- Delivery: 5ef0bfc328: TestForegroundWithoutExplicitLimitCanReachHandoff, TestForegroundPromotesSameProcessAndStreams — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-t03/integrated-3805343/race.jsonl
- Dependencies: Q12, Q13
- Acceptance: Handshake test on one real process and PID; partial output, cancellation and total lifetime unchanged.

### Q6 — IMPLEMENTED_SELF_VERIFIED

No implicit ordinary run deadline/step count; tool timeout returns its own result.

- Current: A command timeout reports its result; an earlier Run deadline still ends the Run.
- Cross-references: Q7
- Code: `internal/toolset/shell.go:60` (`runShell`)
- Sources: `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:51`; `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:52`
- Delivery: 5ef0bfc328: TestShellTimeoutIsAToolResultAndTheRunContinues, TestRunDeadlineDuringShellEndsDeadlineWithoutATurnAfterIt — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-t03/integrated-3805343/race.jsonl
- Acceptance: Ordinary Run survives tool timeout, with partial output; test separately from Q5.

### Q8 — OBSOLETE

Historical per-step accounting replaced by Q17.

- Current: Six availability attempts are no longer six per response step.
- Code: `internal/session/retry_contract.go:179` (`ChargeRecovery`)
- Sources: `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:53`
- Baseline terminals: `TestRecoveryContractChargesOncePerRequestAndRefusesStaleRuns` pass
- Acceptance: Historical per-step accounting replaced by Q17.

### Q9 — IMPLEMENTED

Default local Auto; Judge optional.

- Current: Heuristic classifier and optional judge have separate entry points.
- Code: `internal/agent/auto.go:331` (`HeuristicEffort`); `internal/agent/auto.go:215` (`ClassifyWithJudge`)
- Sources: `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:54`
- Acceptance: Default local Auto; Judge optional.

### Q11 — IMPLEMENTED_SELF_VERIFIED

Required checks hard, MaxRepairs default 2 cap 5; subjective review advisory once.

- Current: requiredCheckRepair and advisory gate preserve distinct outcomes.
- Cross-references: Q18
- Code: `internal/agent/verifygate.go:233` (`requiredCheckRepair`)
- Sources: `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:56`; `bench/evidence/core-program-20261129/GPT62_Q12_Q19_RULING.md:18`; `bench/evidence/core-post-a4-20261129/e9-q18-publication.json`
- Baseline terminals: `TestRequiredChecksStopAtRepairLimit` pass; `TestOptionalReviewAdvisesOnceWithoutCertifyingItself` pass
- Acceptance: Required checks hard, MaxRepairs default 2 cap 5; subjective review advisory once.

### Q12 — IMPLEMENTED_SELF_VERIFIED

New agent jobs limited to 3600s from first execution including foreground; preserve Host/legacy zero.

- Current: The default cumulative limit is 3600 seconds from first execution, including foreground time. A shorter explicit limit wins.
- Code: `internal/toolset/jobs.go:128` (`runShellBackground`)
- Sources: `bench/evidence/core-program-20261129/GPT62_Q12_Q19_RULING.md:12`; `bench/evidence/core-post-a4-20261129/e9-q12-publication.json`
- Baseline terminals: `TestBackgroundShellLifetimeCeiling` pass
- Delivery: 5ef0bfc328: TestForegroundPromotionStopsWithinOriginalDeadline, TestBackgroundShellLifetimeCeiling — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-t03/integrated-3805343/race.jsonl
- Dependencies: Q5
- Acceptance: New agent jobs limited to 3600s from first execution including foreground; preserve Host/legacy zero.

### Q13 — IMPLEMENTED_SELF_VERIFIED

Separate turn completion, run stop, parent session cancellation and background child lifetime.

- Current: Parent-triggered recovery is scoped to the live parent Run. Host-triggered recovery survives a normal parent turn; explicit cancellation records the stop cause. Native Windows process containment is tracked separately.
- Cross-references: SR-01e, SR-01f
- Code: `runtime/jobs.go:509` (`endRunJobs`); `internal/session/fences.go:68` (`RevokeSessionAndStopJobs`)
- Sources: `bench/evidence/core-program-20261129/GPT62_Q12_Q19_RULING.md:13`; `bench/evidence/core-post-a4-20261129/q13-lifetime-publication.json`
- Baseline terminals: `TestRetainedJobBlocksPeerWorktreeCleanup` pass; `TestCleanupRevalidatesDiscardAfterJobDrain` pass
- Delivery: bdae6d5c47: TestParentResumeToolOwnsChildUntilParentEnds, TestParentCompletionCancelsItsRunningChild — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-parent-tool/joined-fix-20261130-141728/race.jsonl
- Dependencies: SR-03
- Acceptance: Separate turn completion, run stop, parent session cancellation and background child lifetime.

### Q14 — IMPLEMENTED_SELF_VERIFIED

Inventory then confirmed bounded drain. Timeouts never certify close.

- Current: Engine-owned work only, snapshot rechecked, cleanup failures remain unconfirmed.
- Code: `runtime/shutdown.go:64` (`Shutdown`)
- Sources: `bench/evidence/core-program-20261129/GPT62_Q12_Q19_RULING.md:14`
- Baseline terminals: `TestShutdownDeadlineNeverCertifiesLiveDrain` pass; `TestShutdownSeesRunArrivingDuringInventory` pass; `TestShutdownFailureNeverConfirmsCleanup` pass
- Acceptance: Inventory then confirmed bounded drain. Timeouts never certify close.

### Q15 — IMPLEMENTED_SELF_VERIFIED

Auto cap xhigh, faithful wire semantics, equivalent failover, observable requested/effective.

- Current: Candidate wire support and selected effort are checked before sending; stored on admission.
- Code: `internal/agent/effort_plan.go:35` (`lockedFailover`); `internal/session/requests.go:97` (`RequestEffort`)
- Sources: `bench/evidence/core-program-20261129/GPT62_Q12_Q19_RULING.md:15`; `bench/evidence/core-post-a4-20261129/q15-final-gate.json`
- Baseline terminals: `TestExplicitEffortUsesOnlyFaithfulCandidates` pass
- Acceptance: Auto cap xhigh, faithful wire semantics, equivalent failover, observable requested/effective.

### Q16 — IMPLEMENTED_SELF_VERIFIED

Host lock, bounded suggestion, profile, parent resolved fallback; respect parent/host and subagentMax ceilings.

- Current: Both native launchers bind the Host lock, bounded suggestion, profile or actual parent request fallback. Proposals keep their original evidence; recovery pins a provable route and effort.
- Code: `runtime/agent.go:162` (`inheritChildExecution`); `runtime/launch_contract.go:29` (`snapshotChildLaunch`)
- Sources: `bench/evidence/core-program-20261129/GPT62_Q12_Q19_RULING.md:16`; `bench/evidence/core-post-a4-20261129/q16-child-fallback-red.stdout`
- Delivery: 3805343677: TestChildEffortAdmittedAtActualSubagentRequest, TestChildEffortAdmittedAtExecutionAndProposalRequest, TestChildEffortSecondEngineRestoresDispatchedFallback, TestChildWithoutProfileEffortUsesParentsResolvedLevel — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-t04/integrated-b6a5c0e/race.jsonl
- Dependencies: Q15, SR-02
- Acceptance: Assert actual child request/receipt for each precedence and rejection case; no client on denied launch.

### Q17 — IMPLEMENTED_SELF_VERIFIED

Top-level availability contract survives steps, candidates and same-contract resumes. Protocol adaptation separate.

- Current: The top-level generation owns the shared availability allowance; an old child cannot borrow the next turn’s allowance. Fault recovery and protocol adaptation are accounted separately.
- Code: `internal/session/retry_contract.go:179` (`ChargeRecovery`); `internal/session/retry_contract.go:274` (`nextRetryContract`)
- Sources: `bench/evidence/core-program-20261129/GPT62_Q12_Q19_RULING.md:17`; `bench/evidence/core-post-a4-20261129/q17-final-gate.json`
- Baseline terminals: `TestRecoveryContractChargesOncePerRequestAndRefusesStaleRuns` pass; `TestRecoveryContractChargeRollsBackOnInjectedFailure` pass
- Delivery: f48c263cf5: TestChildRecoveryRootAllowanceRacesAndNewTurn, TestRecoveryContractChargesOncePerRequestAndRefusesStaleRuns — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-t05/integrated-5ef0bfc/race.jsonl
- Dependencies: SR-02, SR-03
- Acceptance: Top-level availability contract survives steps, candidates and same-contract resumes. Protocol adaptation separate.

### Q19 — DECISION_FROZEN

v0.2.0 baseline then v0.3.0 recovery/effort; same Core/Desktop version at release.

- Current: Scope only. No version edit, release, tag or Desktop change.
- Cross-references: DRM-06, EV-28
- Code: `runtime/engine.go:44` (`GoRuntimePreviewVersion`)
- Sources: `bench/evidence/core-program-20261129/GPT62_Q12_Q19_RULING.md:19`; `CORE_EVOLUTION_TODO.md:435`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:411`
- Acceptance: v0.2.0 baseline then v0.3.0 recovery/effort; same Core/Desktop version at release.

### SR-00 — IMPLEMENTED_SELF_VERIFIED

One lifecycle authority: sessions and run epoch. Do not introduce agent_executions.state.

- Current: Session status, Run ID and epoch remain the lifecycle authority; a stale owner cannot settle its successor.
- Cross-references: DRM-02, C-02, H-12
- Code: `internal/session/start.go:77` (`BeginRun`); `internal/session/child_inspector.go:59` (`ChildInspectionReceipt`)
- Sources: `CORE_EVOLUTION_TODO.md:431`; `CORE_EVOLUTION_TODO.md:412`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:701`; `wt/core-evolution-delivery/docs/adr/0025-subagent-recovery-contract.md`
- Baseline terminals: `TestRunEpochFencesTerminalAndUsageWrites` pass
- Delivery: ebdcb07410: TestRunEpochFencesTerminalAndUsageWrites, TestChildReconciliationRollsBackAndRetainsUnknownEffects — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-t07/integrated-732ded0/race.jsonl
- Acceptance: One lifecycle authority: sessions and run epoch. Do not introduce agent_executions.state.

### SR-01a — PARTIAL

Never signal from an old database PID or replay a dead owner's queued work.

- Current: Local Unix owner death and peer cleanup use live ownership evidence. Unsettled Jobs block recovery. Windows has its own gate; no legacy PID or cross-platform result is inferred.
- Cross-references: SR-01b, G-12, NEON-E1-010
- Code: `internal/shell/managed.go:24` (`StartManaged`); `internal/jobs/jobs.go:524` (`cancelJobs`)
- Sources: `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:190`; `bench/evidence/core-post-a4-20261129/sr01a-publication.json`
- Baseline terminals: `TestRestartAfterOwnerDeath` pass
- Delivery: ebdcb07410: TestOwnerKillStopsTheRunningCommand, TestRestartAfterOwnerDeath, TestRetainedJobBlocksPeerWorktreeCleanup — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-t07/integrated-732ded0/race.jsonl
- Still missing: Native Windows execution is separate; ordinary Unix process cleanup is not a delegated Linux guard replacement test.
- Acceptance: Never signal from an old database PID or replay a dead owner's queued work.

### SR-01-WINDOWS — PARTIAL

Windows cleanup needs a native live-process tree test.

- Current: Windows managed commands use kernel process-tree containment. The workflow can run live descendant, timeout, owner-death and unrelated-process checks on the exact evolution SHA; compilation is not execution.
- Code: `internal/jobs/process_windows.go:28` (`signalGroup`)
- Sources: `CORE_EVOLUTION_TODO.md:282`
- Delivery: Native Windows gate not yet executed. Compile-only receipt: bench/evidence/core-post-a4-20261129/unified-t07/integrated-732ded0/windows-compile.exit
- Still missing: Exact frozen SHA, native Windows run and required per-test terminals.
- Acceptance: Hold real descendant, exercise timeout/kill and lost owner under windows; verify tree and unrelated process.

### SR-01c — IMPLEMENTED_SELF_VERIFIED

Missing native child relation fails closed even for preview.

- Current: checkChildRelation + launch verification reject an orphan, not a root admission.
- Cross-references: G-02, OSR-15
- Code: `internal/session/run_posture.go:28` (`checkChildRelation`); `runtime/launch_contract.go:168` (`verifyFirstLaunch`)
- Sources: `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:180`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:571`; `bench/evidence/core-post-a4-20261129/sr01c-green-set.jsonl`
- Acceptance: Missing native child relation fails closed even for preview.

### SR-01d — IMPLEMENTED_SELF_VERIFIED

Run ID and epoch fence terminal and usage writes on the owning session.

- Current: BeginRun increments durable identity in one write.
- Code: `internal/session/start.go:77` (`BeginRun`)
- Sources: `bench/evidence/core-post-a4-20261129/sr01d-publication.json`
- Baseline terminals: `TestRunEpochFencesTerminalAndUsageWrites` pass
- Acceptance: Run ID and epoch fence terminal and usage writes on the owning session.

### NEON-E1-009 — IMPLEMENTED_SELF_VERIFIED

Determine natural exit vs concurrent cancellation from actual process observation.

- Current: The real process exit is observed before classifying a late stop. Tests distinguish ordinary exit 0, exit 7, and cancel-first.
- Code: `internal/jobs/jobs.go:876` (`waitCommand`)
- Sources: `bench/evidence/core-program-20261129/neon-review/NEON_JOB_CANCELLATION_REVIEW.md`
- Delivery: ebdcb07410: TestObservedJobExitPrecedesLateCancellation — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-t07/integrated-732ded0/race.jsonl
- Acceptance: Deterministic handshakes for both orderings; clean exit code retained when exit wins.

### NEON-E1-INC-NOTE-01 — IMPLEMENTED_SELF_VERIFIED

Deletion must distinguish a failed/timed-out process from unconfirmed cleanup.

- Current: An earlier active snapshot is reconciled against the joined terminal result, separating ordinary exit and timeout from unconfirmed cleanup.
- Code: `internal/jobs/jobs.go:524` (`cancelJobs`)
- Sources: `bench/evidence/core-program-20261129/neon-review/incremental-r2/NEON_E1_INCREMENTAL_REVIEW.md`
- Delivery: ebdcb07410: TestCleanupAfterSnapshotClassifiesTerminalEvidence, TestSessionCancelFailsWhenSnapshotLosesToUnknownOutcome — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-t07/integrated-732ded0/race.jsonl
- Acceptance: Two orderings for natural failure vs failed cleanup; do not treat all failed jobs as safe.

### SR-N6 — IMPLEMENTED_SELF_VERIFIED

Keep unreadable job state fail-closed; diagnose and bound impact.

- Current: An invalid owned Job state causes a scoped storage error and cannot certify completion or retry. Unrelated sessions remain usable.
- Code: `internal/agent/jobgate.go:46` (`jobsCorrection`); `runtime/jobs.go:486` (`ActiveJobs`)
- Sources: `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:212`
- Baseline terminals: `TestJobGateUnreadableStateCannotCertifyCompletion` pass
- Delivery: ebdcb07410: TestInvalidJobStateIsConfinedToItsOwner, TestResumedRunWithCorruptJobCannotCertifyCompletion, TestJobGateUnreadableStateCannotCertifyCompletion — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-t07/integrated-732ded0/race.jsonl
- Dependencies: SR-06
- Acceptance: Keep unreadable job state fail-closed; diagnose and bound impact.

### SR-02 — IMPLEMENTED_SELF_VERIFIED

Bind immutable launch identity, tools, model policy, cognition, remaining resources and deadline.

- Current: Native first launch and recovery use the immutable role, model, tool ceilings, cognition, effort and resources. A relation determines capacity but never authorizes an ordinary Host to consume a reservation.
- Cross-references: EV-26, G-01, OSR-09, OSR-10
- Code: `internal/session/launch_contract.go:29` (`ChildLaunchContract`); `runtime/launch_contract.go:168` (`verifyFirstLaunch`)
- Sources: `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:404`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:179`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:565`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:566`
- Baseline terminals: `TestNativeChildLaunchContractSurvivesReopen` pass; `TestUnverifiedNativeChildCannotStart` pass; `TestFirstChildRequestCannotAddToolsToItsReservation` pass
- Delivery: c65e48c87a: TestFirstChildRequestCannotAddToolsToItsReservation, TestUnverifiedNativeChildCannotStart, TestChildEffortSecondEngineRestoresDispatchedFallback, TestHostResumeExecutionPolicy — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-sr05/joined-after-import-sEJBLQAD/race.jsonl
- Dependencies: Q16, SR-01d
- Acceptance: Bind immutable launch identity, tools, model policy, cognition, remaining resources and deadline.

### SR-02-SPAWN — IMPLEMENTED_SELF_VERIFIED

Atomic child/relation/contract; same parent call has one winner; compensate only owned clean new worktrees.

- Current: Start happens after reservation; a reservation with no committed Run never reports started.
- Cross-references: G-03, H-11, OSR-05
- Code: `internal/session/launch_contract.go:149` (`saveChildLaunch`); `internal/session/child_inspector.go:367` (`resolveSpawn`)
- Sources: `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:181`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:700`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:561`; `bench/evidence/core-post-a4-20261129/sr02-claim-final-gate.json`; `bench/evidence/core-post-a4-20261129/sr02-h11-final-gate.json`
- Baseline terminals: `TestSpawnRelationFailurePublishesNoPartialChild` pass; `TestSR03InspectorSpawn` pass
- Acceptance: Atomic child/relation/contract; same parent call has one winner; compensate only owned clean new worktrees.

### SR-03-RECOVER — IMPLEMENTED_SELF_VERIFIED

Quiesce and reconcile under lock without sending work; preserve uncertain outcomes.

- Current: Host Recover primitive is ReconcileNativeChild. Unknown/active Jobs stop it.
- Code: `runtime/child_reconciliation.go:23` (`ReconcileNativeChild`)
- Sources: `bench/evidence/core-post-a4-20261129/sr03-inspector/SR03_INSPECTOR_FINAL_HANDOFF.md`
- Baseline terminals: `TestExplicitNativeChildReconciliationDoesNotReplay` pass
- Acceptance: Quiesce and reconcile under lock without sending work; preserve uncertain outcomes.

### SR-03-INSPECT — IMPLEMENTED_SELF_VERIFIED

Observe one bounded effect, classify independently of historical execution; external effect without receipt unverifiable.

- Current: Managed worktree and run locks; same intent replays original, review cannot authorize execution.
- Cross-references: OSR-04, OSR-17, OSR-20
- Code: `runtime/child_inspector.go:37` (`InspectNativeChildEffect`); `internal/session/child_inspector.go:535` (`commitInspection`)
- Sources: `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:560`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:573`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:576`; `bench/evidence/core-post-a4-20261129/sr03-inspector/si24-final-verified-gates.json`
- Baseline terminals: `TestSR03InspectorSI15ReceiptWriteFailureLeavesNoTrace` pass; `TestSR03InspectorSI17RetentionAndOriginalOutcome` pass
- Acceptance: Observe one bounded effect, classify independently of historical execution; external effect without receipt unverifiable.

### SR-03-PARENT — IMPLEMENTED_SELF_VERIFIED

Persist parent/ancestor binding, distinguish Host from live parent; never grant on lookup.

- Current: The parent tool binds to a live admitted dispatch, child epoch, required delegation capability and complete ancestor chain. The public Host path is separate; read-only plans initiate nothing.
- Cross-references: G-04, OSR-06, OSR-07, OSR-08, OSR-12, EV-25
- Code: `internal/session/child_inspector.go:154` (`pin`); `runtime/launch_contract.go:168` (`verifyFirstLaunch`)
- Sources: `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:182`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:562`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:563`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:564`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:568`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:403`
- Baseline terminals: `TestSR03InspectorLedgerAuth` pass
- Delivery: bdae6d5c47: TestParentResumeRejectsDispatchOrOwnerRaceAtCommit, TestParentResumeCannotRetargetOrSerializeAuthority, TestParentRecoveryPlanPagedPrivateAndInert, TestParentResumeImportedGrandchildHasNoNativeAuthority — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-parent-tool/joined-fix-20261130-141728/race.jsonl
- Dependencies: SR-02
- Acceptance: Persist parent/ancestor binding, distinguish Host from live parent; never grant on lookup.

### SR-03-BUDGET — IMPLEMENTED_SELF_VERIFIED

Five fault recoveries, not five fresh budgets. Distinguish cause; no debit on first start.

- Current: The initial five fault recoveries and later exact Host authorization use the fault ledger, not the availability allowance; counters and epoch change with a successful BeginRun.
- Cross-references: G-06, EVO-06, OSR-11, C-11
- Code: `internal/session/retry_contract.go:179` (`ChargeRecovery`); `internal/session/start.go:77` (`BeginRun`)
- Sources: `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:184`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:667`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:567`; `CORE_EVOLUTION_TODO.md:421`
- Delivery: bdae6d5c47: TestChildRecoveryAtomicFaultBudgetAndReopen, TestChildRecoveryResourceDeadlineAndTerminal, TestChildRecoveryGrantDoesNotWidenLimits, TestHostChildGrantAfterFiveCrashRecoveries — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-parent-tool/joined-fix-20261130-141728/race.jsonl
- Dependencies: SR-02, SR-03-PARENT
- Acceptance: Five fault recoveries, not five fresh budgets. Distinguish cause; no debit on first start.

### SR-03-ACTIONS — IMPLEMENTED_SELF_VERIFIED

Resume same child/transcript/worktree with fresh Run; Abandon closes; Restart and Re-explore allocate a different child.

- Current: Resume allocates a new Run/epoch on the same child. A new successor uses a distinct session and preserves the predecessor checkout; exhausted or drifted runs require exact Host evidence.
- Cross-references: OSR-02, OSR-18
- Code: `runtime/child_reconciliation.go:23` (`ReconcileNativeChild`); `runtime/launch_contract.go:168` (`verifyFirstLaunch`)
- Sources: `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:558`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:574`
- Delivery: c65e48c87a: TestHostChildRecoveryReopenWithoutToolReplay, TestHostChildRestartRetainsOriginalWorktree, TestNativeChildWorktreeDriftColdReopen, TestHostChildGrantAfterFiveCrashRecoveries — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-sr05/joined-after-import-sEJBLQAD/race.jsonl
- Dependencies: SR-03-BUDGET, SR-03-PARENT, Q16
- Acceptance: Resume same child/transcript/worktree with fresh Run; Abandon closes; Restart and Re-explore allocate a different child.

### G-07 — IMPLEMENTED_SELF_VERIFIED

Existing Hub retry is deliberately same-process; native recovery requires durable evidence. Do not persist Go options or callbacks.

- Current: Hub retry remains intentionally process-local. Explicit native recovery uses durable identity, command and epoch after a cold reopen; it does not serialize Host callbacks.
- Cross-references: SR-N2, OSR-01
- Code: `runtime/hub_control.go:595` (`hubRetry`); `runtime/supervisor.go:59` (`RunSupervisor`)
- Sources: `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:185`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:208`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:557`; `wt/core-evolution-delivery/docs/reports/harness-evolution-hub-20261110.md:192`
- Baseline terminals: `TestHubCommandCancelAndRetry` pass; `TestHubCommandWithoutARecordedOutcomeIsNotRunAfterRestart` pass
- Delivery: c65e48c87a: TestHostChildRecoveryReopenWithoutToolReplay — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-sr05/joined-after-import-sEJBLQAD/race.jsonl
- Dependencies: SR-03-ACTIONS
- Acceptance: Existing Hub retry is deliberately same-process; native recovery requires durable evidence. Do not persist Go options or callbacks.

### SR-04 — IMPLEMENTED_SELF_VERIFIED

Stable terminal notification in same transaction; delivery ACK bound to admitted request, separate disposition, max three redeliveries.

- Current: Execution children, read-only children and Jobs share the TaskMark path. Terminal, request ACK and read disposition are separate. Stale projections cannot dispatch or acknowledge.
- Cross-references: G-08, SR-N1, OSR-19, DRM-01
- Code: `internal/taskstate/tasks.go:68` (`TaskMark`); `runtime/tasks.go:691` (`taskResults`)
- Sources: `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:186`; `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:207`; `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:575`; `CORE_EVOLUTION_TODO.md:430`
- Delivery: c65e48c87a: TestTaskNoticeTerminalRollbackReopenAndLostACK, TestTaskNoticeNativeResumeDeliversBothGenerations, TestNoticeAdmissionProjectionFI, TestNoticeProcessFaultBoundaries — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-sr05/joined-after-import-sEJBLQAD/race.jsonl
- Dependencies: SR-03-ACTIONS
- Acceptance: Stable terminal notification in same transaction; delivery ACK bound to admitted request, separate disposition, max three redeliveries.

### SR-05 — PARTIAL

Unify start/resume resource slots, isolation, fairness, epoch, retention, tombstone and erasure.

- Current: Synchronous and supervised starts share Engine capacity. Live per-parent leases also cover uncommitted first starts and Host recovery across Engines. Refusal creates no child, request, recovery command or notice.
- Cross-references: OSR-16
- Code: `runtime/supervisor.go:347` (`checkChildLimit`); `runtime/taskstate.go:141` (`ResetContext`); `runtime/worktree_safety.go:620` (`DeleteSession`)
- Sources: `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:572`
- Baseline terminals: `TestRetainedJobBlocksPeerWorktreeCleanup` pass
- Delivery: c65e48c87a: TestSyncAndAsyncShareAdmissionBeforeDurableWrites, TestPeerChildQuotaIncludesUncommittedStart, TestHostRecoverySharesSiblingCapacityAcrossEngines — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-sr05/joined-after-import-sEJBLQAD/race.jsonl
- Still missing: Combined checkpoint pruning, live recovery deletion preview and late-command erasure regression pending.
- Dependencies: SR-03-ACTIONS, SR-04
- Acceptance: Unify start/resume resource slots, isolation, fairness, epoch, retention, tombstone and erasure.

### H-08 — IMPLEMENTED_SELF_VERIFIED

Assess lock behavior only on the supported state-directory filesystem.

- Current: Local filesystem process locks and SQLite epoch checks are in scope. Releasing or killing a real owner permits a later admission. No NFS, SMB or distributed lock guarantee.
- Code: `internal/runlock/runlock.go:34` (`TryAcquire`); `internal/session/start.go:77` (`BeginRun`)
- Sources: `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:697`
- Baseline terminals: `TestExplicitNativeChildReconciliationDoesNotReplay` pass
- Delivery: c65e48c87a: TestCrossProcessKill, TestNativeRecoveryCompetingHostProcesses — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-sr05/joined-after-import-sEJBLQAD/race.jsonl
- Dependencies: SR-05
- Acceptance: Assess lock behavior only on the supported state-directory filesystem.

### SR-N5 — PARTIAL

Deduplicate crash, two-owner and SQLite fault fixtures by invariant, not by report label.

- Current: Actual owner death and a pre-commit crash, competing Host processes and a committed tool result are exercised. Do not count isolated platform checks or missing original Carbon cases as passed.
- Cross-references: SR-06
- Code: `runtime/child_reconciliation.go:23` (`ReconcileNativeChild`); `internal/session/start.go:77` (`BeginRun`)
- Sources: `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:211`
- Baseline terminals: `TestExplicitNativeChildReconciliationDoesNotReplay` pass; `TestSpawnRelationFailurePublishesNoPartialChild` pass
- Delivery: c65e48c87a: TestNativeRecoveryTransactionOwnerKilled, TestNativeRecoveryCompetingHostProcesses, TestNoticeProcessFaultBoundaries, TestWorktreeConfirmationMigrationOwnerDeath — PASS, scoped Darwin race. bench/evidence/core-post-a4-20261129/unified-sr05/joined-after-import-sEJBLQAD/race.jsonl
- Still missing: Final R/V index and native/platform dispositions; Carbon original FI definitions unavailable.
- Dependencies: SR-05, Q17
- Acceptance: Deduplicate crash, two-owner and SQLite fault fixtures by invariant, not by report label.

### G-05 — IMPLEMENTED_SELF_VERIFIED

Base stored an aggregate pre_ref without the evidence needed for later comparison.

- Current: Capture bounded immutable witnesses during native admission; compare using the original ref and execution identity.
- Code: `runtime/child_inspector.go:37` (`InspectNativeChildEffect`)
- Sources: `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:183`; `bench/evidence/core-post-a4-20261129/sr03-inspector/SR03_INSPECTOR_FINDING_CLOSURE.json`; `bench/evidence/core-post-a4-20261129/si24-red.meta.json`; `bench/evidence/core-post-a4-20261129/sr03-inspector/SR03_INSPECTOR_DESIGN.md`
- Baseline terminals: `TestSR03InspectorSI/SI01_unchanged_with_absent_target_and_no_content_in_the_witness` pass; `TestSR03InspectorSI/SI04_missing_witness_and_unsafe_captures_stay_unavailable` pass; `TestSR03InspectorSI/SI05_a_tampered_witness_or_another_execution_is_refused` pass
- Acceptance: Capture bounded immutable witnesses during native admission; compare using the original ref and execution identity. Preserve all mapped negative controls and have Neon independently verify them.

### SI-F02 — IMPLEMENTED_SELF_VERIFIED

Intermediate workspace route lacked its own capture; an ancestor becoming a regular file looked like a change.

- Current: Use workspace-specific Git plumbing; refuse unverifiable path ancestry rather than treating it as absence.
- Code: `runtime/child_inspector.go:37` (`InspectNativeChildEffect`)
- Sources: `bench/evidence/core-post-a4-20261129/sr03-inspector/SR03_INSPECTOR_FINDING_CLOSURE.json`; `bench/evidence/core-post-a4-20261129/si24-ws-red.meta.json`
- Baseline terminals: `TestSR03InspectorSI/SI06_a_target_or_an_ancestor_replaced_by_a_link_is_unverifiable` pass; `TestSR03InspectorSI/SI06b_a_missing_ancestor_is_absence,_a_file_in_its_place_is_unverifiable` pass; `TestSR03InspectorSI/SI07_a_moved_HEAD_and_a_same-HEAD_branch_switch_are_drifted` pass; `TestSR03InspectorSI/SI08_ignored,_dirty_and_staged_content_are_observed_without_mtime` pass
- Acceptance: Use workspace-specific Git plumbing; refuse unverifiable path ancestry rather than treating it as absence. Preserve all mapped negative controls and have Neon independently verify them.

### SI-F03 — IMPLEMENTED_SELF_VERIFIED

Intermediate duplicate path disclosed a receipt before validating parent or revocation.

- Current: Pin parent, child, fences, Run and epoch before reading any named receipt in the same snapshot.
- Code: `internal/session/child_inspector.go:154` (`pin`)
- Sources: `bench/evidence/core-post-a4-20261129/sr03-inspector/SR03_INSPECTOR_FINDING_CLOSURE.json`; `bench/evidence/core-post-a4-20261129/si24-ledger-auth-red.meta.json`
- Baseline terminals: `TestSR03InspectorSI12CommandReplay` pass; `TestSR03InspectorSI12CommandReplay/SI13_conflicting_execution` pass; `TestSR03InspectorSI12CommandReplay/SI13_conflicting_execution` pass
- Acceptance: Pin parent, child, fences, Run and epoch before reading any named receipt in the same snapshot. Preserve all mapped negative controls and have Neon independently verify them.

### SI-F04 — IMPLEMENTED_SELF_VERIFIED

A changed review disposition was accepted as duplicate; Get could not read a review.

- Current: Compare exact intent and return either allowed verb through the same validated reader.
- Code: `internal/session/child_inspector.go:352` (`sameIntent`)
- Sources: `bench/evidence/core-post-a4-20261129/sr03-inspector/SR03_INSPECTOR_FINDING_CLOSURE.json`; `bench/evidence/core-post-a4-20261129/si24-ledger-auth-red.meta.json`
- Baseline terminals: `TestSR03InspectorSI12CommandReplay/SI13_conflicting_execution` pass; `TestSR03InspectorSI17RetentionAndOriginalOutcome` pass
- Acceptance: Compare exact intent and return either allowed verb through the same validated reader. Preserve all mapped negative controls and have Neon independently verify them.

### SI-F05 — IMPLEMENTED_SELF_VERIFIED

Intermediate spawn lookup used the wrong parent and failed to distinguish absence from a committed reservation.

- Current: Resolve at the final SQLite cut under the execution-owning Session; verify claim, digest, call identity, edge, contract and child Run.
- Code: `internal/session/child_inspector.go:367` (`resolveSpawn`)
- Sources: `bench/evidence/core-post-a4-20261129/sr03-inspector/SR03_INSPECTOR_FINDING_CLOSURE.json`; `bench/evidence/core-post-a4-20261129/si24-spawn-red.meta.json`; `bench/evidence/core-post-a4-20261129/sr03-inspector/spawn-owner-red.json`
- Baseline terminals: `TestSR03InspectorSpawn/SI09_committed_but_result_missing` pass; `TestSR03InspectorSpawn/SI10_uncommitted_never_creates` pass
- Acceptance: Resolve at the final SQLite cut under the execution-owning Session; verify claim, digest, call identity, edge, contract and child Run. Preserve all mapped negative controls and have Neon independently verify them.

## Historical source crosswalk

References are namespaced: OSR numbers refer to Opus questions, not SR implementation stages; FABLE-F numbers are not the E1 findings. R/V are test specifications, not completed runs.

| ID | Source | Disposition |
|---|---|---|
| Q1 | `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:46` | See Q1 |
| Q2 | `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:47` | See Q2 |
| Q3 | `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:48` | See Q1 |
| Q4 | `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:49` | See Q1 |
| Q5 | `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:50` | See Q2 |
| Q6 | `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:51` | See Q6 |
| Q7 | `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:52` | See Q6 |
| Q8 | `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:53` | See Q8 |
| Q9 | `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:54` | See Q9 |
| Q10 | `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:55` | See Q1 |
| Q11 | `bench/evidence/runtime-agent-architecture-evolution-20261126/DECISION_TREE.md:56` | See Q11 |
| Q12 | `bench/evidence/core-program-20261129/GPT62_Q12_Q19_RULING.md:12` | See Q12 |
| Q13 | `bench/evidence/core-program-20261129/GPT62_Q12_Q19_RULING.md:13` | See Q13 |
| Q14 | `bench/evidence/core-program-20261129/GPT62_Q12_Q19_RULING.md:14` | See Q14 |
| Q15 | `bench/evidence/core-program-20261129/GPT62_Q12_Q19_RULING.md:15` | See Q15 |
| Q16 | `bench/evidence/core-program-20261129/GPT62_Q12_Q19_RULING.md:16` | See Q16 |
| Q17 | `bench/evidence/core-program-20261129/GPT62_Q12_Q19_RULING.md:17` | See Q17 |
| Q18 | `bench/evidence/core-program-20261129/GPT62_Q12_Q19_RULING.md:18` | See Q11 |
| Q19 | `bench/evidence/core-program-20261129/GPT62_Q12_Q19_RULING.md:19` | See Q19 |
| E2-01 | `CORE_EVOLUTION_TODO.md:177` | See E2-01 |
| E2-02 | `CORE_EVOLUTION_TODO.md:178` | See E2-02 |
| E2-03 | `CORE_EVOLUTION_TODO.md:179` | See E2-03 |
| E2-04 | `CORE_EVOLUTION_TODO.md:180` | See E2-04 |
| E2-05 | `CORE_EVOLUTION_TODO.md:181` | See E2-05 |
| E3-01 | `CORE_EVOLUTION_TODO.md:199` | See E3-01 |
| E3-02 | `CORE_EVOLUTION_TODO.md:200` | See E3-02 |
| E3-03 | `CORE_EVOLUTION_TODO.md:201` | See E3-03 |
| E3-04 | `CORE_EVOLUTION_TODO.md:202` | See E3-04 |
| E3-05 | `CORE_EVOLUTION_TODO.md:203` | See E3-05 |
| E4-01 | `CORE_EVOLUTION_TODO.md:221` | See E4-01 |
| E4-02 | `CORE_EVOLUTION_TODO.md:222` | See E4-01 |
| E4-03 | `CORE_EVOLUTION_TODO.md:223` | See E4-01 |
| E4-04 | `CORE_EVOLUTION_TODO.md:224` | See E4-04 |
| E4-05 | `CORE_EVOLUTION_TODO.md:225` | See E4-05 |
| E4-06 | `CORE_EVOLUTION_TODO.md:226` | See E4-06 |
| E4-07 | `CORE_EVOLUTION_TODO.md:227` | See E2-05 |
| E4-08 | `CORE_EVOLUTION_TODO.md:228` | See E4-08 |
| E4-09 | `CORE_EVOLUTION_TODO.md:229` | See E4-09 |
| E5-01 | `CORE_EVOLUTION_TODO.md:246` | See E5-01 |
| E5-02 | `CORE_EVOLUTION_TODO.md:247` | See E5-02 |
| E5-03 | `CORE_EVOLUTION_TODO.md:248` | See E5-03 |
| E5-04 | `CORE_EVOLUTION_TODO.md:249` | See E5-04 |
| E8-01 | `CORE_EVOLUTION_TODO.md:347` | IMPLEMENTED_SELF_VERIFIED: frozen skill subtree d815f0d (p2-e8-reconciliation.json). |
| E8-02 | `CORE_EVOLUTION_TODO.md:348` | IMPLEMENTED_SELF_VERIFIED: ordinary hosted CI corrected; final candidate still needs its own CI. |
| E8-03 | `CORE_EVOLUTION_TODO.md:349` | IMPLEMENTED: 30m per package in CI/release-check; not the original failure cause. |
| E8-04 | `CORE_EVOLUTION_TODO.md:350` | Conditional E8 support, not a general rewrite mandate: 入库前脱敏. Establish actual need for final gates. |
| E8-05 | `CORE_EVOLUTION_TODO.md:351` | Conditional E8 support, not a general rewrite mandate: . Establish actual need for final gates. |
| E8-06 | `CORE_EVOLUTION_TODO.md:352` | Conditional E8 support, not a general rewrite mandate: 可加速 E7 反馈. Establish actual need for final gates. |
| E8-07 | `CORE_EVOLUTION_TODO.md:353` | Conditional E8 support, not a general rewrite mandate: . Establish actual need for final gates. |
| E8-08 | `CORE_EVOLUTION_TODO.md:354` | Conditional E8 support, not a general rewrite mandate: 只改测试. Establish actual need for final gates. |
| E8-09 | `CORE_EVOLUTION_TODO.md:355` | Conditional E8 support, not a general rewrite mandate: . Establish actual need for final gates. |
| E8-10 | `CORE_EVOLUTION_TODO.md:356` | IMPLEMENTED_SELF_VERIFIED: LT-G2 Linux fixture; E1 independent ruling applies to the original scope. |
| E8-11 | `CORE_EVOLUTION_TODO.md:357` | See E4-09 |
| E8-12 | `CORE_EVOLUTION_TODO.md:358` | DEFERRED_APPROVED: IR-F09 |
| E8-13 | `CORE_EVOLUTION_TODO.md:359` | DEFERRED_APPROVED: next skill iteration |
| E8-14 | `CORE_EVOLUTION_TODO.md:360` | Documentation only; not part of code readiness. |
| C-01 | `CORE_EVOLUTION_TODO.md:411` | See SR-04; original alternatives are not separate mandates. |
| C-02 | `CORE_EVOLUTION_TODO.md:412` | See SR-00 |
| C-03 | `CORE_EVOLUTION_TODO.md:413` | See SR-04 |
| C-04 | `CORE_EVOLUTION_TODO.md:414` | See SR-00; original alternatives are not separate mandates. |
| C-05 | `CORE_EVOLUTION_TODO.md:415` | See E8-01; original alternatives are not separate mandates. |
| C-06 | `CORE_EVOLUTION_TODO.md:416` | See E8-01; original alternatives are not separate mandates. |
| C-07 | `CORE_EVOLUTION_TODO.md:417` | See E1; original alternatives are not separate mandates. |
| C-08 | `CORE_EVOLUTION_TODO.md:418` | See E1; original alternatives are not separate mandates. |
| C-09 | `CORE_EVOLUTION_TODO.md:419` | See SR-02 |
| C-10 | `CORE_EVOLUTION_TODO.md:420` | See E3-01 |
| C-11 | `CORE_EVOLUTION_TODO.md:421` | See SR-03-BUDGET |
| C-12 | `CORE_EVOLUTION_TODO.md:422` | See Q19; original alternatives are not separate mandates. |
| C-13 | `CORE_EVOLUTION_TODO.md:423` | See Q19; original alternatives are not separate mandates. |
| C-14 | `CORE_EVOLUTION_TODO.md:424` | See E1; original alternatives are not separate mandates. |
| DRM-01 | `CORE_EVOLUTION_TODO.md:430` | See SR-04 |
| DRM-02 | `CORE_EVOLUTION_TODO.md:431` | See SR-00 |
| DRM-03 | `CORE_EVOLUTION_TODO.md:432` | See E2-05 |
| DRM-04 | `CORE_EVOLUTION_TODO.md:433` | See E4-06 |
| DRM-05 | `CORE_EVOLUTION_TODO.md:434` | See Q12-Q19; original alternatives are not separate mandates. |
| DRM-06 | `CORE_EVOLUTION_TODO.md:435` | See Q19 |
| DRM-07 | `CORE_EVOLUTION_TODO.md:436` | DEFERRED_APPROVED: retain lab/workbench-api; do not merge/delete. |
| DRM-08 | `CORE_EVOLUTION_TODO.md:437` | See E4-01 |
| DRM-09 | `CORE_EVOLUTION_TODO.md:438` | See E1 |
| DRM-10 | `CORE_EVOLUTION_TODO.md:439` | DECISION_MISSING: original D text not located; ADR-0025 controls implementation |
| DRM-11 | `CORE_EVOLUTION_TODO.md:440` | See E2-04 |
| DRM-12 | `CORE_EVOLUTION_TODO.md:441` | See E5-O07 |
| DRM-13 | `CORE_EVOLUTION_TODO.md:442` | DECISION_MISSING: no authenticated Carbon challenge or FI source identified |
| SR-N1 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:207` | See SR-04 |
| SR-N2 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:208` | See G-07 |
| SR-N3 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:209` | See E4-06 |
| SR-N4 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:210` | See E2-03 |
| SR-N5 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:211` | See SR-N5 |
| SR-N6 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:212` | See SR-N6 |
| EV-01 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:359` | See E1 |
| EV-02 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:360` | See E1 |
| EV-03 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:361` | DEFERRED_APPROVED: DRM-07 |
| EV-04 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:362` | DEFERRED_APPROVED: G-DEFER |
| EV-05 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:363` | See E8-09; original alternatives are not separate mandates. |
| EV-06 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:369` | See E8-02; original alternatives are not separate mandates. |
| EV-07 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:370` | See E8-04; original alternatives are not separate mandates. |
| EV-08 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:371` | See E8-05; original alternatives are not separate mandates. |
| EV-09 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:372` | See E8-06; original alternatives are not separate mandates. |
| EV-10 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:373` | See E4-01 |
| EV-11 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:374` | OBSOLETE: C-06 freezes .agents |
| EV-12 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:380` | See E2-02 |
| EV-13 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:381` | See E2-01 |
| EV-14 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:382` | See E4-01 |
| EV-15 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:383` | See E4-01 |
| EV-20 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:384` | OBSOLETE: transient suffix rejected by DRM-04 |
| EV-21 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:385` | OBSOLETE: transient delta rejected by DRM-03; stable baseline remains |
| EV-22 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:386` | See E4-08 |
| EV-23 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:387` | See E4-05 |
| EV-16 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:393` | See E3-01 |
| EV-17 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:394` | See E3-02 |
| EV-18 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:395` | See E3-05 |
| EV-19 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:396` | See E3-04 |
| EV-24 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:402` | OBSOLETE: independent Outbox/Inbox rejected by DRM-01 |
| EV-25 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:403` | See SR-03-PARENT |
| EV-26 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:404` | See SR-02 |
| EV-27 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:405` | See SR-03-BUDGET |
| EV-28 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:411` | See Q19 |
| EV-29 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:412` | Release notes are outside this implementation; Q19 is not release authorization. |
| V-01 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:635` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-02 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:636` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-03 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:637` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-04 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:638` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-05 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:639` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-06 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:640` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-07 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:641` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-08 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:642` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-09 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:643` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-10 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:644` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-11 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:645` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-12 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:646` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-13 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:647` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-14 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:648` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-15 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:649` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-16 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:650` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-17 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:651` | SR-06 test specification; NOT_RUN as a unified scenario |
| V-18 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:652` | SR-06 test specification; NOT_RUN as a unified scenario |
| EVO-01 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:662` | See E8-02 |
| EVO-02 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:663` | See E8-03 |
| EVO-03 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:664` | See E8-04 |
| EVO-04 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:665` | See E3-01 |
| EVO-05 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:666` | See E3-02 |
| EVO-06 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:667` | See SR-03-BUDGET |
| EVO-07 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:668` | See E4-01 |
| EVO-08 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:669` | See E2-05 |
| EVO-09 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:670` | See E2-01 |
| EVO-10 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:671` | See E2-02 |
| EVO-11 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:672` | See E2-03 |
| EVO-12 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:673` | See E4-05 |
| EVO-13 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:674` | See E3-04 / E8-14; original alternatives are not separate mandates. |
| EVO-14 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:675` | See E1 |
| EVO-15 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:676` | DEFERRED_APPROVED: DRM-07 |
| EVO-16 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:677` | See E4-01 |
| EVO-17 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:678` | See E8-06 |
| EVO-18 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:679` | See E8-07 |
| EVO-19 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:680` | See E8-08 |
| EVO-20 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:681` | DEFERRED_APPROVED: Desktop excluded |
| EVO-21 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:682` | DECISION_FROZEN: retain user changes |
| EVO-22 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:683` | See E8-09 |
| EVO-23 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:684` | See E3-05 |
| EVO-24 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:685` | Research source version hygiene, not a runtime decision. |
| EVO-25 | `OPUS_CORE_EVOLUTION_MASTER_PLAN.md:686` | OBSOLETE: timestamp misattribution corrected in original research. |
| G-01 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:179` | See SR-02 |
| G-02 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:180` | See SR-01c |
| G-03 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:181` | See SR-02-SPAWN |
| G-04 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:182` | See SR-03-PARENT |
| G-05 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:183` | See G-05 |
| G-06 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:184` | See SR-03-BUDGET |
| G-07 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:185` | See G-07 |
| G-08 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:186` | See SR-04 |
| G-09 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:187` | See E4-06 |
| G-10 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:188` | See E2-05 |
| G-11 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:189` | See SR-03-RECOVER |
| G-12 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:190` | See SR-01a |
| G-13 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:191` | See E2-04 |
| R-01 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:638` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-02 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:639` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-03 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:640` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-04 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:641` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-05 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:642` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-06 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:643` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-07 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:644` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-08 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:645` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-09 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:646` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-10 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:647` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-11 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:648` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-12 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:649` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-13 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:650` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-14 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:651` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-15 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:652` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-16 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:653` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-17 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:654` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-18 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:655` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-19 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:656` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-20 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:657` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-21 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:658` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-22 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:659` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-23 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:660` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-24 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:661` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-25 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:662` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-26 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:663` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-27 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:664` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-28 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:665` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-29 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:666` | SR-06 test specification; NOT_RUN as a unified scenario |
| R-30 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:667` | SR-06 test specification; NOT_RUN as a unified scenario |
| OSR-01 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:557` | See G-07 |
| OSR-02 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:558` | See SR-03-ACTIONS |
| OSR-03 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:559` | See SR-00 |
| OSR-04 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:560` | See SR-03-INSPECT |
| OSR-05 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:561` | See SR-02-SPAWN |
| OSR-06 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:562` | See SR-03-PARENT |
| OSR-07 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:563` | See SR-03-PARENT |
| OSR-08 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:564` | See SR-03-PARENT |
| OSR-09 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:565` | See SR-02 |
| OSR-10 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:566` | See SR-02 |
| OSR-11 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:567` | See SR-03-BUDGET |
| OSR-12 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:568` | See SR-03-PARENT |
| OSR-13 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:569` | See SR-03-RECOVER |
| OSR-14 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:570` | See E2-05 |
| OSR-15 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:571` | See SR-01c |
| OSR-16 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:572` | See SR-05 |
| OSR-17 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:573` | See SR-03-INSPECT |
| OSR-18 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:574` | See SR-03-ACTIONS |
| OSR-19 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:575` | See SR-04 |
| OSR-20 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:576` | See SR-03-INSPECT |
| H-01 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:690` | See SR-03-ACTIONS; original alternatives are not separate mandates. |
| H-02 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:691` | See SR-03-INSPECT; original alternatives are not separate mandates. |
| H-03 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:692` | See SR-03-PARENT; original alternatives are not separate mandates. |
| H-04 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:693` | See SR-04; original alternatives are not separate mandates. |
| H-05 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:694` | See SR-02; original alternatives are not separate mandates. |
| H-06 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:695` | See SR-03-BUDGET; original alternatives are not separate mandates. |
| H-07 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:696` | See E2-05; original alternatives are not separate mandates. |
| H-08 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:697` | See H-08 |
| H-09 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:698` | See SR-03-ACTIONS; original alternatives are not separate mandates. |
| H-10 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:699` | See SR-03-PARENT; original alternatives are not separate mandates. |
| H-11 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:700` | See SR-02-SPAWN |
| H-12 | `OPUS_SUBAGENT_RECOVERY_ARCHITECTURE_RESEARCH.md:701` | See SR-00 |
| FABLE-F-01 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:13` | See Q5 |
| FABLE-F-02 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:14` | See Q5 |
| FABLE-F-03 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:15` | See Q13 |
| FABLE-F-04 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:16` | See SR-01a |
| FABLE-F-05 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:17` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-06 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:18` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-07 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:19` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-08 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:20` | See Q6 |
| FABLE-F-09 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:26` | See Q17 |
| FABLE-F-10 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:27` | See Q17 |
| FABLE-F-11 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:28` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-12 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:29` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-13 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:30` | See Q17 |
| FABLE-F-14 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:31` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-15 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:37` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-16 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:38` | See Q15 |
| FABLE-F-17 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:39` | See Q15 |
| FABLE-F-18 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:40` | See Q15 |
| FABLE-F-19 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:41` | See Q16 |
| FABLE-F-20 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:42` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-21 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:43` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-22 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:44` | See Q15 |
| FABLE-F-23 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:50` | See Q18 |
| FABLE-F-24 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:51` | See Q18 |
| FABLE-F-25 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:52` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-26 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:53` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-27 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:54` | See SR-02; original alternatives are not separate mandates. |
| FABLE-F-28 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:55` | See SR-03-INSPECT |
| FABLE-F-29 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:61` | See E1 |
| FABLE-F-30 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:62` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-31 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:63` | See Q19 |
| FABLE-F-32 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:64` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-33 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:70` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-34 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:71` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-35 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:72` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-36 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:73` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-37 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:74` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-38 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:80` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-39 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:81` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-40 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:82` | See Q16 |
| FABLE-F-41 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:83` | See SR-04 |
| FABLE-F-42 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:84` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |
| FABLE-F-43 | `bench/evidence/fable-independent-architecture-challenge-20261126/LC_DESIGN_FINDINGS.md:85` | Researcher suggestion/observation, not an independent Owner mandate. Do not implement from severity alone. |

## Missing originals

- CARBON-FI-01..14: DECISION_MISSING. Locate original ordered cases; do not invent them or claim SR-06 PASS.

## Inherited findings

These dispositions belong to their named historical object, not the evolution range.

| ID | Provenance / disposition |
|---|---|
| CARBON-F01 | INDEPENDENTLY_VERIFIED on reviewed E1 baseline only (Neon §2, planner A4). |
| FIA-01 | INDEPENDENTLY_VERIFIED on reviewed E1 baseline only (Neon §2, planner A4). |
| FIA-02 | INDEPENDENTLY_VERIFIED on reviewed E1 baseline only (Neon §2, planner A4). |
| FIA-03 | INDEPENDENTLY_VERIFIED on reviewed E1 baseline only (Neon §2, planner A4). |
| FIA-04 | INDEPENDENTLY_VERIFIED on reviewed E1 baseline only (Neon §2, planner A4). |
| FIA-05 | INDEPENDENTLY_VERIFIED on reviewed E1 baseline only (Neon §2, planner A4). |
| FIA-06 | INDEPENDENTLY_VERIFIED on reviewed E1 baseline only (Neon §2, planner A4). |
| FIA-07 | INDEPENDENTLY_VERIFIED on reviewed E1 baseline only (Neon §2, planner A4). |
| FIA-08 | INDEPENDENTLY_VERIFIED on reviewed E1 baseline only (Neon §2, planner A4). |
| original:F-01 | Reuse original independent re-verification at its original tree. |
| original:F-02 | Reuse original independent re-verification at its original tree. |
| original:F-03 | Reuse original independent re-verification at its original tree. |
| original:F-04 | Reuse original independent re-verification at its original tree. |
| original:F-05 | Reuse original independent re-verification at its original tree. |
| O-01 | Preserve historical non-blocking behavior and disposition; no new feature or measured model-performance claim. |
| O-02 | Preserve historical non-blocking behavior and disposition; no new feature or measured model-performance claim. |
| O-03 | Preserve historical non-blocking behavior and disposition; no new feature or measured model-performance claim. |
| O-04 | Active jobs block a final interactive answer as well as a task answer; both tested. |
| O-05 | Generic child prompts do not assume LSP or note_write. |
| O-06 | Preserve historical non-blocking behavior and disposition; no new feature or measured model-performance claim. |
| O-07 | No change to historical transcript. Note deletion/privacy product semantics require a separate decision. |
| O-08 | Preserve historical non-blocking behavior and disposition; no new feature or measured model-performance claim. |
| O-09 | Preserve historical non-blocking behavior and disposition; no new feature or measured model-performance claim. |
| O-10 | Actual resumed request includes prior unknown job; no execution or terminal-row change. Partial multi-file publication remains documented. |
| O-11 | Three budget assertions identify the actual local refusal; equivalent warning-placement variant is not a separate bug. |
| O-12 | Coverage limits inherited as recorded; uncontracted child resumes refused. No claim that all listed paths were exercised. |
| O-13 | Unprobed paths are not established defects in this diff; retain E3 review trigger. |
| O-14 | Desktop pin/build is out of scope. |
| V2-INPUT-01 | INDEPENDENTLY_VERIFIED on reviewed E1 baseline only (Neon §2, planner A4). |
| LT-G1 | INDEPENDENTLY_VERIFIED on reviewed E1 baseline only (Neon §2, planner A4). |
| LT-G4 | INDEPENDENTLY_VERIFIED on reviewed E1 baseline only (Neon §2, planner A4). |
| LT-G2 | INDEPENDENTLY_VERIFIED on reviewed E1 baseline only (Neon §2, planner A4). |
| LT-G3 | INDEPENDENTLY_VERIFIED on reviewed E1 baseline only (Neon §2, planner A4). |
| CC-1 | Intersect immutable executed ceiling with durable state; preview follows admitted tools |
| CC-2 | Check revocation/deletion; approved deferred first start may use inactive parent. Refuse previously delegated child without original limits before preparation. |
| CS-1 | Record request ID, mode, flags, visible prefix and tool digests. Preview remains canonical, old/no steps return nil. |
| CS-2 | Use window.Build on substituted State; accept only identical retained group boundaries |
| EVO-12 | Use actual included specs and report eligible missing catalogs separately |
| G-12 | Use existing Unix crash guard, do not replay; cancel orphan queue and retain unknown running outcome. No blind signaling of legacy groups. |
| HUMAN-GATE | Exact independent repair integrated; omitted equals survives serialized clone/restore. |
| CORE-REQ-02 | Inherited reviewed host read, four runtime tests and historical test-only CR02-IR-F01/F02 fix; path change only for test grouping. |
| L4-CHILD-FIXTURES | Use authenticated first-launch fixtures; attempt to widen a previously interrupted child yields ErrChildLaunchContract, no new step/request and preserves the agent pin. |
| L4-LEASE-CONTENTION | Old fixture required a nonblocking exclusive lock to win under four indefinitely cycling readers. Pin all four acquired leases; verify busy while held, deletion after release, and refusal/no side effect after deletion. |
| L4-KERNEL-GRANT-FIXTURE | Supply a real parent-child relation and an executed parent credential; retain the late fence and both grant assertions. No production change. |
| CC-3 | Child uses admitted posture for settlement; exercise through admission-regression, not a separate new settlement pipeline. |
| CC-4 | Updated ADR-0023; separate historical capabilities/architecture document refresh remains E3. |
| CC-5 | E3 SDK-only Auto documentation, not new maintenance activation. |
| CS-3 | ADR-0024 explicitly requires receiptBoundaryOrigin classification for new runtime origins; no new origin. |
| CS-4 | ADR approval reserved for Owner; no implied ratification from tests. |
| CS-5 | Stable prefix retained; durable notices and any ContextEpoch deferred to E4/E7. |
| EVO-01 | Original CI logs: inherited T6-3 repair and LT-G2 fixture; fresh hosted status separate. |
| EVO-02 | Bounded 30m per package in CI and release script, not an explanation for historic failures. |
| EVO-03 | Retain original roadmap destination, outside focused Phase A implementation. |
| EVO-04 | See CC-1. |
| EVO-05 | See CC-2; E7 handles full restoration. |
| EVO-06 | Prevent fresh budget on execution-child resume by refusal; persistence itself remains E7. |
| EVO-07 | Generic instructions and child authority; logs/prompt-{red,green}.stdout |
| EVO-08 | Retain original roadmap destination, outside focused Phase A implementation. |
| EVO-09 | See CS-1. |
| EVO-10 | See CS-2. |
| EVO-11 | See CS-3. |
| EVO-13 | See CC-4; supporting docs still E3/E8. |
| EVO-14 | See V2-INPUT-01; only another reviewer can issue acceptance. |
| EVO-15 | Retain original roadmap destination, outside focused Phase A implementation. |
| EVO-16 | Only generic b8ce9f2 rules incorporated; no TB2 cherry-pick. |
| EVO-17 | Retain original roadmap destination, outside focused Phase A implementation. |
| EVO-18 | Retain original roadmap destination, outside focused Phase A implementation. |
| EVO-19 | Retain original roadmap destination, outside focused Phase A implementation. |
| EVO-20 | Retain original roadmap destination, outside focused Phase A implementation. |
| EVO-21 | User's AGENTS.md is not part of this branch. |
| EVO-22 | Retain original roadmap destination, outside focused Phase A implementation. |
| EVO-23 | Retain original roadmap destination, outside focused Phase A implementation. |
| EVO-24 | Future research version pinning; no new architecture survey. |
| EVO-25 | Archived hosted logs contradict a timeout attribution. |
| G-01 | Prevent uncontracted delegated resume; immutable full launch contract in E6/E7. |
| G-02 | Persisted child marker and prior parent credential guard missing/deleted relation; authenticated integration tests. |
| G-03 | E6/E7 architecture; not implemented, not a claim of complete recovery. |
| G-04 | E6/E7 architecture; not implemented, not a claim of complete recovery. |
| G-05 | E6/E7 architecture; not implemented, not a claim of complete recovery. |
| G-06 | Uncontracted delegated child cannot regain a new full budget; persistent resume budgets remain E7. |
| G-07 | E6/E7 architecture; not implemented, not a claim of complete recovery. |
| G-08 | E6/E7 architecture; not implemented, not a claim of complete recovery. |
| G-09 | E6/E7 architecture; not implemented, not a claim of complete recovery. |
| G-10 | E6/E7 architecture; not implemented, not a claim of complete recovery. |
| G-11 | E6/E7 architecture; not implemented, not a claim of complete recovery. |
| G-13 | T6 classification inherited from 316e99b; approval of ADR-0024 still reserved for Owner. |
| Fable:F-01 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-02 | See G-12; bounded owner-death correction only. Unified lifecycle and timeout governance remain deferred. |
| Fable:F-03 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-04 | See G-12; bounded owner-death correction only. Unified lifecycle and timeout governance remain deferred. |
| Fable:F-05 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-06 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-07 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-08 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-09 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-10 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-11 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-12 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-13 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-14 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-15 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-16 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-17 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-18 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-19 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-20 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-21 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-22 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-23 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-24 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-25 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-26 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-27 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-28 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-29 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-30 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-31 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-32 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-33 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-34 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-35 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-36 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-37 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-38 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-39 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-40 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-41 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-42 | Keep original recommendation as roadmap input; no implementation claim. |
| Fable:F-43 | Keep original recommendation as roadmap input; no implementation claim. |
| CR02-IR-F01 | Historical reviewer-owned test fix inherited as exact blobs; original independent report unmodified. |
| CR02-IR-F02 | Historical reviewer-owned test fix inherited as exact blobs; original independent report unmodified. |
| REC-01 | Keep prior accepted implementation/decision; no new measurement of model performance or independent signoff on this SHA. |
| REC-02 | Keep prior accepted implementation/decision; no new measurement of model performance or independent signoff on this SHA. |
| REC-03 | Keep prior accepted implementation/decision; no new measurement of model performance or independent signoff on this SHA. |
| REC-04 | Keep prior accepted implementation/decision; no new measurement of model performance or independent signoff on this SHA. |
| REC-05 | Keep prior accepted implementation/decision; no new measurement of model performance or independent signoff on this SHA. |
| REC-06 | Keep prior accepted implementation/decision; no new measurement of model performance or independent signoff on this SHA. |
| REC-07 | Keep prior accepted implementation/decision; no new measurement of model performance or independent signoff on this SHA. |
| REC-08 | Keep prior accepted implementation/decision; no new measurement of model performance or independent signoff on this SHA. |
| CF-01 | Keep prior accepted implementation/decision; no new measurement of model performance or independent signoff on this SHA. |
| CF-02 | Keep prior accepted implementation/decision; no new measurement of model performance or independent signoff on this SHA. |
| CF-03 | Keep prior accepted implementation/decision; no new measurement of model performance or independent signoff on this SHA. |
| CF-04 | Keep prior accepted implementation/decision; no new measurement of model performance or independent signoff on this SHA. |
| CF-05 | Preserve accepted rejection of hysteretic clipping; retain the existing protected-evidence policy. |
| CF-06 | Keep prior accepted implementation/decision; no new measurement of model performance or independent signoff on this SHA. |
| NEON-E1-001 | VERIFIED on the E1 revision: No regression on original Problem A/B; independent JC-M1 KILLED (3.0s) and JC-M3 KILLED (2.3s); jobs_race PASS (36 top-level, 0 fail). |
| NEON-E1-002 | VERIFIED on the E1 revision: Manager.Close and Engine.Close use sync.Once, drain admissions and workers, check remaining active rows, join cancelQueued/finish/cleanup/LSP/MCP errors. Independent R2 Probe 5 PASS and two-OS-process TestE1EngineProcess/close_failure PASS under -race. |
| NEON-E1-003 | VERIFIED on the E1 revision: cancelJobs requests all eligible siblings, waits concurrently under shared deadline, counts only confirmed JobCancelled && requested, removes 500-row cap via scoped JobFilter.AllActive. Independent R2 Probes 6A & 6B PASS (moved=1, sibling dead at return), TestE1CancelAllQueuedBeyondListLimit (501) and two-OS-process TestE1EngineProcess/partial_cancel PASS under -race. |
| NEON-E1-004 | VERIFIED on the E1 revision: Wait polls all watched rows on cancelPollInterval; execute and finish defer m.wake(job); waitLocalCleanup joins rj.settled. Independent R2 Probes 3A (woke in 13.39ms) and 3B (woke in 248.61ms) PASS under -race. |
| NEON-E1-005 | VERIFIED on the E1 revision: JobChange.ExpectedRunnerID guards owner updates; waitCommand and PID CAS/error paths reap old live handles without overwriting external terminal, deleted, or new-owner rows. Independent R2 Probes 4A/4B/4C PASS and TestE1OwnerReapsOnLossOfAuthority (7/7 subtests) PASS under -race. |
| NEON-E1-006 | VERIFIED on the E1 revision: Per-job rj.startMu linearizes admission read, launch, and cmd publication with stopLocked; cancelRunning persists RequestJobCancel first and uses TryLock. Independent R2 Probes 10A (pid=0) & 10B (groupGone=true) PASS, TestE1ProcessAdmissionOrdering/{before,after} PASS under -race. |
| NEON-E1-007 | VERIFIED on the E1 revision: Real two-OS-process tests added in runtime/e1_job_process_unix_test.go (6/6 subtests PASS under -race) and internal/jobs/e1_admission_process_unix_test.go (2/2 PASS under -race); safe isolated decoy pipe verified; jobs_test.go sleep replaced with barrier; independent mutant JC-M8 KILLED in 6.7s (0.97s test failure on verified decoy pipe). |
| NEON-E1-008 | VERIFIED on the E1 revision: 133/133 SHA256SUMS OK; 22/22 frozen receipts verified against exact tree a6e59c2d5c9e38a5c84ee71492131d809a963245 and patch 976fb98e... with LCX_REAL_MODEL=unset; independent isolated build/vet ./..., 6 cross-compiles (Windows/Linux), and affected -race suites all exit 0. Final committed macOS full normal/race and hosted CI remain pending post-commit per process. |
