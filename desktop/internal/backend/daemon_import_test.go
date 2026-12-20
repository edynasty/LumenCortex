package backend

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

func TestDaemonImportEmptyOMPRoot(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	ctx := context.Background()

	// Point the OMP source at an empty directory inside the fixture root.
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(f.root, "empty-omp"))

	sources, err := f.r.ImportSources(ctx)
	if err != nil {
		t.Fatalf("ImportSources: %v", err)
	}
	ompID := "omp"
	for _, src := range sources {
		if src.DefaultRoot != "" {
			t.Fatalf("daemon source %q leaked defaultRoot %q", src.ID, src.DefaultRoot)
		}
		if src.ID == "omp" {
			ompID = src.ID
		}
	}
	if len(sources) > 0 && ompID == "" {
		ompID = sources[0].ID
	}

	// Against an empty OMP root, the daemon either returns an empty list or refuses with a typed
	// Host error (e.g. NOT_FOUND when no import plugin is active in the daemon).
	sessions, err := f.r.ListImportSessions(ctx, ompID, ImportListOptions{Root: "/should/be/ignored"})
	if err != nil {
		var hostErr *hostapi.Error
		if !errors.As(err, &hostErr) {
			t.Fatalf("ListImportSessions: expected typed *hostapi.Error, got %T: %v", err, err)
		}
	} else if len(sessions) != 0 {
		t.Fatalf("expected empty list for empty OMP root, got %d sessions", len(sessions))
	}

	// Preview against an unknown/invalid handle must fail with a typed Host error and write nothing.
	_, err = f.r.PreviewImport(ctx, ompID, "/should/be/ignored", "nonexistent-entry-id")
	if err == nil {
		t.Fatal("expected PreviewImport on nonexistent entry to fail")
	}
	var hostErr *hostapi.Error
	if !errors.As(err, &hostErr) {
		t.Fatalf("expected typed *hostapi.Error, got %T: %v", err, err)
	}

	// Confirm no session was imported into the workspace.
	listed, err := f.r.ListSessions(ctx, 50, "")
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(listed.Sessions) != 0 {
		t.Fatalf("expected no imported sessions after empty root checks, got %d", len(listed.Sessions))
	}
}

type fakeImportTransport struct {
	receiptCalls atomic.Int32
	previewCalls atomic.Int32
	receipt      hostapi.CommandReceipt
	receiptErr   error
	previewView  hostapi.SessionImportPreviewView
	previewErr   error
}

func (f *fakeImportTransport) Handshake(context.Context, hostapi.HandshakeRequest) (hostapi.HandshakeResponse, error) {
	supported := hostapi.SupportedCapabilities()
	caps := make([]hostapi.CapabilityStatus, len(supported))
	for i, name := range supported {
		caps[i] = hostapi.CapabilityStatus{Name: name, Supported: true, Available: true, Permitted: true}
	}
	return hostapi.HandshakeResponse{
		HostAPI:          hostapi.APIVersion,
		WireProtocol:     hostapi.WireProtocolVersion,
		Transport:        hostapi.TransportDaemon,
		ServerInstanceID: "srv-1",
		CommandNamespace: "ns-1",
		Capabilities:     caps,
	}, nil
}

func (f *fakeImportTransport) Call(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
	switch method {
	case hostapi.MethodHandshake:
		supported := hostapi.SupportedCapabilities()
		caps := make([]hostapi.CapabilityStatus, len(supported))
		for i, name := range supported {
			caps[i] = hostapi.CapabilityStatus{Name: name, Supported: true, Available: true, Permitted: true}
		}
		return json.Marshal(hostapi.HandshakeResponse{
			HostAPI:          hostapi.APIVersion,
			Transport:        hostapi.TransportDaemon,
			ServerInstanceID: "srv-1",
			CommandNamespace: "ns-1",
			Workspace:        hostapi.WorkspaceView{WorkspaceID: "ws-1"},
			Capabilities:     caps,
		})
	case hostapi.MethodCommandReceipt:
		f.receiptCalls.Add(1)
		if f.receiptErr != nil {
			return nil, f.receiptErr
		}
		return json.Marshal(f.receipt)
	case hostapi.MethodSessionImportPreview:
		f.previewCalls.Add(1)
		if f.previewErr != nil {
			return nil, f.previewErr
		}
		return json.Marshal(f.previewView)
	default:
		return nil, hostapi.NewError(hostapi.CodeNotSupported, method)
	}
}

func (f *fakeImportTransport) Stream(context.Context, string, json.RawMessage) (hostapi.Stream, error) {
	return nil, hostapi.NewError(hostapi.CodeNotSupported, "stream")
}

func (f *fakeImportTransport) Close() error { return nil }

func newFakeImportRuntime(t *testing.T, tr *fakeImportTransport) *Runtime {
	t.Helper()
	client, err := hostclient.Dial(context.Background(), tr, "test", "0.0.0")
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	// The fake handshake already scopes this client to ws-1.
	r := &Runtime{
		daemonRequested: true,
		daemon:          &daemonConn{},
		host:            &hostAdapter{client: client, daemon: true},
		attachment:      daemonAttachment{WorkspaceID: "ws-1", AttachmentID: "att-1"},
	}
	return r
}

func TestDaemonImportCommitNeverResendsOnUnknown(t *testing.T) {
	prevHook := daemonImportCommitHook
	t.Cleanup(func() { daemonImportCommitHook = prevHook })

	t.Run("reconciles settled receipt without resending", func(t *testing.T) {
		tr := &fakeImportTransport{
			receipt: hostapi.CommandReceipt{
				CommandNamespace: "ns-1",
				CommandID:        "cmd-1",
				Phase:            hostapi.PhaseSettled,
				Outcome:          hostapi.OutcomeSucceeded,
				SessionID:        "sess-imported",
			},
		}
		r := newFakeImportRuntime(t, tr)
		var commits atomic.Int32
		daemonImportCommitHook = func(_ context.Context, _ *hostAdapter, meta hostapi.IPCCommandMeta, req hostapi.SessionImportCommitRequest) (hostapi.SessionImportCommitResult, *hostapi.CommandReceipt, error) {
			commits.Add(1)
			if meta.CommandID == "" || meta.CommandNamespace == "" {
				t.Errorf("expected non-empty command identity, got %+v", meta)
			}
			if req.ExpectedSHA256 != "sha256:abc" {
				t.Errorf("expected cached preview sha256, got %q", req.ExpectedSHA256)
			}
			return hostapi.SessionImportCommitResult{}, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "lost")
		}
		daemonImportSHAs.record(r.host, "omp", "entry-1", "sha256:abc")

		res, err := r.ImportSession(context.Background(), "omp", "/ignored", "entry-1")
		if err != nil {
			t.Fatalf("ImportSession: %v", err)
		}
		if commits.Load() != 1 {
			t.Fatalf("expected exactly 1 commit send, got %d", commits.Load())
		}
		if tr.receiptCalls.Load() != 1 {
			t.Fatalf("expected 1 receipt read, got %d", tr.receiptCalls.Load())
		}
		if res.SessionID != "sess-imported" {
			t.Fatalf("expected session sess-imported, got %q", res.SessionID)
		}
	})

	t.Run("reconciles via idempotent preview read when receipt lookup fails", func(t *testing.T) {
		tr := &fakeImportTransport{
			receiptErr: errors.New("connection reset"),
			previewView: hostapi.SessionImportPreviewView{
				SessionID:       "sess-preview",
				SHA256:          "sha256:abc",
				AlreadyImported: true,
			},
		}
		r := newFakeImportRuntime(t, tr)
		var commits atomic.Int32
		daemonImportCommitHook = func(_ context.Context, _ *hostAdapter, _ hostapi.IPCCommandMeta, _ hostapi.SessionImportCommitRequest) (hostapi.SessionImportCommitResult, *hostapi.CommandReceipt, error) {
			commits.Add(1)
			return hostapi.SessionImportCommitResult{}, nil, errors.New("transport dropped")
		}

		res, err := r.ImportSession(context.Background(), "omp", "", "entry-1")
		if err != nil {
			t.Fatalf("ImportSession: %v", err)
		}
		if commits.Load() != 1 {
			t.Fatalf("expected exactly 1 commit send, got %d", commits.Load())
		}
		if tr.previewCalls.Load() != 1 {
			t.Fatalf("expected 1 idempotent preview read, got %d", tr.previewCalls.Load())
		}
		if !res.AlreadyImported || res.SessionID != "sess-preview" {
			t.Fatalf("unexpected reconciled result: %+v", res)
		}
	})

	t.Run("surfaces ImportOutcomeUnknown without resending when neither receipt nor preview confirms", func(t *testing.T) {
		tr := &fakeImportTransport{
			receiptErr: errors.New("connection reset"),
			previewErr: errors.New("unavailable"),
		}
		r := newFakeImportRuntime(t, tr)
		var commits atomic.Int32
		daemonImportCommitHook = func(_ context.Context, _ *hostAdapter, _ hostapi.IPCCommandMeta, _ hostapi.SessionImportCommitRequest) (hostapi.SessionImportCommitResult, *hostapi.CommandReceipt, error) {
			commits.Add(1)
			return hostapi.SessionImportCommitResult{}, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "unknown")
		}

		_, err := r.ImportSession(context.Background(), "omp", "", "entry-1")
		var unknown *ImportOutcomeUnknown
		if !errors.As(err, &unknown) {
			t.Fatalf("expected *ImportOutcomeUnknown, got %T: %v", err, err)
		}
		if commits.Load() != 1 {
			t.Fatalf("expected exactly 1 commit send, got %d", commits.Load())
		}
	})
}
