package session

import (
	"context"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/knowledge"
)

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

	for _, tool := range []string{"edit_go", "lsp_rename", "eval", "spawn_subagent", "unknown_tool"} {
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
