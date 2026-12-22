package backend

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestSubWP2RecoveryReads(t *testing.T) {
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
	tr := daemonWorkspaceTransport(t, r)
	calls := make(map[string]int)
	dialSubWP2Fixture(t, r, &subWP2Transport{Transport: tr, call: func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		calls[method]++
		return tr.Call(ctx, method, raw)
	}})
	for method, test := range reads {
		t.Run(method, func(t *testing.T) {
			if err := test.call(); hostCode(err) != test.want || (err != nil && test.want == "") || calls[method] != 1 {
				t.Fatalf("first read: %v (%d calls), want %q and a single dispatch", err, calls[method], test.want)
			}
		})
	}
}
