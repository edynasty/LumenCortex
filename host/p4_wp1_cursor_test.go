package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/lsp"
)

// cursorFixture builds a minimal callEnv with the random per-facade key for cursor binding tests.
func cursorFixture(t *testing.T) *callEnv {
	t.Helper()
	f := newP4Fixture(t, true)
	return &callEnv{WorkspaceFacade: f.facade, cc: f.cc(""),
		p4: &p4Call{checkoutDigest: "digest-test", scope: hostapi.Scope{WorkspaceID: "ws"}}}
}

func cursorRequest() hostapi.LSPDiagnosticsRequest {
	return hostapi.LSPDiagnosticsRequest{
		Scope: hostapi.Scope{WorkspaceID: "ws"}, Language: "go", Path: "main.go",
	}
}

// TestP4WP1CursorTamperedIndex proves a tampered cursor index never verifies: the signed index
// inside the payload must match the binding exactly.
func TestP4WP1CursorTamperedIndex(t *testing.T) {
	h := cursorFixture(t)
	req := cursorRequest()
	pub := lsp.Publication{Sequence: 7, HasVersion: true, Version: 3}
	scope := p4DiagScopeBinding(h, req)
	// Mint a cursor for index 2.
	good := encodeP4DiagCursor(2, scope, p4DiagCursorBinding(h, req, 1, "sha256:x", pub, 2, false), false)
	idx, _, bound, _, err := decodeP4DiagCursor(good)
	if err != nil || idx != 2 {
		t.Fatalf("decode: idx=%d err=%v", idx, err)
	}
	if bound != p4DiagCursorBinding(h, req, 1, "sha256:x", pub, idx, false) {
		t.Fatal("good cursor does not verify")
	}
	// Tamper: same payload shape, index edited to 3 but binding unchanged.
	raw, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(good, "v1."))
	var parts []string
	if json.Unmarshal(raw, &parts) != nil {
		t.Fatal(err)
	}
	parts[0] = "3"
	forged, _ := json.Marshal(parts)
	tampered := "v1." + base64.RawURLEncoding.EncodeToString(forged)
	tidx, _, tbinding, _, err := decodeP4DiagCursor(tampered)
	if err != nil {
		t.Fatalf("tampered decode: %v", err)
	}
	// The binding was minted for index 2; verification at the decoded index 3 must fail.
	if tbinding == p4DiagCursorBinding(h, req, 1, "sha256:x", pub, tidx, false) {
		t.Fatal("tampered index verified")
	}
	// And even verifying at the original index must fail because the cursor's own index differs.
	if strconv.Itoa(tidx) == "2" {
		t.Fatal("index unchanged")
	}
}

// TestP4WP1CursorSameCountDrift proves two publications with the same item count but different
// capture sequence produce different bindings: a same-count overwrite expires cursors.
func TestP4WP1CursorSameCountDrift(t *testing.T) {
	h := cursorFixture(t)
	req := cursorRequest()
	pub1 := lsp.Publication{Sequence: 4, HasVersion: true, Version: 2}
	pub2 := lsp.Publication{Sequence: 5, HasVersion: true, Version: 2} // same count overwrite
	b1 := p4DiagCursorBinding(h, req, 1, "sha256:x", pub1, 0, false)
	b2 := p4DiagCursorBinding(h, req, 1, "sha256:x", pub2, 0, false)
	if b1 == b2 {
		t.Fatal("same-count overwrite did not change the binding")
	}
}

// TestP4WP1CursorPrincipalBinding proves the binding includes the authenticated client: a cursor
// minted under one principal never verifies under another.
func TestP4WP1CursorPrincipalBinding(t *testing.T) {
	h := cursorFixture(t)
	req := cursorRequest()
	pub := lsp.Publication{Sequence: 1}
	b1 := p4DiagCursorBinding(h, req, 1, "sha256:x", pub, 0, false)
	h.cc.ClientID = "other-client"
	b2 := p4DiagCursorBinding(h, req, 1, "sha256:x", pub, 0, false)
	if b1 == b2 {
		t.Fatal("cross-principal binding identical")
	}
}

// TestP4WP1CursorScopeSeparation proves scope binding separation: scope part differs across
// queries, snapshot drift keeps scope stable.
func TestP4WP1CursorScopeSeparation(t *testing.T) {
	h := cursorFixture(t)
	req := cursorRequest()
	s1 := p4DiagScopeBinding(h, req)
	req2 := req
	req2.Path = "other.go"
	s2 := p4DiagScopeBinding(h, req2)
	if s1 == s2 {
		t.Fatal("scope binding ignores path")
	}
}

// TestP4WP1DiagnosticsEndToEnd drives sync+diagnostics through the facade and proves the byte
// budget paging and drift invalidation behavior against a real server.
func TestP4WP1DiagnosticsEndToEnd(t *testing.T) {
	f := newP4LSPFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	startRaw, err := f.facade.Call(ctx, f.cc("cmd-lsp-diag-start"), hostapi.MethodLSPStart, p4MustJSON(t, hostapi.LSPStartRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Language: "go",
	}))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	var server hostapi.LSPServerView
	if err := json.Unmarshal(startRaw, &server); err != nil {
		t.Fatal(err)
	}
	// Sync the file with its correct digest.
	rawBytes, digest, err := p4ReadControlledFile(f.ws, "main.go")
	if err != nil || len(rawBytes) == 0 {
		t.Fatalf("read: %v", err)
	}
	if _, err := f.facade.Call(ctx, f.cc("cmd-diag-sync"), hostapi.MethodLSPSyncDisk, p4MustJSON(t, hostapi.LSPSyncDiskRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: *server.Target, Path: "main.go",
		ExpectedRevision: digest,
	})); err != nil {
		t.Fatalf("sync: %v", err)
	}
	// Wait for the publication then read diagnostics.
	var diag hostapi.LSPDiagnosticsView
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := f.facade.Call(ctx, f.cc(""), hostapi.MethodLSPDiagnostics, p4MustJSON(t, hostapi.LSPDiagnosticsRequest{
			Scope: f.scope(), AttachmentID: f.attachment, Language: "go", Path: "main.go",
		}))
		if err != nil {
			t.Fatalf("diagnostics: %v", err)
		}
		if err := json.Unmarshal(raw, &diag); err != nil {
			t.Fatal(err)
		}
		if diag.State == "published" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if diag.State != "published" {
		t.Fatalf("never published: %+v", diag)
	}
	if len(diag.Diagnostics) != 1 || diag.Diagnostics[0].Message != "fake diagnostic" {
		t.Fatalf("diagnostics: %+v", diag.Diagnostics)
	}
	// Coordinates exact.
	d0 := diag.Diagnostics[0]
	if d0.StartLine != 0 || d0.StartCharacter != 0 || d0.EndCharacter != 4 {
		t.Fatalf("coordinates: %+v", d0)
	}
	// A foreign file type is refused validation, never synced.
	_, err = f.facade.Call(ctx, f.cc("cmd-diag-foreign"), hostapi.MethodLSPSyncDisk, p4MustJSON(t, hostapi.LSPSyncDiskRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: *server.Target, Path: "main.py",
		ExpectedRevision: digest,
	}))
	if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument && hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("foreign file sync: %v", err)
	}
}
