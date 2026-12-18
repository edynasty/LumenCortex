package host

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestWP8HubViewOptionalHistoryAndEmptyRoot(t *testing.T) {
	f := wp8AdmissionTestFixture(t)
	ctx := context.Background()
	if _, err := f.h.Call(ctx, hostapi.MethodHandshake, mustJSON(t, hostapi.HandshakeRequest{HostAPI: "1.5", ClientName: "Hub fixture"})); err != nil {
		t.Fatal(err)
	}
	root := f.session("fresh root")
	req := mustJSON(t, hostapi.WP8HubViewRequest{Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: root}})
	grants := []string{"hub.view.read.v1", hostapi.CapSessionsRead, hostapi.CapSubagentsRead, hostapi.CapTaskView}
	f.h.SetGrants(grants)
	observe := func() hostapi.WP8HubViewResponse {
		t.Helper()
		raw, err := f.h.Call(ctx, "hub.view", req)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), f.h.facade.WorkspacePath()) {
			t.Fatalf("workspace path exported")
		}
		var o hostapi.WP8HubViewResponse
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatal(err)
		}
		if o.Root != root || len(o.Agents) != 1 || o.Agents[0].Role != "main" || o.Agents[0].SessionID != root ||
			o.Tasks == nil || len(o.Tasks) != 0 || o.LeasesState != "available" || o.Leases == nil || len(*o.Leases) != 0 || o.Incomplete {
			t.Fatalf("incorrect projection: %s", raw)
		}
		return o
	}
	if o := observe(); o.EventCursor.State != "withheld" || o.EventCursor.Cursor != "" {
		t.Fatalf("ungranted history: %+v", o.EventCursor)
	}
	f.h.SetGrants(append(grants, hostapi.CapEventsHistory))
	o := observe()
	if o.EventCursor.State != "available" || o.EventCursor.Cursor == "" {
		t.Fatalf("missing granted history: %+v", o.EventCursor)
	}
}

func TestWP8CheckResultProjectionKeepsArtifactOrderAndRefusesMismatch(t *testing.T) {
	first := "sha256:" + strings.Repeat("8", 64)
	second := "sha256:" + strings.Repeat("0", 64)
	r := &runtime.CheckResult{Check: "cfg", Seq: 4, Artifacts: []string{first, second}}
	v, err := wp8CheckResult(r, "cfg")
	if err != nil || v == nil || v.CheckID != "cfg" || len(v.ArtifactHashes) != 2 || v.ArtifactHashes[0] != first || v.ArtifactHashes[1] != second {
		t.Fatalf("check result: %+v %v", v, err)
	}
	if v, err := wp8CheckResult(r, "other"); v != nil || hostapi.CodeOf(err) != hostapi.CodeInternal {
		t.Fatalf("foreign result: %+v %v", v, err)
	}
	r.Artifacts = []string{"/private/test/raw-artifact"}
	if v, err := wp8CheckResult(r, "cfg"); v != nil || err == nil || strings.Contains(err.Error(), "raw-artifact") {
		t.Fatalf("unsafe result: %+v %v", v, err)
	}
}
