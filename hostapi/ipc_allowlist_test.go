package hostapi_test

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// Amendment A3 & P2-ENG-02: Every method in Catalog() MUST have an explicit IPC classification.
// No daemon IPC router may auto-expose methods from Catalog().
func TestIPCAllowlistCoversEntireCatalog(t *testing.T) {
	cat := hostapi.Catalog()
	var existingTotal, existingIPC, existingExcluded, v13Total, v13IPC, v14Total, v14IPC, v15Reads, v15Commands, v16Reads, v16Commands int
	var wp2Reads, wp2Commands, wp2Global, wp3Reads, wp3Commands, v17Reads, v17Commands, v18Reads, v111Streams int
	var harnessQueries, harnessDecisions, botQueries, botCommands, goalQueries, goalCommands int
	var sentinelQueries, sentinelCommands, v120Queries, v120Commands, v121Queries, v121Commands int
	seen := map[string]bool{}
	for _, m := range cat {
		if seen[m.Name] {
			t.Fatalf("duplicate catalog method %q", m.Name)
		}
		seen[m.Name] = true
		spec, ok := hostapi.LookupIPCMethod(m.Name)
		if !ok {
			t.Fatalf("catalog method %q has no explicit A3 IPC allowlist entry", m.Name)
		}
		if spec.Method != m.Name {
			t.Fatalf("spec mismatch: key %q has Method %q", m.Name, spec.Method)
		}
		if spec.Exposure != hostapi.ExposureIPC && spec.Exposure != hostapi.ExposureEmbeddedOnly {
			t.Fatalf("%s: invalid exposure %q", m.Name, spec.Exposure)
		}
		if m.Kind == hostapi.KindCommand && spec.Exposure == hostapi.ExposureIPC {
			if spec.Mutation == hostapi.MutationNone || !spec.RequiresCommandID {
				t.Fatalf("IPC command %s must classify a non-none MutationClass and RequiresCommandID=true (P2-ENG-02): %+v", m.Name, spec)
			}
		}
		if m.Since == "1.25" {
			query := m.Name == hostapi.MethodRosterList
			want := hostapi.MutationGlobalControl
			if query {
				want = hostapi.MutationNone
			}
			if !hostapi.IsRosterMethod(m.Name) || !hostapi.IsBotMethod(m.Name) || !hostapi.IsDispatchMethod(m.Name) || spec.Mutation != want || spec.RequiresCommandID == query || m.Idempotent != query || query != (m.Kind == hostapi.KindQuery) {
				t.Fatalf("1.25 receipt domain: %+v", m)
			}
		} else if m.Since == "1.24" {
			if !hostapi.IsBotMethod(m.Name) || !hostapi.IsDispatchMethod(m.Name) || spec.Mutation != hostapi.MutationGlobalControl || spec.Exposure != hostapi.ExposureIPC || !spec.RequiresCommandID || m.Kind != hostapi.KindCommand || m.Idempotent {
				t.Fatalf("1.24 receipt domain: %+v", m)
			}
		} else if m.Since == "1.23" {
			attached := m.Name == hostapi.MethodHubRespawnDriftedTask || m.Name == hostapi.MethodWorktreesDispatchHolds || m.Name == hostapi.MethodWorktreesResolveDispatchHold
			query := m.Name == hostapi.MethodDelegationList || m.Name == hostapi.MethodWorktreesDispatchHolds
			want := hostapi.MutationGlobalControl
			if query {
				want = hostapi.MutationNone
			} else if attached {
				want = hostapi.MutationDurableReceipt
			}
			if hostapi.IsBotMethod(m.Name) == attached || hostapi.IsV17Method(m.Name) != attached || spec.Mutation != want || spec.Exposure != hostapi.ExposureIPC || spec.RequiresCommandID == query || query != (m.Kind == hostapi.KindQuery) || m.Idempotent != query {
				t.Fatalf("1.23 receipt domain: %+v", m)
			}
		} else if m.Since == "1.22" {
			attached := m.Name == hostapi.MethodWorktreesPendingApply || m.Name == hostapi.MethodWorktreesVerifyAndApply || m.Name == hostapi.MethodWorktreesResolveApply
			query := m.Name == hostapi.MethodDispatchMerges || m.Name == hostapi.MethodWorktreesPendingApply
			want := hostapi.MutationGlobalControl
			if attached && !query {
				want = hostapi.MutationDurableReceipt
			} else if query {
				want = hostapi.MutationNone
			}
			if hostapi.IsBotMethod(m.Name) == attached || hostapi.IsV17Method(m.Name) != attached || hostapi.IsP4Method(m.Name) != attached ||
				hostapi.IsGoalMethod(m.Name) != (m.Name == hostapi.MethodGoalCreateDelivery) || hostapi.IsDispatchMethod(m.Name) != (!attached && m.Name != hostapi.MethodGoalCreateDelivery) ||
				!hostapi.IsDaemonOnlyCapability(m.Capability) || spec.Exposure != hostapi.ExposureIPC || spec.Mutation != want || spec.RequiresCommandID == query ||
				(m.Kind == hostapi.KindQuery) != query || (m.Kind == hostapi.KindCommand) == query || m.Idempotent != query {
				t.Fatalf("invalid 1.22 receipt domain or authority: %+v %+v", m, spec)
			}
		} else if m.Since == "1.21" {
			if !hostapi.IsBotMethod(m.Name) || !hostapi.IsBotCapability(m.Capability) || !hostapi.IsDaemonOnlyCapability(m.Capability) || spec.Exposure != hostapi.ExposureIPC || hostapi.MethodAvailableAt(m, 20) || !hostapi.MethodAvailableAt(m, 21) {
				t.Fatalf("invalid 1.21 Bot negotiation: %+v %+v", m, spec)
			}
			switch {
			case m.Kind == hostapi.KindQuery && spec.Mutation == hostapi.MutationNone && !spec.RequiresCommandID && m.Idempotent:
				v121Queries++
			case m.Kind == hostapi.KindCommand && spec.Mutation == hostapi.MutationGlobalControl && spec.RequiresCommandID && !m.Idempotent:
				v121Commands++
			default:
				t.Fatalf("invalid 1.21 Bot classification: %+v %+v", m, spec)
			}
		} else if m.Since == "1.20" {
			if !hostapi.IsBotMethod(m.Name) || !hostapi.IsBotCapability(m.Capability) || !hostapi.IsDaemonOnlyCapability(m.Capability) || spec.Exposure != hostapi.ExposureIPC || hostapi.MethodAvailableAt(m, 19) || !hostapi.MethodAvailableAt(m, 20) {
				t.Fatalf("invalid 1.20 Bot negotiation: %+v %+v", m, spec)
			}
			switch {
			case m.Kind == hostapi.KindQuery && spec.Mutation == hostapi.MutationNone && !spec.RequiresCommandID && m.Idempotent:
				v120Queries++
			case m.Kind == hostapi.KindCommand && spec.Mutation == hostapi.MutationGlobalControl && spec.RequiresCommandID && !m.Idempotent:
				v120Commands++
			default:
				t.Fatalf("invalid 1.20 Bot classification: %+v %+v", m, spec)
			}
		} else if m.Since == "1.19" {
			if m.Name != hostapi.MethodHarnessCatalog || m.Capability != hostapi.CapExternalHarness || !hostapi.IsDaemonOnlyCapability(m.Capability) || m.Kind != hostapi.KindQuery || !m.Idempotent || spec.Exposure != hostapi.ExposureIPC || spec.Mutation != hostapi.MutationNone || spec.RequiresCommandID || hostapi.MethodAvailableAt(m, 18) || !hostapi.MethodAvailableAt(m, 19) {
				t.Fatalf("invalid 1.19 catalog classification: %+v %+v", m, spec)
			}
		} else if m.Since == "1.18" {
			want := hostapi.MutationNone
			if m.Name == hostapi.MethodDispatchAnswerPermission {
				want = hostapi.MutationLivePermission
			} else if m.Kind == hostapi.KindCommand {
				want = hostapi.MutationGlobalControl
			}
			if !hostapi.IsDispatchMethod(m.Name) || !hostapi.IsBotMethod(m.Name) || !hostapi.IsDispatchCapability(m.Capability) || !hostapi.IsDaemonOnlyCapability(m.Capability) || spec.Exposure != hostapi.ExposureIPC || spec.Mutation != want || spec.RequiresCommandID != (m.Kind == hostapi.KindCommand) || m.Idempotent != (m.Kind == hostapi.KindQuery) || hostapi.MethodAvailableAt(m, 17) || !hostapi.MethodAvailableAt(m, 18) {
				t.Fatalf("dispatch exposure: %+v %+v", m, spec)
			}
		} else if m.Since == "1.17" {
			if !hostapi.IsSentinelMethod(m.Name) || !hostapi.IsBotMethod(m.Name) || !hostapi.IsSentinelCapability(m.Capability) || !hostapi.IsBotCapability(m.Capability) || !hostapi.IsDaemonOnlyCapability(m.Capability) || spec.Exposure != hostapi.ExposureIPC || hostapi.MethodAvailableAt(m, 16) || !hostapi.MethodAvailableAt(m, 17) {
				t.Fatalf("invalid Sentinel negotiation: %+v %+v", m, spec)
			}
			switch {
			case m.Kind == hostapi.KindQuery && spec.Mutation == hostapi.MutationNone && !spec.RequiresCommandID && m.Idempotent:
				sentinelQueries++
			case m.Kind == hostapi.KindCommand && spec.Mutation == hostapi.MutationGlobalControl && spec.RequiresCommandID && !m.Idempotent && m.Response == "SentinelResult":
				sentinelCommands++
			default:
				t.Fatalf("invalid Sentinel classification: %+v %+v", m, spec)
			}
		} else if m.Since == "1.16" {
			if !hostapi.IsGoalMethod(m.Name) || !hostapi.IsBotMethod(m.Name) || !hostapi.IsGoalCapability(m.Capability) || !hostapi.IsBotCapability(m.Capability) || !hostapi.IsDaemonOnlyCapability(m.Capability) || spec.Exposure != hostapi.ExposureIPC || hostapi.MethodAvailableAt(m, 15) || !hostapi.MethodAvailableAt(m, 16) {
				t.Fatalf("invalid goal negotiation: %+v %+v", m, spec)
			}
			switch {
			case m.Kind == hostapi.KindQuery && spec.Mutation == hostapi.MutationNone && !spec.RequiresCommandID && m.Idempotent && m.Capability == hostapi.CapGoalInspect:
				goalQueries++
			case m.Kind == hostapi.KindCommand && spec.Mutation == hostapi.MutationGlobalControl && spec.RequiresCommandID && !m.Idempotent && m.Response == "GoalResult":
				want := hostapi.CapGoalManage
				switch m.Name {
				case hostapi.MethodGoalAuthorize, hostapi.MethodGoalBudgetUpdate, hostapi.MethodGoalEffectResolve:
					want = hostapi.CapGoalAuthorize
				}
				if m.Capability != want {
					t.Fatalf("%s requires %s, got %s", m.Name, want, m.Capability)
				}
				goalCommands++
			default:
				t.Fatalf("invalid goal classification: %+v %+v", m, spec)
			}
		} else if m.Since == "1.15" {
			if hostapi.IsGoalMethod(m.Name) || hostapi.IsGoalCapability(m.Capability) {
				t.Fatalf("1.15 bot operation reclassified as a goal: %+v", m)
			}
			if !hostapi.IsBotMethod(m.Name) || !hostapi.IsBotCapability(m.Capability) || !hostapi.IsDaemonOnlyCapability(m.Capability) || spec.Exposure != hostapi.ExposureIPC || hostapi.MethodAvailableAt(m, 14) || !hostapi.MethodAvailableAt(m, 15) {
				t.Fatalf("invalid bot negotiation: %+v %+v", m, spec)
			}
			switch {
			case m.Kind == hostapi.KindQuery && spec.Mutation == hostapi.MutationNone && !spec.RequiresCommandID:
				botQueries++
			case m.Kind == hostapi.KindCommand && spec.Mutation == hostapi.MutationGlobalControl && spec.RequiresCommandID:
				botCommands++
			default:
				t.Fatalf("invalid bot classification: %+v", spec)
			}
		} else if m.Since == "1.14" {
			if (m.Name != hostapi.MethodGitHistory && m.Name != hostapi.MethodGitCommitDetail) || m.Capability != hostapi.CapGitHistory || m.Kind != hostapi.KindQuery || spec.Exposure != hostapi.ExposureIPC || spec.Mutation != hostapi.MutationNone || spec.RequiresCommandID || hostapi.MethodAvailableAt(m, 13) || !hostapi.MethodAvailableAt(m, 14) {
				t.Fatalf("invalid 1.14 history classification: %+v %+v", m, spec)
			}
		} else if m.Since == "1.12" {
			if m.Name != hostapi.MethodListHarnesses || m.Capability != hostapi.CapExternalHarness || m.Kind != hostapi.KindQuery || spec.Exposure != hostapi.ExposureIPC || spec.Mutation != hostapi.MutationNone || spec.RequiresCommandID || hostapi.MethodAvailableAt(m, 11) || !hostapi.MethodAvailableAt(m, 12) {
				t.Fatalf("invalid 1.12 registry classification: %+v %+v", m, spec)
			}
		} else if m.Since == "1.11" {
			if m.Kind != hostapi.KindStream || spec.Exposure != hostapi.ExposureIPC || spec.Mutation != hostapi.MutationNone || spec.RequiresCommandID {
				t.Errorf("invalid 1.11 classification: %+v", spec)
			}
			v111Streams++
		} else if m.Since == "1.10" {
			if spec.Exposure != hostapi.ExposureIPC || m.Capability != hostapi.CapExternalHarness || !hostapi.IsDaemonOnlyCapability(m.Capability) || hostapi.MethodAvailableAt(m, 9) || !hostapi.MethodAvailableAt(m, 10) {
				t.Fatalf("invalid harness negotiation: %+v", m)
			}
			switch {
			case m.Kind == hostapi.KindQuery && spec.Mutation == hostapi.MutationNone && !spec.RequiresCommandID:
				harnessQueries++
			case m.Name == hostapi.MethodAnswerHarnessPermission && m.Kind == hostapi.KindCommand && spec.Mutation == hostapi.MutationLivePermission && spec.RequiresCommandID && !m.Idempotent:
				harnessDecisions++
			default:
				t.Fatalf("invalid harness classification: %+v", spec)
			}
		} else if m.Since == "1.8" {
			// A probe request may carry an unsaved key, so it must never become a receipted command.
			if m.Kind != hostapi.KindQuery || spec.Exposure != hostapi.ExposureIPC || spec.Mutation != hostapi.MutationNone || spec.RequiresCommandID || !hostapi.IsDaemonOnlyCapability(m.Capability) {
				t.Errorf("invalid 1.8 classification: %+v", spec)
			}
			v18Reads++
		} else if m.Since == "1.7" {
			if spec.Exposure != hostapi.ExposureIPC {
				t.Errorf("1.7 method not exposed: %s", m.Name)
			}
			switch {
			case m.Kind == hostapi.KindQuery && spec.Mutation == hostapi.MutationNone && !spec.RequiresCommandID:
				v17Reads++
			case m.Kind == hostapi.KindCommand && spec.Mutation == hostapi.MutationDurableReceipt && spec.RequiresCommandID:
				v17Commands++
			default:
				t.Errorf("invalid 1.7 classification: %+v", spec)
			}
		} else if m.Since == "1.6" {
			if spec.Exposure != hostapi.ExposureIPC {
				t.Fatalf("1.6 method not exposed: %s", m.Name)
			}
			if !hostapi.IsDaemonOnlyCapability(m.Capability) {
				t.Fatalf("1.6 method %s capability %s must be daemon-only", m.Name, m.Capability)
			}
			wp2 := hostapi.IsV16WP2Method(m.Name)
			global := m.Name == hostapi.MethodDebugDAPDiscoverySet || m.Name == hostapi.MethodMCPConfigRecordUpsert || m.Name == hostapi.MethodMCPConfigRecordDelete
			switch {
			case global:
				if !wp2 || m.Kind != hostapi.KindCommand || spec.Mutation != hostapi.MutationGlobalControl || !spec.RequiresCommandID {
					t.Fatalf("invalid 1.6 global command: %+v", spec)
				}
				wp2Global++
			case (m.Kind == hostapi.KindQuery || m.Kind == hostapi.KindStream) && spec.Mutation == hostapi.MutationNone && !spec.RequiresCommandID:
				if wp2 {
					wp2Reads++
				} else if hostapi.IsV16WP3Method(m.Name) {
					wp3Reads++
				} else {
					v16Reads++
				}
			case m.Kind == hostapi.KindCommand && spec.Mutation == hostapi.MutationDurableReceipt && spec.RequiresCommandID:
				if wp2 {
					wp2Commands++
				} else if hostapi.IsV16WP3Method(m.Name) {
					wp3Commands++
				} else {
					v16Commands++
				}
			default:
				t.Fatalf("invalid 1.6 classification: %+v", spec)
			}
		} else if m.Since == "1.5" {
			if spec.Exposure != hostapi.ExposureIPC {
				t.Fatalf("1.5 method not exposed: %s", m.Name)
			}
			switch {
			case m.Kind == hostapi.KindQuery && spec.Mutation == hostapi.MutationNone && !spec.RequiresCommandID:
				v15Reads++
			case m.Kind == hostapi.KindCommand && spec.Mutation == hostapi.MutationDurableReceipt && spec.RequiresCommandID && hostapi.IsDaemonOnlyCapability(m.Capability):
				v15Commands++
			default:
				t.Fatalf("invalid 1.5 classification: %+v", spec)
			}
		} else if m.Since == "1.4" {
			v14Total++
			if spec.Exposure == hostapi.ExposureIPC {
				v14IPC++
			}
		} else if m.Since == "1.3" {
			v13Total++
			if spec.Exposure == hostapi.ExposureIPC {
				v13IPC++
			}
		} else {
			existingTotal++
			if spec.Exposure == hostapi.ExposureIPC {
				existingIPC++
			} else {
				existingExcluded++
			}
		}
	}
	if existingTotal != 46 || existingIPC != 39 || existingExcluded != 7 {
		t.Fatalf("existing method split=%d total (%d IPC, %d excluded), want 46 (39 IPC, 7 excluded)", existingTotal, existingIPC, existingExcluded)
	}
	if v13Total != 19 || v13IPC != 19 {
		t.Fatalf("v1.3 method split=%d total (%d IPC), want 19/19 (17 HP-P2 + 2 CR-19)", v13Total, v13IPC)
	}
	if v14Total != 5 || v14IPC != 5 {
		t.Fatalf("v1.4 method split=%d total (%d IPC), want 5/5 (4 WP5 + 1 WP7)", v14Total, v14IPC)
	}

	if harnessQueries != 2 || harnessDecisions != 1 {
		t.Fatalf("1.10 split %d/%d, want 2 queries / 1 live decision", harnessQueries, harnessDecisions)
	}
	if botQueries != 5 || botCommands != 7 {
		t.Fatalf("bot methods %d/%d, want 5 queries and 7 global commands", botQueries, botCommands)
	}
	if goalQueries != 8 || goalCommands != 9 {
		t.Fatalf("goal methods %d/%d, want 8 queries and 9 global commands", goalQueries, goalCommands)
	}
	if sentinelQueries != 11 || sentinelCommands != 12 {
		t.Fatalf("Sentinel methods %d/%d, want 11 queries and 12 global commands", sentinelQueries, sentinelCommands)
	}
	if v121Queries != 4 || v121Commands != 5 {
		t.Fatalf("1.21 methods %d/%d, want 4 queries and 5 global commands", v121Queries, v121Commands)
	}
	if v120Queries != 5 || v120Commands != 7 {
		t.Fatalf("1.20 Bot methods %d/%d, want 5 queries and 7 global commands", v120Queries, v120Commands)
	}
	if len(cat) != 46+19+5+32+13+33+29+29+2+3+1+1+2+12+17+23+18+1+12+9+8+8+1+5 || v111Streams != 1 || v18Reads != 2 || v15Reads != 27 || v15Commands != 5 {
		t.Fatalf("1.5 split %d/%d total %d", v15Reads, v15Commands, len(cat))
	}
	if v16Reads != 5 || v16Commands != 8 {
		t.Fatalf("1.6 split %d/%d, want 5 reads+streams / 8 commands", v16Reads, v16Commands)
	}
	if wp2Reads != 15 || wp2Commands != 15 || wp2Global != 3 {
		t.Fatalf("1.6 SubWP2 split %d/%d/%d, want 15 reads+streams / 15 workspace / 3 global commands", wp2Reads, wp2Commands, wp2Global)
	}
	if wp3Reads != 13 || wp3Commands != 16 {
		t.Fatalf("1.6 SubWP3 split %d/%d, want 13 reads / 16 commands", wp3Reads, wp3Commands)
	}
	if v17Reads != 9 || v17Commands != 20 {
		t.Fatalf("1.7 split %d/%d, want 9 queries / 20 commands", v17Reads, v17Commands)
	}
	wantExcluded := []string{
		hostapi.MethodSessionMessages,
		hostapi.MethodTaskState,
		hostapi.MethodQueryEvents,
		hostapi.MethodSubscribeEvents,
		hostapi.MethodStartExecution,
		hostapi.MethodCancelExecution,
		hostapi.MethodApproveChecks,
	}
	slices.Sort(wantExcluded)
	gotExcluded := make([]string, 0, len(wantExcluded))
	for _, m := range hostapi.EmbeddedOnlyMethods() {
		gotExcluded = append(gotExcluded, m.Name)
		if hostapi.IPCMethodAllowed(m.Name) {
			t.Fatalf("excluded method %s reported IPCMethodAllowed=true", m.Name)
		}
	}
	slices.Sort(gotExcluded)
	if !slices.Equal(gotExcluded, wantExcluded) {
		t.Fatalf("embedded-only excluded methods=%v, want %v", gotExcluded, wantExcluded)
	}

	allowed := hostapi.IPCAllowlist()
	for _, m := range allowed {
		if !hostapi.IPCMethodAllowed(m.Name) || !seen[m.Name] {
			t.Fatalf("unexpected method in IPCAllowlist: %s", m.Name)
		}
	}
	// Unknown method fails closed.
	if hostapi.IPCMethodAllowed("future.unknown") {
		t.Fatal("unknown method reported IPCMethodAllowed=true")
	}
}

// Older clients must retain the exact pre-Goal catalog, including the order
// and the request/result contracts of their existing Bot operations.
func TestGoalCatalogPreservesBotWirePrefix(t *testing.T) {
	raw, err := os.ReadFile("schema/host-api-v1.15.json")
	if err != nil {
		t.Fatal(err)
	}
	var frozen struct {
		Methods []hostapi.Method `json:"methods"`
	}
	if err := json.Unmarshal(raw, &frozen); err != nil {
		t.Fatal(err)
	}
	catalog := hostapi.Catalog()
	n := len(frozen.Methods)
	if n == 0 || len(catalog) <= n || !slices.Equal(frozen.Methods, catalog[:n]) || !hostapi.IsGoalMethod(catalog[n].Name) {
		t.Fatal("goal operations must append to the frozen 1.15 method catalog")
	}
	if hostapi.WireProtocolVersion != "1.0" {
		t.Fatal("goal negotiation changed the IPC wire protocol")
	}
}

func TestQuarantineCatalogIsReadOnly(t *testing.T) {
	for _, name := range []string{hostapi.MethodQuarantineList, hostapi.MethodQuarantineInspect} {
		method, ok := hostapi.LookupMethod(name)
		if !ok || method.Kind != hostapi.KindQuery || method.Since != "1.3" || method.Capability != hostapi.CapQuarantineRead {
			t.Errorf("%s is not a v1.3 vault query: %+v", name, method)
		}
		spec, ok := hostapi.LookupIPCMethod(name)
		if !ok || spec.Exposure != hostapi.ExposureIPC || spec.Mutation != hostapi.MutationNone || spec.RequiresCommandID {
			t.Errorf("%s is not a read-only IPC route: %+v", name, spec)
		}
	}
	if _, ok := hostapi.LookupMethod(hostapi.MethodQuarantineRestore); ok {
		t.Fatal("quarantine restore must not be a catalog method")
	}
	if _, ok := hostapi.LookupIPCMethod(hostapi.MethodQuarantineRestore); ok {
		t.Fatal("quarantine restore must not be an IPC route")
	}
	_, unsupported := hostapi.UnsupportedCapabilities()[hostapi.CapQuarantineRestore]
	if !unsupported || slices.Contains(hostapi.SupportedCapabilities(), hostapi.CapQuarantineRestore) {
		t.Fatal("quarantine restore must be advertised exclusively as unsupported")
	}
}

func TestMethodAvailableAt(t *testing.T) {
	for _, test := range []struct {
		since string
		minor int
		want  bool
	}{
		{"1.0", 0, true},
		{"1.1", 1, true},
		{"1.2", 2, true},
		{"1.3", 2, false},
		{"1.3", 3, true},
		{"1.0", 3, true},
		{"1.0", -1, false},
		{"2.0", 3, false},
		{"", 3, false},
		{"1.3.0", 3, false},
	} {
		if got := hostapi.MethodAvailableAt(hostapi.Method{Since: test.since}, test.minor); got != test.want {
			t.Errorf("MethodAvailableAt(since=%q, minor=%d) = %t, want %t", test.since, test.minor, got, test.want)
		}
	}
}

// SOL-P2-CONS-02 / NEON-P2-CONSOL-01: the capabilities Host API 1.3 added are exactly the 1.3 schema
// names that no frozen 1.0, 1.1 or 1.2 schema lists (as supported or unsupported). Every handshake
// transport filters 1.0-1.2 offers with IsV13AddedCapability, so a capability added in 1.3 and
// missing here would leak into a frozen negotiation.
func TestV13AddedCapabilitiesMatchFrozenSchemas(t *testing.T) {
	frozen := map[string]bool{}
	for _, path := range []string{schemaPath, schemaV11Path, schemaV12Path} {
		for _, name := range schemaCapabilityNames(t, path) {
			frozen[name] = true
		}
	}
	current := schemaCapabilityNames(t, schemaV13Path)
	added := 0
	for _, name := range current {
		if got, want := hostapi.IsV13AddedCapability(name), !frozen[name]; got != want {
			t.Errorf("IsV13AddedCapability(%q) = %v, want %v", name, got, want)
		}
		if !frozen[name] {
			added++
		}
	}
	if !slices.Contains(current, hostapi.CapReceiptsAcknowledge) || !hostapi.IsV13AddedCapability(hostapi.CapReceiptsAcknowledge) {
		t.Fatalf("%s is a Host API 1.3 addition", hostapi.CapReceiptsAcknowledge)
	}
	if added == 0 {
		t.Fatal("the 1.3 schema adds no capability: the schema files were not read")
	}
	if hostapi.IsV13AddedCapability("future.unknown.v1") {
		t.Fatal("an unknown capability is not a 1.3 addition")
	}
}

func TestV14AddedCapabilitiesMatchFrozenSchemas(t *testing.T) {
	frozen := map[string]bool{}
	for _, path := range []string{schemaPath, schemaV11Path, schemaV12Path, schemaV13Path} {
		for _, name := range schemaCapabilityNames(t, path) {
			frozen[name] = true
		}
	}
	current := schemaCapabilityNames(t, schemaV14Path)
	added := 0
	for _, name := range current {
		if got, want := hostapi.IsV14AddedCapability(name), !frozen[name]; got != want {
			t.Errorf("IsV14AddedCapability(%q) = %v, want %v", name, got, want)
		}
		if !frozen[name] {
			added++
		}
	}
	if added != 2 {
		t.Fatalf("expected 2 new 1.4 capabilities (CapFilesWriteLease, CapGitDiffPair), got %d", added)
	}
	if hostapi.IsV14AddedCapability(hostapi.CapFilesWriteCAS) {
		t.Fatalf("%s was listed in frozen 1.0..1.3 schemas and must not be filtered out as a 1.4-only addition", hostapi.CapFilesWriteCAS)
	}
	if hostapi.IsV14AddedCapability("future.unknown.v1") {
		t.Fatal("an unknown capability is not a 1.4 addition")
	}
}

func schemaCapabilityNames(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Capabilities struct {
			Supported   []string `json:"supported"`
			Unsupported []struct {
				Name string `json:"name"`
			} `json:"unsupported"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	names := slices.Clone(doc.Capabilities.Supported)
	for _, u := range doc.Capabilities.Unsupported {
		names = append(names, u.Name)
	}
	if len(names) == 0 {
		t.Fatalf("%s lists no capability", path)
	}
	return names
}
