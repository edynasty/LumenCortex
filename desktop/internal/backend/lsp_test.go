package backend

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// Through a real daemon: the status call lists the workspace's whole catalogue, in Core's order, and
// starts none of it.
func TestLSPStatusListsTheWorkspaceCatalogueWithoutStartingIt(t *testing.T) {
	useConfigDir(t)
	r := openRuntime(t, canonicalDir(t))
	ctx := context.Background()

	got, err := r.LSPStatus(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	r.mu.RLock()
	h, a, err := r.daemonHostLocked()
	r.mu.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	core, err := h.client.LSPStatus(ctx, hostapi.LSPStatusRequest{Scope: daemonLSPScope(h, ""), AttachmentID: a.AttachmentID})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(core.Items) {
		t.Fatalf("listed %d servers, Core lists %d", len(got), len(core.Items))
	}
	for i, server := range got {
		if server.Language != core.Items[i].Language || server.Name != core.Items[i].Name {
			t.Fatalf("server %d = %+v, Core lists %+v", i, server, core.Items[i])
		}
		if (server.State != "stopped" && server.State != "unavailable") || server.PID != 0 || server.StartedAt != "" {
			t.Fatalf("a status call started %s: %+v", server.Language, server)
		}
	}
}

// Every server the Host lists must reach the page, in Core's order, with its timestamps as strings the
// page's Date parses and the field names the page reads.
func TestLSPServerStatusesCarriesEveryServer(t *testing.T) {
	started := time.Date(2026, 11, 25, 18, 4, 5, 123456789, time.FixedZone("CST", 8*3600))
	used := started.Add(90 * time.Second)
	got := daemonLSPServerStatuses([]hostapi.LSPServerView{
		{Language: "go", Name: "gopls", State: "idle", StartedAt: &started, LastUsedAt: &used},
		{Language: "typescript", Name: "typescript-language-server", State: "stopped"},
		{Language: "python", Name: "pyright", State: "unavailable", Reason: "server command not found: pyright-langserver"},
	})
	want := []LSPServerStatus{
		{Language: "go", Name: "gopls", State: "idle",
			StartedAt: "2026-11-25T10:04:05.123Z", LastUsedAt: "2026-11-25T10:05:35.123Z"},
		{Language: "typescript", Name: "typescript-language-server", State: "stopped"},
		{Language: "python", Name: "pyright", State: "unavailable",
			LastError: "server command not found: pyright-langserver"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("servers =\n%+v\nwant\n%+v", got, want)
	}

	raw, err := json.Marshal(got[0])
	if err != nil {
		t.Fatal(err)
	}
	const wire = `{"language":"go","name":"gopls","root":"","state":"idle",` +
		`"startedAt":"2026-11-25T10:04:05.123Z","lastUsedAt":"2026-11-25T10:05:35.123Z"}`
	if string(raw) != wire {
		t.Fatalf("wire form = %s, want %s", raw, wire)
	}
}

// A catalogue without servers is an empty list on the page, not null; a single server that has not
// started is one entry without a process id or times.
func TestLSPServerStatusesZeroAndOneServer(t *testing.T) {
	for _, tc := range []struct {
		name    string
		servers []hostapi.LSPServerView
		want    string
	}{
		{name: "nil", servers: nil, want: "[]"},
		{name: "empty", servers: []hostapi.LSPServerView{}, want: "[]"},
		{
			name:    "one stopped",
			servers: []hostapi.LSPServerView{{Language: "go", Name: "gopls", State: "stopped"}},
			want:    `[{"language":"go","name":"gopls","root":"","state":"stopped"}]`,
		},
	} {
		raw, err := json.Marshal(daemonLSPServerStatuses(tc.servers))
		if err != nil {
			t.Fatal(err)
		}
		if string(raw) != tc.want {
			t.Fatalf("%s: wire form = %s, want %s", tc.name, raw, tc.want)
		}
	}
}
