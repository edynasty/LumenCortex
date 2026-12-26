package backend

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// DT-04c: the timeline's event detail comes from the Host's events.detail. For a real tool call the
// Host gives the arguments and the result resolved from the transcript; an event without a tool call
// is metadata only.
func TestHostEventDetailIsCoresDetail(t *testing.T) {
	configPath := useConfigDir(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			replyToolCall(w, "c1", "read_file", `{"path":"README.md"}`)
			return
		}
		replyText(w, "read it")
	}))
	defer server.Close()
	writeTestCatalog(t, configPath, server.URL+"/v1", "test/a")
	workspace := canonicalDir(t)
	if err := os.WriteFile(filepath.Join(workspace, "README.md"), []byte("Fixture project\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := openRuntime(t, workspace)
	trustOpen(t, r)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "read the readme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "read-only", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitRunReleased(t, r, session.ID)

	// The conversation gets only the public pair, even though the separate event detail
	// grant below can retrieve both the actual arguments and the file contents.
	t.Run("MessageViewsToolTurn", func(t *testing.T) {
		assertProjectedToolTurn(t, r, session.ID)
	})

	history, err := r.EventsHistory(ctx, session.ID, "", 200)
	if err != nil {
		t.Fatal(err)
	}
	var toolEnd, plain string
	for _, event := range history.Events {
		switch {
		case event.Type == "tool.end" && toolEnd == "":
			toolEnd = event.ID
		case (event.Type == "run.start" || event.Type == "run.started") && plain == "":
			plain = event.ID
		}
	}
	if toolEnd == "" || plain == "" {
		t.Fatalf("no tool.end or run.started event in %d events", len(history.Events))
	}

	detail, err := r.GetRuntimeEventDetails(ctx, session.ID, toolEnd)
	if err != nil {
		t.Fatal(err)
	}
	if detail.ContentStatus != hostapi.DetailBoundedTranscript || detail.ContentOmitted {
		t.Fatalf("detail status %q (omitted %v), want %q", detail.ContentStatus, detail.ContentOmitted, hostapi.DetailBoundedTranscript)
	}
	if !strings.Contains(string(detail.Arguments), "README.md") || !strings.Contains(string(detail.Result), "Fixture project") {
		t.Fatalf("detail does not carry the call: args %s result %s", detail.Arguments, detail.Result)
	}
	if detail.ArgumentsBytes != len(detail.Arguments) || detail.ResultBytes != len(detail.Result) {
		t.Fatalf("sizes %d/%d for %d/%d bytes", detail.ArgumentsBytes, detail.ResultBytes, len(detail.Arguments), len(detail.Result))
	}

	if meta, err := r.GetRuntimeEventDetails(ctx, session.ID, plain); err != nil || meta.ContentStatus != hostapi.DetailMetadataOnly || meta.Arguments != nil || meta.Result != nil {
		t.Fatalf("plain event detail = %+v, err %v; want metadata only", meta, err)
	}
}
