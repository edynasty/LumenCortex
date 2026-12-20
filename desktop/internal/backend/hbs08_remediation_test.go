package backend

// HB-S08 consolidated remediation, Start and create (workpack B): HB-D09 (no lock recursion between a
// Start's Host call and the provider factory), HBS08-NEON-F01 (typed refusal details survive the receipt
// reconcile), HB-D11 (a create Core cannot carry is refused before writing; a created session keeps its
// identity when its row cannot be read). All run against the real Core and the in-process Host.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// HB-D09: Core builds the run's provider inside the Start's Host call, which holds r.mu's read lock. A
// workspace writer (here Close; a switch or a settings write is the same) that queues for the write lock
// at that moment must not deadlock the Start: both finish.
func TestHBS08R_StartProviderFactoryDoesNotDeadlockAQueuedWriter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { replyText(w, "done") }))
	defer server.Close()
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")
	r, _ := openHostRuntime(t)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "a Start racing a workspace writer")
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan error, 1)
	var once sync.Once
	r.providerHook = func() {
		once.Do(func() {
			go func() { closed <- r.Close() }()
			// The writer queues on r.mu behind the Start's read lock; give it time to get there.
			time.Sleep(200 * time.Millisecond)
		})
	}
	started := make(chan error, 1)
	go func() {
		_, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "workspace", MaxSteps: 2})
		started <- err
	}()
	select {
	case <-started:
	case <-time.After(15 * time.Second):
		t.Fatal("the Start never returned: the provider factory deadlocked against the queued writer")
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("close: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the queued writer never completed")
	}
}

// writeConfig replaces the global configuration with a catalog served by baseURL plus extra top-level
// fields and a provider entry.
func writeRefusalConfig(t *testing.T, path, baseURL, provider, extra string) {
	t.Helper()
	writeFile(t, path, fmt.Sprintf(`{"model": "test/a", %s"providers": {
  "test": {"settings": {"baseURL": %q}, "models": {"a": {"modelID": "upstream-a", "limit": {"context": 65536, "output": 8192}}}}%s}}`, extra, baseURL+"/v1", provider))
}

// NEON-F01: the three refusals Core classifies INTERNAL with retry after_reconcile reach the page with
// their typed reason (not a bare INTERNAL), on Start and on Continue, and no model request is made. The
// reconcile still runs: the reason is kept only because the receipt confirms the same rejection.
func TestHBS08R_ReconciledStartRefusalsKeepTheirTypedReason(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		replyText(w, "done")
	}))
	defer server.Close()
	configPath := useConfigDir(t)
	writeRefusalConfig(t, configPath, server.URL, "", "")
	r := openRuntimeWithStore(t, canonicalDir(t), newFakeStore())
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "refusals")
	if err != nil {
		t.Fatal(err)
	}
	var receipts atomic.Int32
	r.host.startIntentHook = func(ctx context.Context, req hostapi.StartIntentRequest) (hostapi.CommandReceipt, error) {
		receipt, err := r.host.client.StartIntent(ctx, req)
		if e, ok := hostapi.AsError(err); ok && e.Retry == hostapi.RetryAfterReconcile {
			receipts.Add(1)
		}
		return receipt, err
	}
	cases := []struct {
		name, provider, extra string
		reason                hostapi.StartRefusalReason
	}{
		{"credential missing", `,
  "secret": {"settings": {"baseURL": "` + server.URL + `/v1", "apiKey": "{secret:HBS08_MISSING_SECRET}"}, "models": {"m": {}}}`, "", hostapi.StartCredentialMissing},
		{"invalid configuration", `,
  "bad": {"package": "anthropic", "settings": {"baseURL": "` + server.URL + `/v1"}, "models": {"m": {}}}`, "", hostapi.StartInvalidConfig},
		{"retired configuration", "", `"subagentModel": "test/a", `, hostapi.StartRetiredConfig},
	}
	models := map[string]string{"credential missing": "secret/m", "invalid configuration": "bad/m", "retired configuration": ""}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writeRefusalConfig(t, configPath, server.URL, tc.provider, tc.extra)
			before := receipts.Load()
			for _, call := range []func() error{
				func() error {
					_, err := r.StartAgent(ctx, session.ID, AgentConfig{ModelRef: models[tc.name]})
					return err
				},
				func() error {
					_, err := r.ContinueAgent(ctx, session.ID, "follow up", AgentConfig{ModelRef: models[tc.name]})
					return err
				},
			} {
				err := call()
				var refusal *StartRefusal
				if !errors.As(err, &refusal) || refusal.Reason != tc.reason {
					t.Fatalf("err=%v (%T), want the %s refusal", err, err, tc.reason)
				}
				if !strings.Contains(err.Error(), string(tc.reason)) || strings.Contains(err.Error(), "HBS08_MISSING_SECRET") {
					t.Fatalf("the page's text %q", err.Error())
				}
			}
			if receipts.Load() == before {
				t.Fatal("the refusal was not one that reconciles from the receipt; the case does not exercise NEON-F01")
			}
			if requests.Load() != 0 {
				t.Fatalf("a refused Start asked the model %d times", requests.Load())
			}
		})
	}
	// A lost answer whose receipt is a rejection without details stays the receipt's error: nothing is
	// invented from an answer that did not arrive.
	writeRefusalConfig(t, configPath, server.URL, "", `"subagentModel": "test/a", `)
	r.host.startIntentHook = func(ctx context.Context, req hostapi.StartIntentRequest) (hostapi.CommandReceipt, error) {
		_, _ = r.host.client.StartIntent(ctx, req)
		return hostapi.CommandReceipt{}, errors.New("connection reset")
	}
	_, err = r.StartAgent(ctx, session.ID, AgentConfig{})
	var refusal *StartRefusal
	if errors.As(err, &refusal) || hostCode(err) != hostapi.CodeInternal {
		t.Fatalf("a lost answer reconciled to a rejection = %v, want the receipt's bare INTERNAL", err)
	}
}

// contextAttachment writes one workspace file a composer create can attach.
func contextAttachment(t *testing.T, r *Runtime) []string {
	t.Helper()
	path := filepath.Join(r.currentWorkspace(), "attached.txt")
	if err := os.WriteFile(path, []byte("attached\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return []string{path}
}

// HB-D11: the composer's create (CreateSessionWithRuntime without and with context attachments, and
// CreateSession) refuses a text Core could not carry before anything is written, so the workspace state
// stays readable and nothing is left for a resubmission to duplicate. The largest text that fits is
// created and read.
func TestHBS08R_ComposerCreateRefusesWhatCoreCannotCarry(t *testing.T) {
	r := openRuntime(t, canonicalDir(t))
	ctx := context.Background()
	huge := strings.Repeat("x", 4<<20)
	attached := contextAttachment(t, r)
	for name, create := range map[string]func() (Session, error){
		"runtime": func() (Session, error) { return r.CreateSessionWithRuntime(ctx, huge, nil, RuntimeLocal, "HEAD") },
		"context": func() (Session, error) { return r.CreateSessionWithRuntime(ctx, huge, attached, RuntimeLocal, "HEAD") },
		"plain":   func() (Session, error) { return r.CreateSession(ctx, huge) },
	} {
		if _, err := create(); !errors.Is(err, ErrGoalTooLarge) {
			t.Fatalf("%s create of 4 MiB = %v, want ErrGoalTooLarge", name, err)
		}
	}
	state, err := r.State(ctx)
	if err != nil || len(state.Sessions) != 0 {
		t.Fatalf("after the refused creates: %d sessions, %v", len(state.Sessions), err)
	}
	// The largest goal that fits: the JSON pair [goal, ""] plus the envelope is the request bound.
	fits := strings.Repeat("y", hostapi.MaxRequestBytes-createEnvelopeBytes-len(`["",""]`))
	created, err := r.CreateSessionWithRuntime(ctx, fits, nil, RuntimeLocal, "HEAD")
	if err != nil || created.ID == "" {
		t.Fatalf("the largest goal that fits: %v", err)
	}
	if _, err := r.CreateSessionWithRuntime(ctx, fits+"y", nil, RuntimeLocal, "HEAD"); !errors.Is(err, ErrGoalTooLarge) {
		t.Fatalf("one byte over: %v, want ErrGoalTooLarge", err)
	}
	state, err = r.State(ctx)
	if err != nil || len(state.Sessions) != 1 || state.Sessions[0].ID != created.ID {
		t.Fatalf("the workspace state after the largest create: %v", err)
	}
}

// HB-D11: a session Core wrote whose row then cannot be read is answered with its identity and goal (the
// rest unknown), never with an error the page would answer by creating it again.
func TestHBS08R_CreatedSessionKeepsItsIdentityWhenTheRowReadFails(t *testing.T) {
	r := openRuntime(t, canonicalDir(t))
	ctx := context.Background()
	lost := errors.New("row read failed")
	attached := contextAttachment(t, r)
	var failed atomic.Int32
	r.host.rowReadHook = func(string) error {
		failed.Add(1)
		return lost
	}
	for name, create := range map[string]func() (Session, error){
		"runtime": func() (Session, error) {
			return r.CreateSessionWithRuntime(ctx, "goal runtime", nil, RuntimeLocal, "HEAD")
		},
		"context": func() (Session, error) {
			return r.CreateSessionWithRuntime(ctx, "goal context", attached, RuntimeLocal, "HEAD")
		},
		"plain": func() (Session, error) { return r.CreateSession(ctx, "goal plain") },
	} {
		row, err := create()
		if err != nil || row.ID == "" || row.Goal != "goal "+name {
			t.Fatalf("%s create with a failed read: %+v, %v", name, row, err)
		}
	}
	if failed.Load() != 3 {
		t.Fatalf("the row read was attempted %d times, want 3", failed.Load())
	}
	r.host.rowReadHook = nil
	state, err := r.State(ctx)
	if err != nil || len(state.Sessions) != 3 {
		t.Fatalf("the created sessions: %d, %v", len(state.Sessions), err)
	}
}
