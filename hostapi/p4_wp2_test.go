package hostapi_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// Only request-side constraints are closed. Future response enums stay open.
func wp2Constraint(name, property string) map[string]any {
	enum := func(values ...string) map[string]any {
		return map[string]any{"type": "string", "enum": values}
	}
	switch name + "." + property {
	case "DebugDAPControlAndWaitRequest.action":
		return enum("configure", "continue", "pause", "step_over", "step_into", "step_out", "stop")
	case "DebugDAPTakeoverRequest.owner":
		return enum("human", "agent")
	case "DebugDAPInspectRequest.kind":
		return enum("threads", "stackTrace", "scopes", "variables")
	case "DebugAgentControlRequest.action":
		return enum("pause", "continue", "step_agent", "step_model", "step_tool", "step_turn", "breakpoints", "cancel")
	case "AgentDebugStartIntent.mode":
		return enum("interactive", "non_interactive")
	case "AgentDebugBreakpointSpec.event":
		return enum("BeforeModelCall", "AfterModelCall", "BeforeToolCall", "AfterToolCall", "ToolFailure", "PermissionDenied", "BeforeSubagentStart", "AfterSubagentEnd", "WorkflowTransition", "BeforeDelivery")
	case "MCPConfigScopeGetRequest.scopeKind":
		return enum("global", "workspace", "effective")
	case "MCPConfigRecordUpsertRequest.scopeKind", "MCPConfigRecordDeleteRequest.scopeKind":
		return enum("global", "workspace")
	case "DebugDAPRef.controlEpoch", "DebugDAPInspectRequest.stopEpoch", "DebugDAPEvaluateRequest.stopEpoch",
		"DebugAgentControlRequest.revision", "PluginsDeclarativeDataRequest.pluginInstanceGeneration",
		"PluginsDeclarativeActionRequest.pluginInstanceGeneration", "MCPLiveRefreshToolsRequest.expectedInstanceGeneration",
		"MCPLiveStopRequest.expectedInstanceGeneration":
		return map[string]any{"type": "string", "pattern": "^[1-9][0-9]{0,19}$"}
	case "DebugDAPOutputRequest.offset":
		return map[string]any{"type": "string", "pattern": "^(0|[1-9][0-9]{0,19})$"}
	case "DebugDAPControlAndWaitRequest.timeoutMs":
		return map[string]any{"type": "integer", "minimum": 0, "maximum": 30000}
	case "PluginsDeclarativeDataRequest.limit", "SessionImportListRequest.limit":
		return map[string]any{"type": "integer", "minimum": 0, "maximum": hostapi.MaxPageItems}
	}
	return nil
}

func TestP4WP2Contract(t *testing.T) {
	// Hash the exact d4768660 catalog prefix, not a list rebuilt from the new catalog.
	catalog := hostapi.Catalog()
	if len(catalog) != 208 {
		t.Fatalf("catalog size: %d", len(catalog))
	}
	prefix, err := json.Marshal(catalog[:115])
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(prefix)) != "86a0d882ced2b8a19f2113edd2fb31105aa48cd4ed72ce5088f976adf6be97d6" {
		t.Fatal("SubWP1 catalog prefix changed")
	}
	names := strings.Fields(`
debug.dap.host debug.dap.discovery.set debug.dap.grant.set debug.dap.state debug.dap.start
debug.dap.controlAndWait debug.dap.stop debug.dap.takeover debug.dap.breakpoints.set
debug.dap.exceptionBreakpoints.set debug.dap.inspect debug.dap.evaluate debug.dap.output
debug.agent.start debug.agent.snapshot debug.agent.control debug.agent.watch
plugins.runtime.status plugins.declarative.catalog plugins.declarative.data plugins.declarative.action
mcp.config.scope.get mcp.config.record.upsert mcp.config.record.delete
mcp.live.statuses mcp.live.tools mcp.live.refreshTools mcp.live.start mcp.live.stop
sessions.import.sources sessions.import.list sessions.import.preview sessions.import.commit`)
	for i, row := range catalog[115:148] {
		kind, mutation := hostapi.KindCommand, hostapi.MutationDurableReceipt
		switch i + 1 {
		case 1, 4, 11, 15, 18, 19, 20, 22, 25, 26, 30, 31, 32:
			kind, mutation = hostapi.KindQuery, hostapi.MutationNone
		case 2, 23, 24:
			mutation = hostapi.MutationGlobalControl
		case 13, 17:
			kind, mutation = hostapi.KindStream, hostapi.MutationNone
		}
		spec, ok := hostapi.LookupIPCMethod(row.Name)
		if row.Name != names[i] || row.Kind != kind || row.Since != "1.6" || !hostapi.IsV16WP2Method(row.Name) ||
			hostapi.MethodAvailableAt(row, 5) || !hostapi.MethodAvailableAt(row, 6) ||
			!hostapi.IsDaemonOnlyCapability(row.Capability) || !ok || spec.Exposure != hostapi.ExposureIPC ||
			spec.Mutation != mutation || spec.RequiresCommandID != (kind == hostapi.KindCommand) ||
			(kind == hostapi.KindCommand && !row.Idempotent) {
			t.Errorf("row %d: %+v, IPC %+v", i+1, row, spec)
		}
	}
	frozen := map[string]string{
		"v1":   "c9bacccc56aef194f22aaeda2197820c1b5f7a082376186c252f9b922a33e909",
		"v1.1": "8bef9f204d8df2c5317e5c3d147152e19acdafce8c930a60983e422e4ee92e9b",
		"v1.2": "3f45cac9a5d71ac5e79d37414b1e9ee36898bc407c9896c78ff8e14c8e3b3980",
		"v1.3": "2b089475dd31e988eb2bf3cfab4d444c9b2db2234e7f1fa302da867554c004f7",
		"v1.4": "7029f25db2df4f0700999709527e492ddbfa6f94fdaaa373e386a78e7d5a44be",
		"v1.5": "1d35d3b2cbcbc1bf1007b7aa1acdaa8540f3f634053f00b5959924e8398439cf",
	}
	for version, want := range frozen {
		data, err := os.ReadFile("schema/host-api-" + version + ".json")
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != want {
			t.Errorf("frozen schema %s drifted: %v", version, err)
		}
	}
	unsupported := hostapi.UnsupportedCapabilities()
	if len(unsupported) != 2 || hostapi.LegacyV17Reason(hostapi.CapTaskStateEdit) == "" || unsupported[hostapi.CapCognitive] == "" ||
		unsupported[hostapi.CapQuarantineRestore] == "" {
		t.Fatal("unsupported capability frontier changed")
	}
	explicit := slices.DeleteFunc(hostapi.SupportedCapabilities(), func(s string) bool { return !hostapi.IsV16ExplicitCapability(s) })
	if len(explicit) != 18+7 {
		t.Fatalf("explicit grants: %v", explicit)
	}
}
