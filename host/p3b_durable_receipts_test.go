package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestP3BPostEffectFaultSettlesOutcomeUnknownAndSurvivesReopen(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "post.txt"), []byte("v0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v0 := editing.RevOf([]byte("v0\n"))

	eng, err := runtime.Open(runtime.Options{Workspace: ws, RepoDir: t.TempDir(), DeferScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	sup, err := runtime.NewRunSupervisor(eng)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()

	facade, err := NewWorkspaceFacade(FacadeConfig{Engine: eng, Supervisor: sup})
	if err != nil {
		t.Fatal(err)
	}
	defer facade.Close()

	// Inject post-effect failure strictly after WriteWorkspaceFileCAS commits.
	facade.testPostEffectHook = func(method string) error {
		if method == hostapi.MethodWriteFileCAS {
			return errors.New("simulated post-commit failure")
		}
		return nil
	}

	ns, err := eng.EnsureActiveHostNamespace(ctx, "daemon-post-fault", facade.WorkspaceID())
	if err != nil {
		t.Fatal(err)
	}
	gate := NewGrantGate(hostapi.SupportedCapabilities(), nil)
	wsScope := hostapi.Scope{WorkspaceID: facade.WorkspaceID()}
	reqRaw, _ := json.Marshal(hostapi.WriteFileCASRequest{
		Scope:            wsScope,
		Path:             "post.txt",
		Content:          "v1\n",
		ExpectedRevision: v0,
	})
	cc := &CallContext{
		ClientID:           "daemon-post-fault",
		Principal:          Principal{Name: "alice"},
		Gate:               gate,
		TransportKind:      hostapi.TransportDaemon,
		HostAPIMinor:       4,
		WireProtocol:       hostapi.WireProtocolVersion,
		ServerInstanceID:   "daemon-p3b-post",
		HandshakeNamespace: ns.Namespace,
		CommandMeta: &hostapi.IPCCommandMeta{
			CommandNamespace: ns.Namespace,
			CommandID:        "cmd-post-1",
		},
	}

	err = facade.CallWithReceiptWriter(ctx, cc, hostapi.MethodWriteFileCAS, reqRaw, func(json.RawMessage, *hostapi.CommandReceipt) error {
		return nil
	})
	he, ok := hostapi.AsError(err)
	if !ok || he.Code != hostapi.CodeOutcomeUnknown {
		t.Fatalf("post-effect fault must return OUTCOME_UNKNOWN, got %v", err)
	}

	// Reopen facade and confirm durable receipt persisted as settled/outcome_unknown (NEVER rejected).
	facade2, err := NewWorkspaceFacade(FacadeConfig{Engine: eng, Supervisor: sup})
	if err != nil {
		t.Fatal(err)
	}
	defer facade2.Close()
	qRaw, _ := json.Marshal(hostapi.ReceiptRequest{Scope: wsScope, CommandNamespace: ns.Namespace, CommandID: "cmd-post-1"})
	qOut, err := facade2.Call(ctx, &CallContext{
		ClientID:           "daemon-post-fault",
		Principal:          Principal{Name: "alice"},
		Gate:               gate,
		TransportKind:      hostapi.TransportDaemon,
		HostAPIMinor:       4,
		WireProtocol:       hostapi.WireProtocolVersion,
		ServerInstanceID:   "daemon-p3b-post",
		HandshakeNamespace: ns.Namespace,
	}, hostapi.MethodCommandReceipt, qRaw)
	if err != nil {
		t.Fatalf("query reopened outcome_unknown receipt: %v", err)
	}
	var rec hostapi.CommandReceipt
	if err := json.Unmarshal(qOut, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Phase != hostapi.PhaseSettled || rec.Outcome != hostapi.OutcomeUnknown {
		t.Fatalf("reopened receipt must be settled/outcome_unknown, got %+v", rec)
	}

	// Also verify runtime.FileWriteOutcomeError maps cleanly to OUTCOME_UNKNOWN and is NOT provably pre-effect!
	mapped := fileWriteError(&runtime.FileWriteOutcomeError{
		State: editing.CommitStatePublicationUncertain,
		Cause: errors.New("uncertain rename"),
	}, "post.txt", v0)
	if mhe, ok := hostapi.AsError(mapped); !ok || mhe.Code != hostapi.CodeOutcomeUnknown {
		t.Fatalf("FileWriteOutcomeError must map to OUTCOME_UNKNOWN, got %v", mapped)
	}
	if isProvablyPreEffectError(ctx, mapped) {
		t.Fatal("FileWriteOutcomeError must NEVER be classified as provably pre-effect")
	}
}
