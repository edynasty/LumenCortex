package hostapi_test

import (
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
