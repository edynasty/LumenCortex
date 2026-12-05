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
	if len(cat) != 63 {
		t.Fatalf("catalog size=%d, want 63 (46 existing + 17 v1.3)", len(cat))
	}

	var existingTotal, existingIPC, existingExcluded, v13Total, v13IPC int
	seen := map[string]bool{}
	for _, m := range cat {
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
		if m.Since == "1.3" {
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
	if v13Total != 17 || v13IPC != 17 {
		t.Fatalf("v1.3 method split=%d total (%d IPC), want 17/17", v13Total, v13IPC)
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

	// Verify IPCAllowlist() matches exactly 56 methods (39 existing + 17 v1.3) and excludes the 7 legacy ones.
	allowed := hostapi.IPCAllowlist()
	if len(allowed) != 56 {
		t.Fatalf("IPCAllowlist len=%d, want 56", len(allowed))
	}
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
