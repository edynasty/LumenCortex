package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// SR-06 (Sol exact creation.review.go.txt reproducer): calling CreateSessionWithRuntime("...", nil,
// "worktree", "HEAD") on a non-Git workspace must NOT persist an orphan session while returning an
// empty Session.ID and error, and must trigger zero model requests.
func TestSR06_SolProbe_WorktreeCreateFailureLeavesNoHiddenSession(t *testing.T) {
	var modelCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		modelCalls.Add(1)
		http.Error(w, "no model call expected", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)

	app := isolatedApp(t, `{"model": "test/a", "providers": {"test": {"settings": {"baseURL": "`+server.URL+`/v1"}, "models": {"a": {"modelID": "upstream-a"}}}}}`, nil)

	before, err := app.GetState()
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Sessions) != 0 {
		t.Fatalf("unexpected initial sessions: %d", len(before.Sessions))
	}

	// isolatedApp opens a plain non-git t.TempDir(); worktree provisioning must fail cleanly before
	// creating any session!
	row, createErr := app.CreateSessionWithRuntime("ordinary worktree task", nil, "worktree", "HEAD")
	if createErr == nil {
		t.Fatal("fixture did not exercise worktree provision failure")
	}

	after, err := app.GetState()
	if err != nil {
		t.Fatal(err)
	}
	if row.ID == "" && len(after.Sessions) != 0 {
		t.Fatalf("failed create persisted %d session(s) (first=%q) without returning identity; err=%v",
			len(after.Sessions), after.Sessions[0].ID, createErr)
	}
	if modelCalls.Load() != 0 {
		t.Fatalf("unexpected model requests: %d", modelCalls.Load())
	}
	_ = context.Background()
}
