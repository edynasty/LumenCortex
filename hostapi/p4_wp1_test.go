package hostapi_test

import (
	"encoding/json"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// TestP4WP1CatalogShape proves the 13-method 1.6 catalog shape, kinds, since versions and daemon
// exposure classification.
func TestP4WP1CatalogShape(t *testing.T) {
	methods := []string{
		hostapi.MethodTerminalList, hostapi.MethodTerminalStart, hostapi.MethodTerminalControl,
		hostapi.MethodTerminalWrite, hostapi.MethodTerminalResize, hostapi.MethodTerminalClose,
		hostapi.MethodTerminalOutput, hostapi.MethodLSPStatus, hostapi.MethodLSPStart,
		hostapi.MethodLSPStop, hostapi.MethodLSPSyncDisk, hostapi.MethodLSPDiagnostics, hostapi.MethodLSPWatch,
	}
	if len(methods) != 13 {
		t.Fatalf("method count %d", len(methods))
	}
	for _, name := range methods {
		m, ok := hostapi.LookupMethod(name)
		if !ok {
			t.Fatalf("%s not in catalog", name)
		}
		if m.Since != "1.6" {
			t.Fatalf("%s since=%s", name, m.Since)
		}
		if !hostapi.IsV16Method(name) {
			t.Fatalf("%s not a v16 method", name)
		}
		if !hostapi.IsDaemonOnlyCapability(m.Capability) {
			t.Fatalf("%s capability %s not daemon-only", name, m.Capability)
		}
		spec, ok := hostapi.LookupIPCMethod(name)
		if !ok {
			t.Fatalf("%s not IPC-exposed", name)
		}
		switch m.Kind {
		case hostapi.KindCommand:
			if !spec.RequiresCommandID {
				t.Fatalf("%s command does not require durable command identity", name)
			}
		case hostapi.KindStream:
			if name != hostapi.MethodTerminalOutput && name != hostapi.MethodLSPWatch {
				t.Fatalf("unexpected stream %s", name)
			}
		}
	}
	// The original 13 rows must still precede all SubWP2 additions.
	catalog := hostapi.Catalog()
	if got := len(catalog); got != 148 {
		t.Fatalf("catalog size %d, want 148", got)
	}
	for i, name := range methods {
		if catalog[102+i].Name != name {
			t.Fatalf("unexpected method at %d: %s", 102+i, catalog[102+i].Name)
		}
	}
}

// TestP4WP1ConjunctionBuilder proves the shared conjunction builder rows: primary capability
// first, workspace/daemon base everywhere, files.read for disk-touching rows, receipts+execution
// for commands.
func TestP4WP1ConjunctionBuilder(t *testing.T) {
	has := func(caps []string, want string) bool {
		for _, c := range caps {
			if c == want {
				return true
			}
		}
		return false
	}
	// terminal.write: control+attach, base, durable+execution for command.
	caps := hostapi.V16RequiredCapabilities(hostapi.MethodTerminalWrite, true)
	for _, want := range []string{hostapi.CapTerminalControl, hostapi.CapTerminalAttach, hostapi.CapWorkspace, hostapi.CapDaemonDetach, hostapi.CapSessionsRead, hostapi.CapReceiptsDurable, hostapi.CapExecutionRead} {
		if !has(caps, want) {
			t.Fatalf("terminal.write missing %s: %v", want, caps)
		}
	}
	if caps[0] != hostapi.CapTerminalControl {
		t.Fatalf("primary not first: %v", caps)
	}
	// T never implies start authority.
	if has(caps, hostapi.CapTerminalStart) {
		t.Fatalf("write row leaks start: %v", caps)
	}
	// syncDisk adds files.read.
	caps = hostapi.V16RequiredCapabilities(hostapi.MethodLSPSyncDisk, false)
	if !has(caps, hostapi.CapFilesRead) {
		t.Fatalf("syncDisk missing files.read: %v", caps)
	}
	// status never carries files.read.
	caps = hostapi.V16RequiredCapabilities(hostapi.MethodLSPStatus, false)
	if has(caps, hostapi.CapFilesRead) {
		t.Fatalf("status leaks files.read: %v", caps)
	}
	// IsV16Added/Explicit classification.
	if !hostapi.IsV16AddedCapability(hostapi.CapTerminalStart) || hostapi.IsV16AddedCapability(hostapi.CapTerminalAttach) {
		t.Fatal("added-capability classification wrong")
	}
	if !hostapi.IsV16ExplicitCapability(hostapi.CapLSP) || !hostapi.IsV16ExplicitCapability(hostapi.CapLSPManage) {
		t.Fatal("explicit-capability classification wrong")
	}
}

// TestP4WP1WireValidation proves the wire validators reject the exact adversarial shapes.
func TestP4WP1WireValidation(t *testing.T) {
	// ids: whitespace, controls, separators, oversize rejected.
	for _, bad := range []string{"", "has space", "a/b", "a\\b", "\x01x", string(make([]byte, 200))} {
		if hostapi.ValidP4ID(bad) {
			t.Fatalf("id %q accepted", bad)
		}
	}
	if !hostapi.ValidP4ID("serverinstanceid_1") {
		t.Fatal("valid id rejected")
	}
	// dec: canonical form only.
	if hostapi.ValidP4Dec("01") || hostapi.ValidP4Dec("-1") || hostapi.ValidP4Dec("1x") || hostapi.ValidP4Dec("") {
		t.Fatal("non-canonical dec accepted")
	}
	if !hostapi.ValidP4Dec("0") || !hostapi.ValidP4Dec("18446744073709551615") {
		t.Fatal("canonical dec rejected")
	}
	if hostapi.ValidP4Dec("18446744073709551616") {
		t.Fatal("overflowing dec accepted")
	}
	// pos excludes zero.
	if hostapi.ValidP4Pos("0") || !hostapi.ValidP4Pos("1") {
		t.Fatal("pos validation wrong")
	}
	// digest shape.
	if !hostapi.ValidP4Digest("sha256:" + "0000000000000000000000000000000000000000000000000000000000000000") {
		t.Fatal("valid digest rejected")
	}
	if hostapi.ValidP4Digest("sha256:zzzz") || hostapi.ValidP4Digest("md5:00000000000000000000000000000000") {
		t.Fatal("bad digest accepted")
	}
	// relative path rules.
	for _, bad := range []string{"", "/abs", "a/../b", "..", "a/./b", "a\\b", "C:/x", "a\x00b"} {
		if hostapi.ValidP4RelativePath(bad) {
			t.Fatalf("path %q accepted", bad)
		}
	}
	if !hostapi.ValidP4RelativePath("sub/dir/file.go") {
		t.Fatal("valid path rejected")
	}
	// base64 strict padded.
	if !hostapi.ValidP4Base64("AAE=") || hostapi.ValidP4Base64("AAE") || hostapi.ValidP4Base64("not-b64!!!") {
		t.Fatal("base64 validation wrong")
	}
	// DTO field preservation round trip: unknown fields never silently accepted by strict decode
	// is covered server-side; here the request encodes exactly the spec shape.
	var req hostapi.TerminalStartRequest
	if err := json.Unmarshal([]byte(`{"scope":{"workspaceId":"w"},"attachmentId":"a","cols":80,"rows":24}`), &req); err != nil {
		t.Fatal(err)
	}
	if req.Cols != 80 || req.Rows != 24 {
		t.Fatalf("decode: %+v", req)
	}
}
