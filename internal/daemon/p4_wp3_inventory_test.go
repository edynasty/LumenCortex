package daemon

import (
	"encoding/json"
	"testing"

	"github.com/edynasty/LumenCortex/runtime"
)

// WP3's replacement inventory is internal. Workspace close and describe
// still expose exactly the v1.3 fields, including a non-null session array.
func TestP4WP3InventoryView(t *testing.T) {
	inv := runtime.HostResourceInventory{
		ActiveRunSessions: []string{"session-a", "session-b"}, ActiveJobs: 1, AdmittingJobs: 2,
		LSPServers: 3, MCPServers: 4, RunningPlugins: 5, ActiveDebugSessions: 6,
		LiveTerminals: 7, PendingTerminals: 8, HostLSPActive: 9,
		PausedDebugSessions: 2, ActiveAgentDebugSessions: 1, DisablingPlugins: 10,
		ActiveEvalKernels: 11, ActiveNotebookRuns: 12,
	}
	for _, tc := range []struct {
		inv  runtime.HostResourceInventory
		want string
	}{
		{inv, `{"activeRunSessions":["session-a","session-b"],"activeJobs":1,"admittingJobs":2,"lspServers":3,"mcpServers":4,"runningPlugins":5,"activeDebugSessions":6}`},
		{runtime.HostResourceInventory{}, `{"activeRunSessions":[],"activeJobs":0,"admittingJobs":0,"lspServers":0,"mcpServers":0,"runningPlugins":0,"activeDebugSessions":0}`},
	} {
		got, err := json.Marshal(toInventoryView(tc.inv))
		if err != nil || string(got) != tc.want {
			t.Fatalf("workspace inventory = %s, err = %v; want %s", got, err, tc.want)
		}
	}
}
