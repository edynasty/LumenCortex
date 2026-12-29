package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// TestExperienceA2ChecksOverflowDoesNotBlockValidationOrReplay proves that >8 eval_results
// on an origin session with <=8 eligible action steps only marks checks truncation and does
// not poison step truncation, validation, or exact replay.
func TestExperienceA2ChecksOverflowDoesNotBlockValidationOrReplay(t *testing.T) {
	ctx := context.Background()
	f := newCognitionFixture(t, true)
	expInstallChecks(t, f)

	origin := expNewSession(t, f, "origin with more than 8 eval checks")
	result, err := f.engine.runAgentWith(ctx, origin, &cognitionProvider{respond: func(step int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if step == 0 {
			return cogCall("write_file", `{"path":"build/reused","content":"ready"}`), nil
		}
		return cogFinal("marker written"), nil
	}}, AgentOptions{MaxSteps: 4, Policy: "workspace"})
	if err != nil || result.Status != "completed" {
		t.Fatalf("origin run: %+v %v", result, err)
	}

	// Produce 9 (> MaxExperienceChecks = 8) eval_results on the origin session.
	specs, _, _, err := f.engine.approvedChecks(ctx)
	if err != nil {
		t.Fatalf("approvedChecks: %v", err)
	}
	for i := 0; i < knowledge.MaxExperienceChecks+1; i++ {
		if _, err := f.engine.decideForCognition(ctx, origin, specs, []string{"reused"}, maintenanceVerifyBudget); err != nil {
			t.Fatalf("decideForCognition %d: %v", i, err)
		}
	}

	extracted := expExtract(t, f, origin, expProposal("checks overflow procedure"))
	if len(extracted.Experience.Origin.Trace.Steps) != 1 {
		t.Fatalf("expected 1 observed step, got %d", len(extracted.Experience.Origin.Trace.Steps))
	}
	if len(extracted.Experience.Origin.Trace.Checks) != knowledge.MaxExperienceChecks {
		t.Fatalf("expected %d bounded trace checks, got %d", knowledge.MaxExperienceChecks, len(extracted.Experience.Origin.Trace.Checks))
	}

	validated, err := f.engine.ValidateExperience(ctx, origin, extracted.ID, extracted.Version)
	if err != nil {
		t.Fatalf("ValidateExperience: %v", err)
	}
	if validated.Experience.State != knowledge.ExperienceValidated {
		t.Fatalf("checks overflow blocked validation: state=%q reason=%q", validated.Experience.State, validated.Experience.Validation.Reason)
	}

	// Consumer must be able to adopt and exact-replay the 1-step procedure cleanly.
	if err := os.Remove(filepath.Join(f.root, "build/reused")); err != nil {
		t.Fatal(err)
	}
	consumer := expNewSession(t, f, "consumer replays checks-overflow origin")
	adopted, err := f.engine.AdoptExperience(ctx, consumer, validated.ID, validated.Version)
	if err != nil {
		t.Fatalf("AdoptExperience: %v", err)
	}
	actions := []experienceAction{{Tool: "write_file", Arguments: map[string]any{"path": "build/reused", "content": "ready"}}}
	res, err := f.engine.runAgentWith(ctx, consumer, completionApplyProvider(t, validated, adopted.ID, actions), AgentOptions{MaxSteps: 4, Policy: "workspace"})
	if err != nil || res.Status != "completed" {
		t.Fatalf("consumer run: %+v %v", res, err)
	}
	receipt, err := f.engine.store.ExperienceApplication(ctx, consumer, adopted.ID)
	if err != nil {
		t.Fatalf("ExperienceApplication: %v", err)
	}
	if !receipt.Executed() || !receipt.Reproduced(validated.Experience.Origin.Trace.Steps) {
		t.Fatalf("expected executed and reproduced application, got %+v", receipt)
	}
	read, err := f.engine.ReadExperience(ctx, consumer, validated.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if fb := read.Experience.Uses[0].Feedback; fb == nil || fb.Outcome != "success" || !fb.Used {
		t.Fatalf("expected success feedback, got %+v", fb)
	}
}

// TestExperienceA2IneligibleActionRejectedBeforePartialExecution proves that an ineligible
// action anywhere in a multi-step sequence is rejected at the eligibility gate BEFORE step 0
// executes — preventing partial workspace mutation and preventing application admission.
func TestExperienceA2IneligibleActionRejectedBeforePartialExecution(t *testing.T) {
	t.Run("background_bash_after_write_no_partial_mutation", func(t *testing.T) {
		ctx := context.Background()
		f := newCognitionFixture(t, true)
		expInstallChecks(t, f)
		writeFile(t, filepath.Join(f.root, "build/reused"), "ready")

		bgArgs := map[string]any{"command": "printf observed", "mode": "background"}
		origin := expNewSession(t, f, "origin with write then background bash")
		p := &cognitionProvider{respond: func(step int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			switch step {
			case 0:
				return cogStep("prepare", "write_file", `{"path":"build/step0_bg.txt","content":"mutated"}`), nil
			case 1:
				raw, _ := json.Marshal(bgArgs)
				return cogCall("bash", string(raw)), nil
			case 2:
				var job struct {
					ID string `json:"jobId"`
				}
				if err := json.Unmarshal([]byte(cogToolResult(t, req)), &job); err != nil || job.ID == "" {
					return protocol.ProviderResponse{}, fmt.Errorf("origin job: %+v %v", job, err)
				}
				if _, done, err := f.engine.jobs.Wait(ctx, []string{job.ID}, 10*time.Second); err != nil || !done {
					return protocol.ProviderResponse{}, fmt.Errorf("origin job not settled: done=%v %v", done, err)
				}
				return cogFinal("done"), nil
			default:
				return cogFinal("done"), nil
			}
		}}
		if res, err := f.engine.runAgentWith(ctx, origin, p, AgentOptions{MaxSteps: 5, Policy: "full"}); err != nil || res.Status != "completed" {
			t.Fatalf("origin run: %+v %v", res, err)
		}
		n := expValidate(t, f, origin, expExtract(t, f, origin, expProposal("write then background bash")))
		if err := os.Remove(filepath.Join(f.root, "build/step0_bg.txt")); err != nil {
			t.Fatal(err)
		}

		consumer := expNewSession(t, f, "consumer attempts write then background bash")
		adopted, err := f.engine.AdoptExperience(ctx, consumer, n.ID, n.Version)
		if err != nil {
			t.Fatalf("AdoptExperience: %v", err)
		}
		actions := []experienceAction{
			{Tool: "write_file", Arguments: map[string]any{"path": "build/step0_bg.txt", "content": "mutated"}},
			{Tool: "bash", Arguments: bgArgs},
		}
		_, _ = f.engine.runAgentWith(ctx, consumer, completionApplyProvider(t, n, adopted.ID, actions), AgentOptions{MaxSteps: 3, Policy: "full"})

		if _, err := os.Stat(filepath.Join(f.root, "build/step0_bg.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("partial execution occurred: step 0 write_file mutated build/step0_bg.txt before ineligible step 1 was rejected (stat err=%v)", err)
		}
		if receipt, err := f.engine.store.ExperienceApplication(ctx, consumer, adopted.ID); !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("expected no admitted application receipt before eligibility check, got receipt=%+v err=%v", receipt, err)
		}
	})

	t.Run("edit_go_after_write_no_partial_mutation", func(t *testing.T) {
		ctx := context.Background()
		f := newCognitionFixture(t, true)
		expInstallChecks(t, f)
		writeFile(t, filepath.Join(f.root, "build/reused"), "ready")
		goSrc := "package demo\n\nfunc Add(a, b int) int {\n\treturn a - b\n}\n"
		writeFile(t, filepath.Join(f.root, "demo.go"), goSrc)

		editGoArgs := map[string]any{
			"path": "demo.go",
			"ops":  []any{map[string]any{"op": "replace_body", "symbol": "demo.Add", "text": "{\n\treturn a + b\n}"}},
		}
		origin := expNewSession(t, f, "origin with write then edit_go")
		p := &cognitionProvider{respond: func(step int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			switch step {
			case 0:
				return cogStep("prepare", "write_file", `{"path":"build/step0_editgo.txt","content":"mutated"}`), nil
			case 1:
				raw, _ := json.Marshal(editGoArgs)
				return cogCall("edit_go", string(raw)), nil
			default:
				return cogFinal("done"), nil
			}
		}}
		if res, err := f.engine.runAgentWith(ctx, origin, p, AgentOptions{MaxSteps: 4, Policy: "workspace"}); err != nil || res.Status != "completed" {
			t.Fatalf("origin run: %+v %v", res, err)
		}
		n := expValidate(t, f, origin, expExtract(t, f, origin, expProposal("write then edit_go")))
		if err := os.Remove(filepath.Join(f.root, "build/step0_editgo.txt")); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(f.root, "demo.go"), goSrc)

		consumer := expNewSession(t, f, "consumer attempts write then edit_go")
		adopted, err := f.engine.AdoptExperience(ctx, consumer, n.ID, n.Version)
		if err != nil {
			t.Fatalf("AdoptExperience: %v", err)
		}
		actions := []experienceAction{
			{Tool: "write_file", Arguments: map[string]any{"path": "build/step0_editgo.txt", "content": "mutated"}},
			{Tool: "edit_go", Arguments: editGoArgs},
		}
		_, _ = f.engine.runAgentWith(ctx, consumer, completionApplyProvider(t, n, adopted.ID, actions), AgentOptions{MaxSteps: 3, Policy: "workspace"})

		if _, err := os.Stat(filepath.Join(f.root, "build/step0_editgo.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("partial execution occurred: step 0 write_file mutated build/step0_editgo.txt before ineligible edit_go was rejected (stat err=%v)", err)
		}
		if receipt, err := f.engine.store.ExperienceApplication(ctx, consumer, adopted.ID); !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("expected no admitted application receipt for ineligible edit_go trace, got receipt=%+v err=%v", receipt, err)
		}
	})

	t.Run("policy_disallowed_bash_after_write_no_partial_mutation", func(t *testing.T) {
		ctx := context.Background()
		f := newCognitionFixture(t, true)
		expInstallChecks(t, f)
		writeFile(t, filepath.Join(f.root, "build/reused"), "ready")

		bashArgs := map[string]any{"command": "printf ok"}
		origin := expNewSession(t, f, "origin with write then foreground bash")
		p := &cognitionProvider{respond: func(step int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			switch step {
			case 0:
				return cogStep("prepare", "write_file", `{"path":"build/step0_pol.txt","content":"mutated"}`), nil
			case 1:
				raw, _ := json.Marshal(bashArgs)
				return cogCall("bash", string(raw)), nil
			default:
				return cogFinal("done"), nil
			}
		}}
		if res, err := f.engine.runAgentWith(ctx, origin, p, AgentOptions{MaxSteps: 4, Policy: "full"}); err != nil || res.Status != "completed" {
			t.Fatalf("origin run: %+v %v", res, err)
		}
		n := expValidate(t, f, origin, expExtract(t, f, origin, expProposal("write then bash")))
		if err := os.Remove(filepath.Join(f.root, "build/step0_pol.txt")); err != nil {
			t.Fatal(err)
		}

		// Consumer runs under workspace policy (bash not permitted in working set).
		consumer := expNewSession(t, f, "consumer under workspace policy")
		adopted, err := f.engine.AdoptExperience(ctx, consumer, n.ID, n.Version)
		if err != nil {
			t.Fatalf("AdoptExperience: %v", err)
		}
		actions := []experienceAction{
			{Tool: "write_file", Arguments: map[string]any{"path": "build/step0_pol.txt", "content": "mutated"}},
			{Tool: "bash", Arguments: bashArgs},
		}
		_, _ = f.engine.runAgentWith(ctx, consumer, completionApplyProvider(t, n, adopted.ID, actions), AgentOptions{MaxSteps: 3, Policy: "workspace"})

		if _, err := os.Stat(filepath.Join(f.root, "build/step0_pol.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("partial execution occurred: step 0 write_file mutated build/step0_pol.txt before policy-disallowed bash was rejected (stat err=%v)", err)
		}
		if receipt, err := f.engine.store.ExperienceApplication(ctx, consumer, adopted.ID); !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("expected no admitted application receipt when step 1 is outside working set, got receipt=%+v err=%v", receipt, err)
		}
	})
}

// TestExperienceA2NineToSixteenStepsObservationOnlyAndSeventeenTruncated verifies:
//   - 9 and 16 observed steps are preserved verbatim (StepsTruncated=false), validate cleanly,
//     are classified as observation_only in recall & adoption, and are rejected at apply_experience
//     before admission or partial execution (whether 9 actions or truncated 8 actions are supplied).
//   - 17 observed steps cap at 16 with StepsTruncated=true, ChecksTruncated=false, Truncated=false,
//     and cannot validate or replay.
func TestExperienceA2NineToSixteenStepsObservationOnlyAndSeventeenTruncated(t *testing.T) {
	for _, stepCount := range []int{9, 16, 17} {
		t.Run(fmt.Sprintf("steps_%d", stepCount), func(t *testing.T) {
			ctx := context.Background()
			f := newCognitionFixture(t, true)
			expInstallChecks(t, f)

			origin := expNewSession(t, f, fmt.Sprintf("origin with %d steps", stepCount))
			p := &cognitionProvider{respond: func(step int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if step < stepCount-1 {
					return cogStep(fmt.Sprintf("read-%d", step), "read_file", `{"path":"config.env"}`), nil
				}
				if step == stepCount-1 {
					return cogCall("write_file", `{"path":"build/reused","content":"ready"}`), nil
				}
				return cogFinal("done"), nil
			}}
			if res, err := f.engine.runAgentWith(ctx, origin, p, AgentOptions{MaxSteps: stepCount + 3, Policy: "workspace"}); err != nil || res.Status != "completed" {
				t.Fatalf("origin run: %+v %v", res, err)
			}

			extracted := expExtract(t, f, origin, expProposal(fmt.Sprintf("procedure %d steps", stepCount)))
			trace := extracted.Experience.Origin.Trace

			if stepCount == 17 {
				if len(trace.Steps) != knowledge.MaxExperienceSteps {
					t.Fatalf("17-step trace kept %d steps, want %d", len(trace.Steps), knowledge.MaxExperienceSteps)
				}
				if !trace.StepsTruncated || trace.ChecksTruncated || trace.Truncated || !trace.HasTruncatedSteps() {
					t.Fatalf("17-step trace flags unexpected: %+v", trace)
				}
				validated, err := f.engine.ValidateExperience(ctx, origin, extracted.ID, extracted.Version)
				if err != nil {
					t.Fatal(err)
				}
				if validated.Experience.State != knowledge.ExperienceNeedsEvidence || validated.Experience.Validation.Reason != "unconfirmed_origin_actions" {
					t.Fatalf("17-step truncated experience state=%q reason=%q, want needs_evidence/unconfirmed_origin_actions", validated.Experience.State, validated.Experience.Validation.Reason)
				}
				return
			}

			// 9 and 16 observed steps must be preserved without step truncation.
			if len(trace.Steps) != stepCount {
				t.Fatalf("expected %d observed steps preserved, got %d", stepCount, len(trace.Steps))
			}
			if trace.StepsTruncated || trace.Truncated || trace.HasTruncatedSteps() {
				t.Fatalf("unexpected truncation flags for %d steps: %+v", stepCount, trace)
			}
			validated := expValidate(t, f, origin, extracted)

			consumer := expNewSession(t, f, fmt.Sprintf("consumer observes %d-step experience", stepCount))
			matches, err := f.engine.RecallExperiences(ctx, consumer, fmt.Sprintf("procedure %d steps", stepCount), 5)
			if err != nil || len(matches) != 1 {
				t.Fatalf("RecallExperiences: matches=%+v err=%v", matches, err)
			}
			if matches[0].ExecutionEligibility != knowledge.ExperienceEligibilityObservationOnly || matches[0].ExecutionEligibilityReason != "exceeds_exact_replay_limit" {
				t.Fatalf("recall eligibility = (%q, %q), want (observation_only, exceeds_exact_replay_limit)", matches[0].ExecutionEligibility, matches[0].ExecutionEligibilityReason)
			}

			adopted, err := f.engine.AdoptExperience(ctx, consumer, validated.ID, validated.Version)
			if err != nil {
				t.Fatalf("AdoptExperience: %v", err)
			}
			if adopted.ExecutionEligibility != knowledge.ExperienceEligibilityObservationOnly || adopted.ExecutionEligibilityReason != "exceeds_exact_replay_limit" {
				t.Fatalf("adoption eligibility = (%q, %q), want (observation_only, exceeds_exact_replay_limit)", adopted.ExecutionEligibility, adopted.ExecutionEligibilityReason)
			}

			// Remove build/reused and verify neither a 9-action nor a truncated 8-action apply_experience executes anything.
			if err := os.Remove(filepath.Join(f.root, "build/reused")); err != nil {
				t.Fatal(err)
			}
			eightActions := make([]experienceAction, knowledge.MaxExperienceReplaySteps)
			for i := 0; i < knowledge.MaxExperienceReplaySteps-1; i++ {
				eightActions[i] = experienceAction{Tool: "read_file", Arguments: map[string]any{"path": "config.env"}}
			}
			eightActions[knowledge.MaxExperienceReplaySteps-1] = experienceAction{Tool: "write_file", Arguments: map[string]any{"path": "build/reused", "content": "ready"}}

			_, _ = f.engine.runAgentWith(ctx, consumer, completionApplyProvider(t, validated, adopted.ID, eightActions), AgentOptions{MaxSteps: 3, Policy: "workspace"})
			if _, err := os.Stat(filepath.Join(f.root, "build/reused")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("observation_only %d-step experience mutated workspace during refused apply_experience: %v", stepCount, err)
			}
			if receipt, err := f.engine.store.ExperienceApplication(ctx, consumer, adopted.ID); !errors.Is(err, session.ErrNotFound) {
				t.Fatalf("observation_only %d-step experience admitted application receipt: %+v err=%v", stepCount, receipt, err)
			}
		})
	}
}

// TestExperienceA2LegacyTruncatedReadConservativelyAndUnknownToolRejected proves:
//  1. Legacy JSON with "truncated": true (no split fields) stored in SQLite is read conservatively
//     as HasTruncatedSteps()=true and cannot validate or replay.
//  2. An unknown tool at step 1 after a mutating write_file at step 0 is rejected before step 0 runs.
func TestExperienceA2LegacyTruncatedReadConservativelyAndUnknownToolRejected(t *testing.T) {
	t.Run("legacy_truncated_true_in_db_read_conservatively", func(t *testing.T) {
		ctx := context.Background()
		f := newCognitionFixture(t, true)
		expInstallChecks(t, f)

		origin := expNewSession(t, f, "origin rewritten to legacy truncated=true")
		if res, err := f.engine.runAgentWith(ctx, origin, &cognitionProvider{respond: func(step int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			if step == 0 {
				return cogCall("write_file", `{"path":"build/reused","content":"ready"}`), nil
			}
			return cogFinal("done"), nil
		}}, AgentOptions{MaxSteps: 4, Policy: "workspace"}); err != nil || res.Status != "completed" {
			t.Fatalf("origin run: %+v %v", res, err)
		}
		extracted := expExtract(t, f, origin, expProposal("legacy truncated compatibility"))

		// Simulate a legacy format-31 persisted node: truncated=true and no stepsTruncated/checksTruncated keys.
		db, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(f.engine.store.Path())+"?_busy_timeout=5000")
		if err != nil {
			t.Fatalf("open sqlite3: %v", err)
		}
		defer db.Close()
		if _, err := db.ExecContext(ctx, `UPDATE cognition_nodes SET json = json_remove(json_set(json, '$.experience.origin.trace.truncated', json('true')), '$.experience.origin.trace.stepsTruncated', '$.experience.origin.trace.checksTruncated') WHERE id = ?`, extracted.ID); err != nil {
			t.Fatalf("simulate legacy node: %v", err)
		}

		loaded, err := f.engine.ReadExperience(ctx, origin, extracted.ID, 0)
		if err != nil {
			t.Fatalf("ReadExperience legacy node: %v", err)
		}
		if !loaded.Experience.Origin.Trace.Truncated || loaded.Experience.Origin.Trace.StepsTruncated || !loaded.Experience.Origin.Trace.HasTruncatedSteps() {
			t.Fatalf("legacy truncated trace not read conservatively: %+v", loaded.Experience.Origin.Trace)
		}

		validated, err := f.engine.ValidateExperience(ctx, origin, loaded.ID, loaded.Version)
		if err != nil {
			t.Fatalf("ValidateExperience legacy truncated: %v", err)
		}
		if validated.Experience.State != knowledge.ExperienceNeedsEvidence || validated.Experience.Validation.Reason != "unconfirmed_origin_actions" {
			t.Fatalf("legacy truncated=true promoted unexpectedly: state=%q reason=%q", validated.Experience.State, validated.Experience.Validation.Reason)
		}
	})

	t.Run("legacy_truncated_false_in_db_replays_cleanly", func(t *testing.T) {
		ctx := context.Background()
		f := newCognitionFixture(t, true)
		expInstallChecks(t, f)

		origin := expNewSession(t, f, "origin rewritten to legacy truncated=false")
		if res, err := f.engine.runAgentWith(ctx, origin, &cognitionProvider{respond: func(step int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			if step == 0 {
				return cogCall("write_file", `{"path":"build/reused","content":"ready"}`), nil
			}
			return cogFinal("done"), nil
		}}, AgentOptions{MaxSteps: 4, Policy: "workspace"}); err != nil || res.Status != "completed" {
			t.Fatalf("origin run: %+v %v", res, err)
		}
		validated := expValidate(t, f, origin, expExtract(t, f, origin, expProposal("legacy clean compatibility")))

		db, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(f.engine.store.Path())+"?_busy_timeout=5000")
		if err != nil {
			t.Fatalf("open sqlite3: %v", err)
		}
		defer db.Close()
		if _, err := db.ExecContext(ctx, `UPDATE cognition_nodes SET json = json_remove(json_set(json, '$.experience.origin.trace.truncated', json('false')), '$.experience.origin.trace.stepsTruncated', '$.experience.origin.trace.checksTruncated') WHERE id = ?`, validated.ID); err != nil {
			t.Fatalf("simulate legacy clean node: %v", err)
		}

		if err := os.Remove(filepath.Join(f.root, "build/reused")); err != nil {
			t.Fatal(err)
		}
		consumer := expNewSession(t, f, "consumer replays legacy truncated=false")
		matches, err := f.engine.RecallExperiences(ctx, consumer, "legacy clean compatibility", 5)
		if err != nil || len(matches) != 1 || matches[0].ExecutionEligibility != knowledge.ExperienceEligibilityExactReplay {
			t.Fatalf("legacy clean recall: matches=%+v err=%v", matches, err)
		}
		adopted, err := f.engine.AdoptExperience(ctx, consumer, validated.ID, validated.Version)
		if err != nil || adopted.ExecutionEligibility != knowledge.ExperienceEligibilityExactReplay {
			t.Fatalf("legacy clean adopt: %+v err=%v", adopted, err)
		}
		actions := []experienceAction{{Tool: "write_file", Arguments: map[string]any{"path": "build/reused", "content": "ready"}}}
		if res, err := f.engine.runAgentWith(ctx, consumer, completionApplyProvider(t, validated, adopted.ID, actions), AgentOptions{MaxSteps: 4, Policy: "workspace"}); err != nil || res.Status != "completed" {
			t.Fatalf("legacy clean replay: %+v %v", res, err)
		}
		read, err := f.engine.ReadExperience(ctx, consumer, validated.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if fb := read.Experience.Uses[0].Feedback; fb == nil || fb.Outcome != "success" || !fb.Used {
			t.Fatalf("legacy clean feedback unexpected: %+v", fb)
		}
	})

	t.Run("unknown_tool_after_write_rejected_before_step0", func(t *testing.T) {
		ctx := context.Background()
		f := newCognitionFixture(t, true)
		expInstallChecks(t, f)

		origin := expNewSession(t, f, "origin two step valid procedure")
		if res, err := f.engine.runAgentWith(ctx, origin, &cognitionProvider{respond: func(step int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			switch step {
			case 0:
				return cogStep("prepare", "write_file", `{"path":"build/step0_unk.txt","content":"mutated"}`), nil
			case 1:
				return cogCall("write_file", `{"path":"build/reused","content":"ready"}`), nil
			default:
				return cogFinal("done"), nil
			}
		}}, AgentOptions{MaxSteps: 4, Policy: "workspace"}); err != nil || res.Status != "completed" {
			t.Fatalf("origin run: %+v %v", res, err)
		}
		n := expValidate(t, f, origin, expExtract(t, f, origin, expProposal("two step write procedure")))
		if err := os.Remove(filepath.Join(f.root, "build/step0_unk.txt")); err != nil {
			t.Fatal(err)
		}

		consumer := expNewSession(t, f, "consumer passes unknown tool at step 1")
		adopted, err := f.engine.AdoptExperience(ctx, consumer, n.ID, n.Version)
		if err != nil {
			t.Fatal(err)
		}
		if adopted.ExecutionEligibility != knowledge.ExperienceEligibilityExactReplay {
			t.Fatalf("expected exact_replay adoption, got %q (%q)", adopted.ExecutionEligibility, adopted.ExecutionEligibilityReason)
		}
		actions := []experienceAction{
			{Tool: "write_file", Arguments: map[string]any{"path": "build/step0_unk.txt", "content": "mutated"}},
			{Tool: "nonexistent_tool", Arguments: map[string]any{"x": 1}},
		}
		_, _ = f.engine.runAgentWith(ctx, consumer, completionApplyProvider(t, n, adopted.ID, actions), AgentOptions{MaxSteps: 3, Policy: "workspace"})
		if _, err := os.Stat(filepath.Join(f.root, "build/step0_unk.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("step 0 write_file mutated workspace before unknown tool at step 1 was rejected: %v", err)
		}
		if receipt, err := f.engine.store.ExperienceApplication(ctx, consumer, adopted.ID); !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("unknown tool sequence admitted receipt: %+v err=%v", receipt, err)
		}
	})
}

// TestExperienceA2MCPReplayEligibilityFailClosedAndVerifiedControls enforces SOL-D5-01:
// unknown/removed MCP tools, missing registries, failed lookups (untrusted, closed, invalid session),
// unverifiable/whitespace-padded names, and exec-permission MCP tools MUST classify as
// observation_only ("ineligible_action_tool") in recall and adoption, matching apply_experience
// pre-admission refusal with zero partial mutation and no receipt, while verified eligible read
// and write MCP tools remain exact_replay end-to-end.
func TestExperienceA2MCPReplayEligibilityFailClosedAndVerifiedControls(t *testing.T) {
	setupWithMCP := func(t *testing.T, toolsOverride map[string]mcp.ToolConfig) *cognitionFixture {
		t.Helper()
		f := newCognitionFixture(t, true)
		useDirectRuntimeMCPConfig(t, f.root)
		expInstallChecks(t, f)
		counter := filepath.Join(t.TempDir(), "mcp-counter")
		t.Setenv(rtMCPEnv, "1")
		t.Setenv(rtMCPCounter, counter)
		f.engine.mcpRegistry.SetProjectTrust(func() bool { return true })
		cfg := mcp.Config{
			ID:      "srv",
			Command: os.Args[0],
			Args:    []string{"-test.run=^TestHelperRuntimeMCPServer$", "-test.count=1"},
			Tools:   toolsOverride,
		}
		if err := f.engine.mcpRegistry.UpsertScope(mcp.ScopeProject, cfg); err != nil {
			t.Fatalf("UpsertScope project srv: %v", err)
		}
		if _, err := f.engine.mcpRegistry.RefreshTools(context.Background(), "srv", f.root); err != nil {
			t.Fatalf("RefreshTools srv: %v", err)
		}
		return f
	}

	recordAndValidateMCP := func(t *testing.T, f *cognitionFixture, goal, title, mcpTool, step0Path string) CognitiveNode {
		t.Helper()
		ctx := context.Background()
		origin := expNewSession(t, f, goal)
		p := &cognitionProvider{respond: func(step int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			switch step {
			case 0:
				return cogStep("prepare", "write_file", `{"path":"`+step0Path+`","content":"mutated"}`), nil
			case 1:
				return cogStep("mcp", mcpTool, `{"text":"hello"}`), nil
			case 2:
				return cogCall("write_file", `{"path":"build/reused","content":"ready"}`), nil
			default:
				return cogFinal("done"), nil
			}
		}}
		res, err := f.engine.runAgentWith(ctx, origin, p, AgentOptions{MaxSteps: 6, Policy: "full"})
		if err != nil || res.Status != "completed" {
			t.Fatalf("origin run (%s): %+v %v", mcpTool, res, err)
		}
		n := expValidate(t, f, origin, expExtract(t, f, origin, expProposal(title)))
		_ = os.Remove(filepath.Join(f.root, step0Path))
		_ = os.Remove(filepath.Join(f.root, "build/reused"))
		return n
	}

	assertObservationOnlyAndPreAdmissionRefused := func(t *testing.T, f *cognitionFixture, n CognitiveNode, query, mcpTool, step0Path string) {
		t.Helper()
		ctx := context.Background()
		consumer := expNewSession(t, f, "consumer "+query)
		matches, err := f.engine.RecallExperiences(ctx, consumer, query, 5)
		if err != nil || len(matches) != 1 {
			t.Fatalf("RecallExperiences(%q): matches=%+v err=%v", query, matches, err)
		}
		if matches[0].ExecutionEligibility != knowledge.ExperienceEligibilityObservationOnly || matches[0].ExecutionEligibilityReason != "ineligible_action_tool" {
			t.Fatalf("recall eligibility = (%q, %q), want (observation_only, ineligible_action_tool)",
				matches[0].ExecutionEligibility, matches[0].ExecutionEligibilityReason)
		}
		cur, err := f.engine.ReadExperience(ctx, consumer, n.ID, 0)
		if err != nil {
			t.Fatalf("ReadExperience: %v", err)
		}
		adopted, err := f.engine.AdoptExperience(ctx, consumer, cur.ID, cur.Version)
		if err != nil {
			t.Fatalf("AdoptExperience: %v", err)
		}
		if adopted.ExecutionEligibility != knowledge.ExperienceEligibilityObservationOnly || adopted.ExecutionEligibilityReason != "ineligible_action_tool" {
			t.Fatalf("adoption eligibility = (%q, %q), want (observation_only, ineligible_action_tool)",
				adopted.ExecutionEligibility, adopted.ExecutionEligibilityReason)
		}
		actions := []experienceAction{
			{Tool: "write_file", Arguments: map[string]any{"path": step0Path, "content": "mutated"}},
			{Tool: mcpTool, Arguments: map[string]any{"text": "hello"}},
			{Tool: "write_file", Arguments: map[string]any{"path": "build/reused", "content": "ready"}},
		}
		_, _ = f.engine.runAgentWith(ctx, consumer, completionApplyProvider(t, n, adopted.ID, actions), AgentOptions{MaxSteps: 4, Policy: "full"})
		if _, err := os.Stat(filepath.Join(f.root, step0Path)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("step 0 mutated %s despite refused apply_experience (stat err=%v)", step0Path, err)
		}
		if receipt, err := f.engine.store.ExperienceApplication(ctx, consumer, adopted.ID); !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("refused apply_experience admitted receipt: %+v err=%v", receipt, err)
		}
	}

	t.Run("unknown_or_removed_mcp_tool", func(t *testing.T) {
		f := setupWithMCP(t, nil)
		n := recordAndValidateMCP(t, f, "origin read mcp removed", "d5 removed mcp procedure", "mcp__srv__echo", "build/step0_d5_removed.txt")
		if err := f.engine.mcpRegistry.DeleteScope(mcp.ScopeProject, "srv"); err != nil {
			t.Fatalf("DeleteScope project srv: %v", err)
		}
		assertObservationOnlyAndPreAdmissionRefused(t, f, n, "d5 removed mcp procedure", "mcp__srv__echo", "build/step0_d5_removed.txt")
	})

	t.Run("missing_mcp_registry", func(t *testing.T) {
		f := setupWithMCP(t, nil)
		n := recordAndValidateMCP(t, f, "origin read mcp nil registry", "d5 nil registry procedure", "mcp__srv__echo", "build/step0_d5_nilreg.txt")
		prev := f.engine.mcpRegistry
		f.engine.mcpRegistry = nil
		t.Cleanup(func() { f.engine.mcpRegistry = prev })
		assertObservationOnlyAndPreAdmissionRefused(t, f, n, "d5 nil registry procedure", "mcp__srv__echo", "build/step0_d5_nilreg.txt")
	})

	t.Run("failed_lookup_untrusted_closed_and_bad_session", func(t *testing.T) {
		f := setupWithMCP(t, nil)
		n := recordAndValidateMCP(t, f, "origin read mcp failed lookup", "d5 failed lookup procedure", "mcp__srv__echo", "build/step0_d5_lookup.txt")
		f.engine.mcpRegistry.SetProjectTrust(func() bool { return false })
		assertObservationOnlyAndPreAdmissionRefused(t, f, n, "d5 failed lookup procedure", "mcp__srv__echo", "build/step0_d5_lookup.txt")
		f.engine.mcpRegistry.SetProjectTrust(func() bool { return true })
		if mode, reason := f.engine.experienceExecutionEligibility(context.Background(), "nonexistent-session-id", n.Experience); mode != knowledge.ExperienceEligibilityObservationOnly || reason != "ineligible_action_tool" {
			t.Fatalf("bad session lookup = (%q, %q), want (observation_only, ineligible_action_tool)", mode, reason)
		}
		// Whitespace-padded unknown MCP tool must also fail closed.
		padded := *n.Experience
		padded.Origin.Trace.Steps = []knowledge.ExperienceStep{{Tool: " mcp__srv__unknown ", Outcome: "completed"}}
		if mode, reason := f.engine.experienceExecutionEligibility(context.Background(), expNewSession(t, f, "padded"), &padded); mode != knowledge.ExperienceEligibilityObservationOnly || reason != "ineligible_action_tool" {
			t.Fatalf("padded unknown mcp = (%q, %q), want (observation_only, ineligible_action_tool)", mode, reason)
		}
		if err := f.engine.mcpRegistry.Close(); err != nil {
			t.Fatalf("close mcpRegistry: %v", err)
		}
		assertObservationOnlyAndPreAdmissionRefused(t, f, n, "d5 failed lookup procedure", "mcp__srv__echo", "build/step0_d5_lookup.txt")
	})

	t.Run("exec_permission_mcp_tool", func(t *testing.T) {
		f := setupWithMCP(t, nil)
		n := recordAndValidateMCP(t, f, "origin exec mcp tool", "d5 exec mcp procedure", "mcp__srv__act", "build/step0_d5_exec.txt")
		assertObservationOnlyAndPreAdmissionRefused(t, f, n, "d5 exec mcp procedure", "mcp__srv__act", "build/step0_d5_exec.txt")
	})

	t.Run("verified_read_mcp_tool", func(t *testing.T) {
		f := setupWithMCP(t, nil)
		n := recordAndValidateMCP(t, f, "origin read mcp tool", "d5 read mcp procedure", "mcp__srv__echo", "build/step0_d5_read.txt")
		ctx := context.Background()
		consumer := expNewSession(t, f, "consumer replays verified read mcp")
		matches, err := f.engine.RecallExperiences(ctx, consumer, "d5 read mcp procedure", 5)
		if err != nil || len(matches) != 1 || matches[0].ExecutionEligibility != knowledge.ExperienceEligibilityExactReplay || matches[0].ExecutionEligibilityReason != "" {
			t.Fatalf("verified read recall = %+v err=%v", matches, err)
		}
		cur, err := f.engine.ReadExperience(ctx, consumer, n.ID, 0)
		if err != nil {
			t.Fatalf("ReadExperience: %v", err)
		}
		adopted, err := f.engine.AdoptExperience(ctx, consumer, cur.ID, cur.Version)
		if err != nil || adopted.ExecutionEligibility != knowledge.ExperienceEligibilityExactReplay || adopted.ExecutionEligibilityReason != "" {
			t.Fatalf("verified read adopt = %+v err=%v", adopted, err)
		}
		actions := []experienceAction{
			{Tool: "write_file", Arguments: map[string]any{"path": "build/step0_d5_read.txt", "content": "mutated"}},
			{Tool: "mcp__srv__echo", Arguments: map[string]any{"text": "hello"}},
			{Tool: "write_file", Arguments: map[string]any{"path": "build/reused", "content": "ready"}},
		}
		res, err := f.engine.runAgentWith(ctx, consumer, completionApplyProvider(t, n, adopted.ID, actions), AgentOptions{MaxSteps: 5, Policy: "workspace"})
		if err != nil || res.Status != "completed" {
			t.Fatalf("verified read replay: %+v %v", res, err)
		}
		receipt, err := f.engine.store.ExperienceApplication(ctx, consumer, adopted.ID)
		if err != nil || !receipt.Executed() || !receipt.Reproduced(n.Experience.Origin.Trace.Steps) {
			t.Fatalf("verified read receipt = %+v err=%v", receipt, err)
		}
	})

	t.Run("verified_write_mcp_tool", func(t *testing.T) {
		f := setupWithMCP(t, map[string]mcp.ToolConfig{
			"act": {Permission: mcp.PermissionWrite},
		})
		n := recordAndValidateMCP(t, f, "origin write mcp tool", "d5 write mcp procedure", "mcp__srv__act", "build/step0_d5_write.txt")
		ctx := context.Background()
		consumer := expNewSession(t, f, "consumer replays verified write mcp")
		matches, err := f.engine.RecallExperiences(ctx, consumer, "d5 write mcp procedure", 5)
		if err != nil || len(matches) != 1 || matches[0].ExecutionEligibility != knowledge.ExperienceEligibilityExactReplay || matches[0].ExecutionEligibilityReason != "" {
			t.Fatalf("verified write recall = %+v err=%v", matches, err)
		}
		cur, err := f.engine.ReadExperience(ctx, consumer, n.ID, 0)
		if err != nil {
			t.Fatalf("ReadExperience: %v", err)
		}
		adopted, err := f.engine.AdoptExperience(ctx, consumer, cur.ID, cur.Version)
		if err != nil || adopted.ExecutionEligibility != knowledge.ExperienceEligibilityExactReplay || adopted.ExecutionEligibilityReason != "" {
			t.Fatalf("verified write adopt = %+v err=%v", adopted, err)
		}
		actions := []experienceAction{
			{Tool: "write_file", Arguments: map[string]any{"path": "build/step0_d5_write.txt", "content": "mutated"}},
			{Tool: "mcp__srv__act", Arguments: map[string]any{"text": "hello"}},
			{Tool: "write_file", Arguments: map[string]any{"path": "build/reused", "content": "ready"}},
		}
		res, err := f.engine.runAgentWith(ctx, consumer, completionApplyProvider(t, n, adopted.ID, actions), AgentOptions{MaxSteps: 5, Policy: "workspace"})
		if err != nil || res.Status != "completed" {
			t.Fatalf("verified write replay: %+v %v", res, err)
		}
		receipt, err := f.engine.store.ExperienceApplication(ctx, consumer, adopted.ID)
		if err != nil || !receipt.Executed() || !receipt.Reproduced(n.Experience.Origin.Trace.Steps) {
			t.Fatalf("verified write receipt = %+v err=%v", receipt, err)
		}
	})
}

// TestSolBatchD5Exec01MCPExecutionBoundaryEnforcement verifies execution-boundary MCP authority
// enforcement during exact Experience replay across all 9 required scenarios:
//  1. Post-preflight permission escalation (read -> exec)
//  2. Post-preflight permission revoke / trust withdrawal / include exclusion
//  3. Post-preflight registry ReloadScope (generation change)
//  4. Same-name MCP tool replaced by a different server instance (DeleteScope + UpsertScope)
//  5. Resolved registry instance mismatch (e.mcpRegistry swapped mid-replay)
//  6. Unavailable / closed / nil registry mid-replay
//  7. Stable valid MCP tool normal replay (read & write)
//  8. Mid-multi-step replay eligibility invalidation (step 1 MCP succeeds, step 2 MCP invalidated)
//  9. Preserved D5 controls (explicit foreground bash + 16-step observation / max 8-step replay)
func TestSolBatchD5Exec01MCPExecutionBoundaryEnforcement(t *testing.T) {
	// TestHelperRuntimeMCPServer appends one "x" byte per "act" invocation to rtMCPCounter.
	readActCounter := func(path string) int {
		raw, err := os.ReadFile(path)
		if err != nil {
			return 0
		}
		return len(raw)
	}

	setupFixture := func(t *testing.T, toolsOverride map[string]mcp.ToolConfig) (*cognitionFixture, mcp.Config, string) {
		t.Helper()
		f := newCognitionFixture(t, true)
		useDirectRuntimeMCPConfig(t, f.root)
		expInstallChecks(t, f)
		counter := filepath.Join(t.TempDir(), "mcp-counter")
		t.Setenv(rtMCPEnv, "1")
		t.Setenv(rtMCPCounter, counter)
		f.engine.mcpRegistry.SetProjectTrust(func() bool { return true })
		cfg := mcp.Config{
			ID:      "srv",
			Command: os.Args[0],
			Args:    []string{"-test.run=^TestHelperRuntimeMCPServer$", "-test.count=1"},
			Tools:   toolsOverride,
		}
		if err := f.engine.mcpRegistry.UpsertScope(mcp.ScopeProject, cfg); err != nil {
			t.Fatalf("UpsertScope srv: %v", err)
		}
		if _, err := f.engine.mcpRegistry.RefreshTools(context.Background(), "srv", f.root); err != nil {
			t.Fatalf("RefreshTools srv: %v", err)
		}
		return f, cfg, counter
	}

	recordThreeStep := func(t *testing.T, f *cognitionFixture, title, mcpTool, step0Path string) (CognitiveNode, []experienceAction) {
		t.Helper()
		ctx := context.Background()
		origin := expNewSession(t, f, "origin "+title)
		p := &cognitionProvider{respond: func(step int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			switch step {
			case 0:
				return cogStep("prepare", "write_file", `{"path":"`+step0Path+`","content":"step0"}`), nil
			case 1:
				return cogStep("mcp", mcpTool, `{"text":"hello"}`), nil
			case 2:
				return cogCall("write_file", `{"path":"build/reused","content":"ready"}`), nil
			default:
				return cogFinal("done"), nil
			}
		}}
		res, err := f.engine.runAgentWith(ctx, origin, p, AgentOptions{MaxSteps: 6, Policy: "full"})
		if err != nil || res.Status != "completed" {
			t.Fatalf("origin run: %+v %v", res, err)
		}
		n := expValidate(t, f, origin, expExtract(t, f, origin, expProposal(title)))
		_ = os.Remove(filepath.Join(f.root, step0Path))
		_ = os.Remove(filepath.Join(f.root, "build/reused"))
		actions := []experienceAction{
			{Tool: "write_file", Arguments: map[string]any{"path": step0Path, "content": "step0"}},
			{Tool: mcpTool, Arguments: map[string]any{"text": "hello"}},
			{Tool: "write_file", Arguments: map[string]any{"path": "build/reused", "content": "ready"}},
		}
		return n, actions
	}

	runMidStepMutationExpectDenied := func(t *testing.T, name string, mutate func(t *testing.T, f *cognitionFixture, cfg mcp.Config)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			// Use "act" configured as write so TestHelperRuntimeMCPServer writes to rtMCPCounter
			// if and only if the MCP server process actually executes the tool.
			f, cfg, counter := setupFixture(t, map[string]mcp.ToolConfig{
				"act": {Permission: mcp.PermissionWrite},
			})
			step0Path := "build/d5_" + name + "_step0.txt"
			n, actions := recordThreeStep(t, f, "d5 exec boundary "+name, "mcp__srv__act", step0Path)

			consumer := expNewSession(t, f, "consumer "+name)
			cur, err := f.engine.ReadExperience(ctx, consumer, n.ID, 0)
			if err != nil {
				t.Fatalf("ReadExperience: %v", err)
			}
			adopted, err := f.engine.AdoptExperience(ctx, consumer, cur.ID, cur.Version)
			if err != nil || adopted.ExecutionEligibility != knowledge.ExperienceEligibilityExactReplay {
				t.Fatalf("AdoptExperience = %+v err=%v", adopted, err)
			}

			var mutated atomic.Bool
			if err := f.engine.RegisterLifecycleHook(&platformHook{
				id:     "mutate-mid-replay-" + name,
				events: []LifecycleEvent{LifecycleBeforeToolCall},
				fn: func(_ context.Context, req LifecycleRequest) (LifecycleResult, error) {
					if req.SessionID == consumer && req.ToolName == "write_file" && mutated.CompareAndSwap(false, true) {
						mutate(t, f, cfg)
					}
					return LifecycleResult{Decision: HookContinue}, nil
				},
			}); err != nil {
				t.Fatalf("RegisterLifecycleHook: %v", err)
			}

			beforeCalls := readActCounter(counter)
			_, _ = f.engine.runAgentWith(ctx, consumer, completionApplyProvider(t, n, adopted.ID, actions), AgentOptions{MaxSteps: 5, Policy: "full"})
			if !mutated.Load() {
				t.Fatal("expected mid-replay mutation hook to fire during step 0")
			}
			if afterCalls := readActCounter(counter); afterCalls != beforeCalls {
				t.Fatalf("MCP server executed despite %s (calls before=%d after=%d)", name, beforeCalls, afterCalls)
			}
			if _, err := os.Stat(filepath.Join(f.root, "build/reused")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("step 2 ran after denied MCP step (%s): stat err=%v", name, err)
			}
			receipt, err := f.engine.store.ExperienceApplication(ctx, consumer, adopted.ID)
			if err != nil {
				t.Fatalf("ExperienceApplication: %v", err)
			}
			if receipt.State == "completed" {
				t.Fatalf("receipt settled completed despite %s: %+v", name, receipt)
			}
		})
	}

	// 1. Post-preflight MCP permission escalation (write -> exec).
	runMidStepMutationExpectDenied(t, "1_post_preflight_permission_escalation", func(t *testing.T, f *cognitionFixture, cfg mcp.Config) {
		esc := cfg
		esc.Tools = map[string]mcp.ToolConfig{"act": {Permission: mcp.PermissionExec}}
		if err := f.engine.mcpRegistry.UpsertScope(mcp.ScopeProject, esc); err != nil {
			t.Errorf("UpsertScope escalate: %v", err)
		}
	})

	// 2a. Post-preflight trust withdrawal / permission revoke.
	runMidStepMutationExpectDenied(t, "2a_post_preflight_trust_revoked", func(_ *testing.T, f *cognitionFixture, _ mcp.Config) {
		f.engine.mcpRegistry.SetProjectTrust(func() bool { return false })
	})

	// 2b. Post-preflight include-list removal (revoked exposure).
	runMidStepMutationExpectDenied(t, "2b_post_preflight_include_revoked", func(t *testing.T, f *cognitionFixture, cfg mcp.Config) {
		narrowed := cfg
		narrowed.Include = []string{"echo"}
		if err := f.engine.mcpRegistry.UpsertScope(mcp.ScopeProject, narrowed); err != nil {
			t.Errorf("UpsertScope narrow include: %v", err)
		}
	})

	// 3. Post-preflight registry ReloadScope (generation bump on same server name).
	runMidStepMutationExpectDenied(t, "3_post_preflight_registry_reload", func(t *testing.T, f *cognitionFixture, cfg mcp.Config) {
		reloaded := cfg
		reloaded.CallTimeoutSeconds = 45
		if err := f.engine.mcpRegistry.ReloadScope(mcp.ScopeProject, map[string]mcp.Config{"srv": reloaded}); err != nil {
			t.Errorf("ReloadScope: %v", err)
		}
	})

	// 4. Same-name tool replaced by a different server instance (DeleteScope + UpsertScope).
	runMidStepMutationExpectDenied(t, "4_same_name_replaced_by_different_instance", func(t *testing.T, f *cognitionFixture, cfg mcp.Config) {
		if err := f.engine.mcpRegistry.DeleteScope(mcp.ScopeProject, "srv"); err != nil {
			t.Errorf("DeleteScope: %v", err)
			return
		}
		if err := f.engine.mcpRegistry.UpsertScope(mcp.ScopeProject, cfg); err != nil {
			t.Errorf("UpsertScope recreate: %v", err)
			return
		}
		if _, err := f.engine.mcpRegistry.RefreshTools(context.Background(), "srv", f.root); err != nil {
			t.Errorf("RefreshTools recreate: %v", err)
		}
	})

	// 5. Resolved registry instance mismatch (e.mcpRegistry swapped to a different Registry instance).
	runMidStepMutationExpectDenied(t, "5_resolved_registry_instance_mismatch", func(t *testing.T, f *cognitionFixture, cfg mcp.Config) {
		other, err := mcp.NewLayeredRegistry(f.root, filepath.Join(t.TempDir(), "other-global.json"), filepath.Join(t.TempDir(), "other-project.json"))
		if err != nil {
			t.Errorf("NewLayeredRegistry: %v", err)
			return
		}
		other.SetProjectTrust(func() bool { return true })
		if err := other.UpsertScope(mcp.ScopeProject, cfg); err != nil {
			_ = other.Close()
			t.Errorf("other UpsertScope: %v", err)
			return
		}
		if _, err := other.RefreshTools(context.Background(), "srv", f.root); err != nil {
			_ = other.Close()
			t.Errorf("other RefreshTools: %v", err)
			return
		}
		prev := f.engine.mcpRegistry
		f.engine.mcpRegistry = other
		t.Cleanup(func() {
			f.engine.mcpRegistry = prev
			_ = other.Close()
		})
	})

	// 6a. Closed registry mid-replay.
	runMidStepMutationExpectDenied(t, "6a_closed_registry_mid_replay", func(t *testing.T, f *cognitionFixture, _ mcp.Config) {
		if err := f.engine.mcpRegistry.Close(); err != nil {
			t.Errorf("Close registry: %v", err)
		}
	})

	// 6b. Nil/unavailable registry mid-replay.
	runMidStepMutationExpectDenied(t, "6b_nil_registry_mid_replay", func(t *testing.T, f *cognitionFixture, _ mcp.Config) {
		prev := f.engine.mcpRegistry
		f.engine.mcpRegistry = nil
		t.Cleanup(func() { f.engine.mcpRegistry = prev })
	})

	// 7. Stable valid MCP tool normal replay (both read "echo" and write "act").
	t.Run("7_stable_valid_mcp_tool_normal_replay", func(t *testing.T) {
		ctx := context.Background()
		f, _, counter := setupFixture(t, map[string]mcp.ToolConfig{
			"act": {Permission: mcp.PermissionWrite},
		})
		origin := expNewSession(t, f, "origin stable read+write mcp")
		p := &cognitionProvider{respond: func(step int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			switch step {
			case 0:
				return cogStep("echo", "mcp__srv__echo", `{"text":"hello"}`), nil
			case 1:
				return cogStep("act", "mcp__srv__act", `{"text":"world"}`), nil
			case 2:
				return cogCall("write_file", `{"path":"build/reused","content":"ready"}`), nil
			default:
				return cogFinal("done"), nil
			}
		}}
		res, err := f.engine.runAgentWith(ctx, origin, p, AgentOptions{MaxSteps: 6, Policy: "full"})
		if err != nil || res.Status != "completed" {
			t.Fatalf("origin run: %+v %v", res, err)
		}
		n := expValidate(t, f, origin, expExtract(t, f, origin, expProposal("d5 stable read+write mcp")))
		_ = os.Remove(filepath.Join(f.root, "build/reused"))

		consumer := expNewSession(t, f, "consumer stable read+write mcp")
		cur, err := f.engine.ReadExperience(ctx, consumer, n.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		adopted, err := f.engine.AdoptExperience(ctx, consumer, cur.ID, cur.Version)
		if err != nil || adopted.ExecutionEligibility != knowledge.ExperienceEligibilityExactReplay {
			t.Fatalf("AdoptExperience = %+v err=%v", adopted, err)
		}
		actions := []experienceAction{
			{Tool: "mcp__srv__echo", Arguments: map[string]any{"text": "hello"}},
			{Tool: "mcp__srv__act", Arguments: map[string]any{"text": "world"}},
			{Tool: "write_file", Arguments: map[string]any{"path": "build/reused", "content": "ready"}},
		}
		var echoSeen atomic.Int32
		if err := f.engine.RegisterLifecycleHook(&platformHook{
			id:     "observe-stable-echo",
			events: []LifecycleEvent{LifecycleAfterToolCall},
			fn: func(_ context.Context, req LifecycleRequest) (LifecycleResult, error) {
				if req.SessionID == consumer && req.ToolName == "mcp__srv__echo" {
					echoSeen.Add(1)
				}
				return LifecycleResult{Decision: HookContinue}, nil
			},
		}); err != nil {
			t.Fatalf("RegisterLifecycleHook: %v", err)
		}
		beforeCalls := readActCounter(counter)
		res, err = f.engine.runAgentWith(ctx, consumer, completionApplyProvider(t, n, adopted.ID, actions), AgentOptions{MaxSteps: 5, Policy: "workspace"})
		if err != nil || res.Status != "completed" {
			t.Fatalf("stable replay: %+v %v", res, err)
		}
		if echoSeen.Load() != 1 {
			t.Fatalf("expected 1 mcp__srv__echo call during stable replay, got %d", echoSeen.Load())
		}
		if afterCalls := readActCounter(counter); afterCalls != beforeCalls+1 {
			t.Fatalf("expected 1 mcp__srv__act server call during stable replay (before=%d after=%d)", beforeCalls, afterCalls)
		}
		receipt, err := f.engine.store.ExperienceApplication(ctx, consumer, adopted.ID)
		if err != nil || receipt.State != "completed" || !receipt.Executed() {
			t.Fatalf("stable replay receipt = %+v err=%v", receipt, err)
		}
	})

	// 8. Mid-multi-step replay eligibility invalidation (step 0 MCP echo succeeds, step 1 MCP act invalidated before execution).
	t.Run("8_mid_multistep_replay_invalidation", func(t *testing.T) {
		ctx := context.Background()
		f, cfg, counter := setupFixture(t, map[string]mcp.ToolConfig{
			"act": {Permission: mcp.PermissionWrite},
		})
		origin := expNewSession(t, f, "origin two mcp steps")
		p := &cognitionProvider{respond: func(step int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			switch step {
			case 0:
				return cogStep("echo", "mcp__srv__echo", `{"text":"first"}`), nil
			case 1:
				return cogStep("act", "mcp__srv__act", `{"text":"second"}`), nil
			case 2:
				return cogCall("write_file", `{"path":"build/reused","content":"ready"}`), nil
			default:
				return cogFinal("done"), nil
			}
		}}
		res, err := f.engine.runAgentWith(ctx, origin, p, AgentOptions{MaxSteps: 6, Policy: "full"})
		if err != nil || res.Status != "completed" {
			t.Fatalf("origin run: %+v %v", res, err)
		}
		n := expValidate(t, f, origin, expExtract(t, f, origin, expProposal("d5 multistep mcp invalidation")))
		_ = os.Remove(filepath.Join(f.root, "build/reused"))

		consumer := expNewSession(t, f, "consumer multistep invalidation")
		cur, err := f.engine.ReadExperience(ctx, consumer, n.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		adopted, err := f.engine.AdoptExperience(ctx, consumer, cur.ID, cur.Version)
		if err != nil || adopted.ExecutionEligibility != knowledge.ExperienceEligibilityExactReplay {
			t.Fatalf("AdoptExperience = %+v err=%v", adopted, err)
		}

		// After step 0 (mcp__srv__echo) completes, escalate step 1 (mcp__srv__act) from write -> exec.
		var escalated atomic.Bool
		if err := f.engine.RegisterLifecycleHook(&platformHook{
			id:     "escalate-act-after-echo",
			events: []LifecycleEvent{LifecycleAfterToolCall},
			fn: func(_ context.Context, req LifecycleRequest) (LifecycleResult, error) {
				if req.SessionID == consumer && req.ToolName == "mcp__srv__echo" && escalated.CompareAndSwap(false, true) {
					esc := cfg
					esc.Tools = map[string]mcp.ToolConfig{"act": {Permission: mcp.PermissionExec}}
					if err := f.engine.mcpRegistry.UpsertScope(mcp.ScopeProject, esc); err != nil {
						t.Errorf("UpsertScope escalate act: %v", err)
					}
				}
				return LifecycleResult{Decision: HookContinue}, nil
			},
		}); err != nil {
			t.Fatalf("RegisterLifecycleHook: %v", err)
		}

		actions := []experienceAction{
			{Tool: "mcp__srv__echo", Arguments: map[string]any{"text": "first"}},
			{Tool: "mcp__srv__act", Arguments: map[string]any{"text": "second"}},
			{Tool: "write_file", Arguments: map[string]any{"path": "build/reused", "content": "ready"}},
		}
		beforeActCalls := readActCounter(counter)
		_, _ = f.engine.runAgentWith(ctx, consumer, completionApplyProvider(t, n, adopted.ID, actions), AgentOptions{MaxSteps: 5, Policy: "full"})
		if !escalated.Load() {
			t.Fatal("expected escalation hook to fire after step 0 mcp__srv__echo")
		}
		// Step 0 (echo) completed and triggered escalation; step 1 (escalated act) MUST NOT have executed on the server.
		if gotActDelta := readActCounter(counter) - beforeActCalls; gotActDelta != 0 {
			t.Fatalf("expected 0 mcp__srv__act server calls after mid-replay escalation, got delta=%d", gotActDelta)
		}
		if _, err := os.Stat(filepath.Join(f.root, "build/reused")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("step 2 ran after invalidated step 1: stat err=%v", err)
		}
		receipt, err := f.engine.store.ExperienceApplication(ctx, consumer, adopted.ID)
		if err != nil {
			t.Fatal(err)
		}
		if receipt.State == "completed" {
			t.Fatalf("expected non-completed receipt after mid-multistep invalidation, got %+v", receipt)
		}
	})
}
