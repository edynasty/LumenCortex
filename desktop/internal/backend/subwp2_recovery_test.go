package backend

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestSubWP2RecoveryReadsAndRevocation(t *testing.T) {
	config := useConfigDir(t)
	r, root := openHostRuntime(t)
	trustWorkspace(t, config, root)
	ctx, generation := context.Background(), r.Generation()
	parent, err := r.CreateSession(ctx, "Native-child recovery parent")
	if err != nil {
		t.Fatal(err)
	}
	child, err := r.CreateSession(ctx, "Unrelated thread")
	if err != nil {
		t.Fatal(err)
	}
	scope := r.host.client.Session(child.ID)
	digest := "sha256:" + strings.Repeat("a", 64)
	ref := hostapi.RecoveryCommandRef{CommandNamespace: "caller", CommandID: "inspect-existing"}
	reads := map[string]struct {
		call func() error
		want hostapi.Code
	}{
		hostapi.MethodRecoveryChildPlan: {func() error {
			got, err := r.RecoveryChildPlan(ctx, generation, parent.ID, "")
			if err == nil && (got.Entries == nil || len(got.Entries) != 0) {
				t.Fatalf("unrelated thread must not appear as a native child: %+v", got)
			}
			return err
		}, ""},
		hostapi.MethodRecoveryChildEffects: {func() error {
			_, err := r.RecoveryChildEffects(ctx, generation, hostapi.RecoveryChildEffectsRequest{
				Scope: scope, ParentID: parent.ID, RunID: "run", RunEpoch: "1", SubjectRevision: digest,
			})
			return err
		}, hostapi.CodeNotFound},
		hostapi.MethodRecoveryChildInspections: {func() error {
			_, err := r.RecoveryChildInspections(ctx, generation, hostapi.RecoveryChildInspectionsRequest{
				Scope: scope, ParentID: parent.ID, RunID: "run", RunEpoch: "1", SubjectRevision: digest,
			})
			return err
		}, hostapi.CodeNotFound},
		hostapi.MethodRecoveryChildInspection: {func() error {
			_, err := r.RecoveryChildInspection(ctx, generation, hostapi.RecoveryChildInspectionRequest{
				Scope: scope, ParentID: parent.ID, RunID: "run", RunEpoch: "1", SubjectRevision: digest, RecordID: "record",
			})
			return err
		}, hostapi.CodeNotFound},
		hostapi.MethodRecoveryChildReadObservation: {func() error {
			_, err := r.RecoveryChildReadObservation(ctx, generation, hostapi.RecoveryChildReadObservationRequest{
				Scope: scope, ParentID: parent.ID, RunID: "run", RunEpoch: "1", SubjectRevision: digest, RequestID: "request", ToolCallID: "tool-call",
			})
			return err
		}, hostapi.CodeNotFound},
		hostapi.MethodRecoveryChildDecision: {func() error {
			got, err := r.RecoveryChildDecision(ctx, generation, parent.ID, child.ID, ref)
			if err == nil && got.State != "unknown" {
				t.Fatalf("a nonexistent command cannot be proven: %+v", got)
			}
			return err
		}, ""},
	}
	calls := make(map[string]int)
	dialSubWP2Fixture(t, r, &subWP2Transport{Transport: r.host.embedded, call: func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		calls[method]++
		return r.host.embedded.Call(ctx, method, raw)
	}})
	for method, test := range reads {
		t.Run(method, func(t *testing.T) {
			if err := test.call(); hostCode(err) != test.want || (err != nil && test.want == "") || calls[method] != 1 {
				t.Fatalf("first read: %v (%d calls), want %q and a single dispatch", err, calls[method], test.want)
			}
			r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
			defer r.host.embedded.SetGrants(nil)
			if err := test.call(); hostCode(err) != hostapi.CodePermissionDenied || calls[method] != 2 {
				t.Fatalf("revoked read: %v (%d calls), want live Host refusal and no retry", err, calls[method])
			}
		})
	}
}

func TestSubWP2RecoveryCommandsUnavailableBeforeEmbeddedDispatch(t *testing.T) {
	r, _ := openHostRuntime(t)
	ctx := context.Background()
	transport := &subWP2Transport{Transport: r.host.embedded, call: func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		if method != hostapi.MethodHandshake {
			t.Fatalf("Embedded recovery attempted dispatch: %s", method)
		}
		return r.host.embedded.Call(ctx, method, raw)
	}}
	dialSubWP2Fixture(t, r, transport)
	caps, err := r.RecoveryChildCapabilityStatus(r.Generation())
	if err != nil || caps.Transport != hostapi.TransportEmbedded {
		t.Fatalf("capability status: %+v, %v", caps, err)
	}
	for _, status := range []hostapi.CapabilityStatus{caps.Inspect, caps.Review, caps.Reconcile, caps.Authorize, caps.Recover} {
		if !hostapi.IsDaemonOnlyCapability(status.Name) || status.Usable() || status.Permitted || status.Reason == "" {
			t.Fatalf("a write action lacks a truthful availability reason: %+v", status)
		}
	}
	// Desktop exposes no command binding. Exercise the exact typed client nonetheless: even an
	// explicit caller-owned command reference must be refused before either transport entry point.
	client := r.host.client
	ref := hostapi.RecoveryCommandRef{CommandNamespace: "caller", CommandID: "explicit-action"}
	for name, send := range map[string]func() (*hostapi.CommandReceipt, error){
		"inspect": func() (*hostapi.CommandReceipt, error) {
			_, receipt, err := client.RecoveryChildInspect(ctx, ref, hostapi.RecoveryChildInspectRequest{})
			return receipt, err
		},
		"review": func() (*hostapi.CommandReceipt, error) {
			_, receipt, err := client.RecoveryChildReview(ctx, ref, hostapi.RecoveryChildReviewRequest{})
			return receipt, err
		},
		"reconcile": func() (*hostapi.CommandReceipt, error) {
			_, receipt, err := client.RecoveryChildReconcile(ctx, ref, hostapi.RecoveryChildReconcileRequest{})
			return receipt, err
		},
		"authorize": func() (*hostapi.CommandReceipt, error) {
			_, receipt, err := client.RecoveryChildAuthorize(ctx, ref, hostapi.RecoveryChildAuthorizeRequest{})
			return receipt, err
		},
		"recover": func() (*hostapi.CommandReceipt, error) {
			_, receipt, err := client.RecoveryChildRecover(ctx, ref, hostapi.RecoveryChildRecoverRequest{Action: "resume"})
			return receipt, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			if receipt, err := send(); receipt != nil || hostCode(err) != hostapi.CodeNotSupported || transport.durableCalls != 0 {
				t.Fatalf("Embedded command returned receipt=%+v, error=%v after %d dispatches", receipt, err, transport.durableCalls)
			}
		})
	}
}
