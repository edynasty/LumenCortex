package backend

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// DT-04c: the timeline's event detail comes from the Host's events.detail. For a real tool call the
// Host gives the arguments and the result Core resolves from the transcript, byte for byte; an event
// without a tool call is metadata only; a withheld detail grant refuses the read.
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
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "read the readme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "read-only", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitRunReleased(t, r, session.ID)

	history, err := r.engine.ResumeRuntimeEvents(ctx, lcx.RuntimeEventQuery{SessionID: session.ID, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	var toolEnd, plain string
	for _, event := range history.Events {
		switch {
		case event.Type == "tool.end" && event.CorrelationID == "c1":
			toolEnd = event.ID
		case plain == "" && event.CorrelationID == "":
			plain = event.ID
		}
	}
	if toolEnd == "" || plain == "" {
		t.Fatalf("no tool.end or plain event in %d events", len(history.Events))
	}

	detail, err := r.GetRuntimeEventDetails(ctx, session.ID, toolEnd)
	if err != nil {
		t.Fatal(err)
	}
	core, err := r.engine.GetRuntimeEventDetails(ctx, session.ID, toolEnd)
	if err != nil {
		t.Fatal(err)
	}
	if detail.ContentStatus != hostapi.DetailBoundedTranscript || core.ContentStatus != detail.ContentStatus || detail.ContentOmitted {
		t.Fatalf("detail status %q (omitted %v), Core's %q", detail.ContentStatus, detail.ContentOmitted, core.ContentStatus)
	}
	if !bytes.Equal(detail.Arguments, core.Arguments) || !bytes.Equal(detail.Result, core.Result) {
		t.Fatalf("Host detail differs from Core's: args %s / %s, result %s / %s", detail.Arguments, core.Arguments, detail.Result, core.Result)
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

	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
	if refused, err := r.GetRuntimeEventDetails(ctx, session.ID, toolEnd); hostCode(err) != hostapi.CodePermissionDenied || refused.Arguments != nil {
		t.Fatalf("detail without the grant = %+v, err %v; want PERMISSION_DENIED", refused, err)
	}
	r.host.embedded.SetGrants(nil)
}
