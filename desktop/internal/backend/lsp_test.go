package backend

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Through a real engine: the status call lists the workspace's whole catalogue, in Core's order, and
// starts none of it.
func TestLSPStatusListsTheWorkspaceCatalogueWithoutStartingIt(t *testing.T) {
	useConfigDir(t)
	r := openRuntime(t, canonicalDir(t))
	ctx := context.Background()

	got, err := r.LSPStatus(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	core, err := r.engine.LSPStatus(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(core) == 0 {
		t.Fatal("Core listed no language server for a workspace on the built-in catalogue")
	}
	if len(got) != len(core) {
		t.Fatalf("listed %d servers, Core lists %d", len(got), len(core))
	}
	for i, server := range got {
		if server.Language != core[i].Language || server.Root == "" || server.Root != core[i].Root {
			t.Fatalf("server %d = %+v, Core lists %s at %q", i, server, core[i].Language, core[i].Root)
		}
		if (server.State != "stopped" && server.State != "unavailable") || server.PID != 0 || server.StartedAt != "" {
			t.Fatalf("a status call started %s: %+v", server.Language, server)
		}
	}
}

// Core lists the workspace's whole catalogue. Every server must reach the page, in Core's order, with
// its timestamps as strings the page's Date parses and the field names the page reads.
func TestLSPServerStatusesCarriesEveryServer(t *testing.T) {
	started := time.Date(2026, 11, 25, 18, 4, 5, 123456789, time.FixedZone("CST", 8*3600))
	used := started.Add(90 * time.Second)
	got := lspServerStatuses([]lcx.LSPServerStatus{
		{Language: "go", Name: "gopls", Command: "gopls", Root: "/repo", State: "idle", PID: 4242,
			StartedAt: &started, LastUsedAt: &used},
		{Language: "typescript", Name: "typescript-language-server", Command: "typescript-language-server",
			Root: "/repo", State: "stopped"},
		{Language: "python", Name: "pyright", Command: "pyright-langserver", Root: "/repo", State: "unavailable",
			LastError: "server command not found: pyright-langserver"},
	})
	want := []LSPServerStatus{
		{Language: "go", Name: "gopls", Command: "gopls", Root: "/repo", State: "idle", PID: 4242,
			StartedAt: "2026-11-25T10:04:05.123Z", LastUsedAt: "2026-11-25T10:05:35.123Z"},
		{Language: "typescript", Name: "typescript-language-server", Command: "typescript-language-server",
			Root: "/repo", State: "stopped"},
		{Language: "python", Name: "pyright", Command: "pyright-langserver", Root: "/repo", State: "unavailable",
			LastError: "server command not found: pyright-langserver"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("servers =\n%+v\nwant\n%+v", got, want)
	}

	raw, err := json.Marshal(got[0])
	if err != nil {
		t.Fatal(err)
	}
	const wire = `{"language":"go","name":"gopls","command":"gopls","root":"/repo","state":"idle","pid":4242,` +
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
		servers []lcx.LSPServerStatus
		want    string
	}{
		{name: "nil", servers: nil, want: "[]"},
		{name: "empty", servers: []lcx.LSPServerStatus{}, want: "[]"},
		{
			name:    "one stopped",
			servers: []lcx.LSPServerStatus{{Language: "go", Name: "gopls", Command: "gopls", Root: "/repo", State: "stopped"}},
			want:    `[{"language":"go","name":"gopls","command":"gopls","root":"/repo","state":"stopped"}]`,
		},
	} {
		raw, err := json.Marshal(lspServerStatuses(tc.servers))
		if err != nil {
			t.Fatal(err)
		}
		if string(raw) != tc.want {
			t.Fatalf("%s: wire form = %s, want %s", tc.name, raw, tc.want)
		}
	}
}
