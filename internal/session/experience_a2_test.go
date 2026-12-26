package session

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestExperienceCannotReplayGatewayAsNativeNotebookRead(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct{ name, args, want string }{
		{"notebook_read", `{"notebook":"plan"}`, knowledge.ExperienceEligibilityExactReplay},
		{"use_extension", `{"action":"call","extension":"notebook","method":"notebook_read","params":{"notebook":"plan"}}`, knowledge.ExperienceEligibilityObservationOnly},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := provStore(t)
			gapSession(t, s, "s", "idle", "")
			admit(t, s, mainAdmission("s", "req"))
			call := protocol.ToolCall{ID: "read", Name: tc.name, Arguments: json.RawMessage(tc.args)}
			if _, err := s.AppendAnswered(ctx, "s", "req", protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call}}); err != nil {
				t.Fatal(err)
			}
			var x knowledge.Experience
			x.Origin.Source = knowledge.SourceRef{SessionID: "s", RunID: "run1"}
			x.Origin.Trace.Steps = []knowledge.ExperienceStep{{RequestID: "req", Tool: "notebook_read", Outcome: "completed", ArgsDigest: actionDigest(call.Arguments)}}
			if got, reason, err := s.ExperienceOriginExecutionEligibility(ctx, &x); err != nil || got != tc.want {
				t.Fatalf("eligibility=%q (%s), want %q: %v", got, reason, tc.want, err)
			}
		})
	}
}

func TestBeginExperienceApplicationEnforcesUnifiedReplayPolicy(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ctx := context.Background()
	reader := knowledge.Reader{OwnerID: "owner", ProjectID: "project", WorkspaceID: "workspace", SessionID: "consumer"}
	now := time.Now().UTC()

	nineActions := make([]knowledge.AppliedAction, knowledge.MaxExperienceReplaySteps+1)
	for i := range nineActions {
		nineActions[i] = knowledge.AppliedAction{Tool: "read_file", ArgsDigest: knowledge.Digest("args", "read_file")}
	}
	err = store.BeginExperienceApplication(ctx, knowledge.Application{
		ID: "app-nine", ExperienceID: "exp-1", AdoptionID: "adopt-1",
		SessionID: "consumer", RunID: "run-1", DefinitionVersion: 1,
		State: "pending", At: now, Actions: nineActions,
	}, 1, "project", reader)
	if err == nil {
		t.Fatal("BeginExperienceApplication accepted > 8 replay actions")
	}

	for _, tool := range []string{"edit_go", "lsp_rename", "eval", "spawn_subagent", "use_extension", "notebook_update", "job_extend", "unknown_tool"} {
		err = store.BeginExperienceApplication(ctx, knowledge.Application{
			ID: "app-" + tool, ExperienceID: "exp-1", AdoptionID: "adopt-1",
			SessionID: "consumer", RunID: "run-1", DefinitionVersion: 1,
			State: "pending", At: now,
			Actions: []knowledge.AppliedAction{{Tool: tool, ArgsDigest: knowledge.Digest("args", tool)}},
		}, 1, "project", reader)
		if err == nil {
			t.Fatalf("BeginExperienceApplication accepted ineligible tool %q", tool)
		}
	}
}
