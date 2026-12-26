//go:build darwin || linux

package daemon

// P2INC-OPUS-F04 regression: workspace.open failures must be classified by a provable pre-effect /
// post-effect boundary. Refusals proven to precede every effect of THIS command settle as rejected;
// anything that may have opened an Engine (scheduler, jobs, plugins - see DT04-CR-18) or attached a
// client stays outcome_unknown. The reply and the later command.receipt must agree.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func p2oGlobalReceiptEventually(t *testing.T, e *p2oEnv, tok, ns, id string, done func(hostapi.CommandReceipt) bool) hostapi.CommandReceipt {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var last hostapi.CommandReceipt
	for time.Now().Before(deadline) {
		r, he := e.receipt(t, tok, hostapi.Scope{}, ns, id)
		if he == nil && done(r) {
			return r
		}
		last = r
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("global receipt %s never reached the expected state: %+v", id, last)
	return last
}

// A documented no-write refusal of runtime.OpenContext (ErrDatabaseInUse: the exclusive schema lock
// was not obtained, so no Engine subsystem started) is provably pre-effect: rejected, and replay and
// command.receipt report the same refusal.
func TestP2OpusF04TypedEngineOpenRefusalSettlesRejected(t *testing.T) {
	var e *p2oEnv
	refuse := true
	e = p2oNewEnv(t, func(ctx context.Context, canonical string) (*runtime.Engine, error) {
		if refuse {
			return nil, fmt.Errorf("open: %w", runtime.ErrDatabaseInUse)
		}
		return p2oRealEngine(&e)(ctx, canonical)
	})
	_, tok := e.register(t, "f04-typed", nil)
	ns := e.handshake(t, tok)
	_, he := e.openWS(t, tok, ns, "open-typed")
	if p2oCode(he) != hostapi.CodeUnavailable {
		t.Fatalf("typed refusal reply = %v, want UNAVAILABLE", he)
	}
	r, rerr := e.receipt(t, tok, hostapi.Scope{}, ns, "open-typed")
	if rerr != nil || r.Phase != hostapi.PhaseRejected || r.Error == nil || r.Error.Code != hostapi.CodeUnavailable {
		t.Fatalf("receipt after typed pre-effect refusal = %+v err=%v, want rejected/UNAVAILABLE", r, rerr)
	}
	if r.DispositionRef != "" || r.Outcome != "" {
		t.Fatalf("rejected receipt carries disposition/outcome: %+v", r)
	}
	// Replay of the same command id returns the stored refusal; it never re-executes.
	if _, he := e.openWS(t, tok, ns, "open-typed"); p2oCode(he) != hostapi.CodeUnavailable {
		t.Fatalf("replay = %v, want stored UNAVAILABLE", he)
	}
	refuse = false
	if _, he := e.openWS(t, tok, ns, "open-typed"); p2oCode(he) != hostapi.CodeUnavailable {
		t.Fatalf("replay after fault cleared re-executed: %v", he)
	}
	e.mustOpen(t, tok, ns, "open-fresh")
}

func TestStorageConfigRefusalCanBeRepairedAndRetried(t *testing.T) {
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	_, tok := e.register(t, "storage", nil)
	ns := e.handshake(t, tok)
	// Untrusted projects cannot choose the storage location.
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, config.FileName)
	if err := os.WriteFile(path, []byte(`{"storage":"private-value"`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, he := e.openWS(t, tok, ns, "broken-storage")
	if p2oCode(he) != hostapi.CodePreconditionFailed || !strings.Contains(he.Message, "configuration") || strings.Contains(he.Message, "private-value") {
		t.Fatalf("configuration refusal: %v", he)
	}
	r, rerr := e.receipt(t, tok, hostapi.Scope{}, ns, "broken-storage")
	if rerr != nil || r.Phase != hostapi.PhaseRejected || r.Error == nil || r.Error.Code != hostapi.CodePreconditionFailed {
		t.Fatalf("receipt = %+v, %v", r, rerr)
	}
	if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	e.mustOpen(t, tok, ns, "fixed-storage")
}

// An untyped Engine-open failure cannot be proven pre-effect (runtime.Open may have started
// subsystems before failing): it stays outcome_unknown, consistently in reply and receipt.
func TestP2OpusF04UnprovableEngineOpenFailureStaysOutcomeUnknown(t *testing.T) {
	e := p2oNewEnv(t, func(context.Context, string) (*runtime.Engine, error) {
		return nil, errors.New("simulated: engine subsystem failed after start")
	})
	_, tok := e.register(t, "f04-untyped", nil)
	ns := e.handshake(t, tok)
	_, he := e.openWS(t, tok, ns, "open-untyped")
	if p2oCode(he) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("unprovable failure reply = %v, want OUTCOME_UNKNOWN", he)
	}
	r, rerr := e.receipt(t, tok, hostapi.Scope{}, ns, "open-untyped")
	if rerr != nil || r.Phase != hostapi.PhaseSettled || r.Outcome != hostapi.OutcomeUnknown {
		t.Fatalf("receipt = %+v err=%v, want settled/outcome unknown", r, rerr)
	}
}

// A client that cancels while another opener holds the single-flight slot attached nothing and opened
// nothing: its own command is provably pre-effect and settles rejected (CANCELLED), not unknown.
func TestP2OpusF04CancelWhileWaitingForOtherOpenerSettlesRejected(t *testing.T) {
	var e *p2oEnv
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	e = p2oNewEnv(t, func(ctx context.Context, canonical string) (*runtime.Engine, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return p2oRealEngine(&e)(ctx, canonical)
	})
	_, tokA := e.register(t, "f04-opener", nil)
	_, tokB := e.register(t, "f04-waiter", nil)
	nsA := e.handshake(t, tokA)
	nsB := e.handshake(t, tokB)
	firstDone := make(chan *hostapi.Error, 1)
	go func() {
		_, he := e.openWS(t, tokA, nsA, "open-first")
		firstDone <- he
	}()
	<-entered
	// B waits on A's single-flight open and gives up (request context cancelled by the client).
	short := newDurableUnixClient(e.d.Endpoint().SocketPath)
	short.Timeout = 300 * time.Millisecond
	pRaw, _ := json.Marshal(hostapi.WorkspaceOpenRequest{Path: e.wsDir})
	body, _ := json.Marshal(hostapi.IPCRequest{Params: pRaw, Command: &hostapi.IPCCommandMeta{CommandNamespace: nsB, CommandID: "open-wait"}})
	req, _ := http.NewRequest(http.MethodPost, "http://"+ExpectedIPCHost+"/host/v1/rpc/"+hostapi.MethodWorkspaceOpen, bytes.NewReader(body))
	req.Host = ExpectedIPCHost
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tokB)
	req.Header.Set(hostapi.IPCHostAPIVersionHeader, hostapi.APIVersion)
	if resp, err := short.Do(req); err == nil {
		resp.Body.Close()
		t.Fatal("waiting open returned before the first opener finished")
	}
	r := p2oGlobalReceiptEventually(t, e, tokB, nsB, "open-wait", func(r hostapi.CommandReceipt) bool { return r.Phase != hostapi.PhaseAdmitted })
	close(release)
	if he := <-firstDone; he != nil {
		t.Fatalf("first opener: %v", he)
	}
	if r.Phase != hostapi.PhaseRejected || r.Error == nil || r.Error.Code != hostapi.CodeCancelled {
		t.Fatalf("cancelled waiter receipt = %+v, want rejected/CANCELLED", r)
	}
	// The waiter can open with a fresh command id once the workspace is ready.
	e.mustOpen(t, tokB, nsB, "open-wait-2")
}

// If the rejected receipt cannot be written, the reply must not claim a rejection the durable record
// does not hold: OUTCOME_UNKNOWN now, and command.receipt never reports rejected (reserved now,
// outcome_unknown after restart recovery).
func TestP2OpusF04RejectedReceiptPersistenceFailureRepliesOutcomeUnknown(t *testing.T) {
	e := p2oNewEnv(t, func(context.Context, string) (*runtime.Engine, error) {
		return nil, fmt.Errorf("open: %w", runtime.ErrDatabaseInUse)
	})
	_, tok := e.register(t, "f04-persist", nil)
	ns := e.handshake(t, tok)
	db := p2oGlobalDB(t, e.daemonState)
	if _, err := db.Exec(`CREATE TRIGGER f04_block_reject BEFORE UPDATE ON host_command_receipts
		WHEN NEW.phase = 'rejected' BEGIN SELECT RAISE(ABORT, 'injected rejected-commit failure'); END`); err != nil {
		t.Fatal(err)
	}
	_, he := e.openWS(t, tok, ns, "open-persist")
	if p2oCode(he) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("reply with failed rejected-receipt write = %v, want OUTCOME_UNKNOWN", he)
	}
	r, rerr := e.receipt(t, tok, hostapi.Scope{}, ns, "open-persist")
	if rerr != nil || r.Phase == hostapi.PhaseRejected {
		t.Fatalf("receipt = %+v err=%v; must not be rejected", r, rerr)
	}
	if _, err := db.Exec(`DROP TRIGGER f04_block_reject`); err != nil {
		t.Fatal(err)
	}
	e.stop(t)
	e.start(t)
	r, rerr = e.receipt(t, tok, hostapi.Scope{}, ns, "open-persist")
	if rerr != nil || r.Phase != hostapi.PhaseSettled || r.Outcome != hostapi.OutcomeUnknown {
		t.Fatalf("receipt after restart = %+v err=%v, want settled/outcome unknown", r, rerr)
	}
}

// Guards: deterministic validation stays rejected; a failure after the attachment committed stays
// outcome_unknown (P2-FINAL-03 settlement truth).
func TestP2OpusF04ValidationRejectedAndPostEffectUnknown(t *testing.T) {
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	_, tok := e.register(t, "f04-guards", nil)
	ns := e.handshake(t, tok)
	_, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, e.cli, tok, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: e.wsDir + "/missing"}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "open-invalid"})
	if p2oCode(he) != hostapi.CodeInvalidArgument {
		t.Fatalf("invalid path = %v", he)
	}
	if r, _ := e.receipt(t, tok, hostapi.Scope{}, ns, "open-invalid"); r.Phase != hostapi.PhaseRejected {
		t.Fatalf("invalid path receipt = %+v, want rejected", r)
	}
	e.d.testPostEffectHook = func(method string) error {
		if method == hostapi.MethodWorkspaceOpen {
			return hostapi.NewError(hostapi.CodeUnavailable, "injected after attach")
		}
		return nil
	}
	if _, he := e.openWS(t, tok, ns, "open-post"); p2oCode(he) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("post-effect failure reply = %v, want OUTCOME_UNKNOWN", he)
	}
	if r, _ := e.receipt(t, tok, hostapi.Scope{}, ns, "open-post"); r.Phase != hostapi.PhaseSettled || r.Outcome != hostapi.OutcomeUnknown {
		t.Fatalf("post-effect receipt = %+v, want settled/outcome unknown", r)
	}
}

// Classification unit: only explicit pre-effect markers override cancellation; an effect-uncertain
// marker overrides code-based classification; plain UNAVAILABLE/CANCELLED are never pre-effect.
func TestP2OpusF04ClassificationMarkers(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	cases := []struct {
		name string
		ctx  context.Context
		err  error
		want bool
	}{
		{"pre-effect cancelled", cancelled, markPreEffect(hostapi.NewError(hostapi.CodeCancelled, "")), true},
		{"pre-effect unavailable", context.Background(), markPreEffect(hostapi.NewError(hostapi.CodeUnavailable, "x")), true},
		{"uncertain draining", context.Background(), markEffectUncertain(hostapi.NewError(hostapi.CodeServerDraining, "x")), false},
		{"plain unavailable", context.Background(), hostapi.NewError(hostapi.CodeUnavailable, "x"), false},
		{"plain cancelled", cancelled, hostapi.NewError(hostapi.CodeCancelled, ""), false},
		{"plain invalid argument", context.Background(), hostapi.NewError(hostapi.CodeInvalidArgument, "x"), true},
	}
	for _, c := range cases {
		if got := isProvablyPreEffectGlobalError(c.ctx, c.err); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}
