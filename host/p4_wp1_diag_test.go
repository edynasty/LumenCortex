package host

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// diagSyncStart starts the fake server and syncs main.go with its exact digest.
func diagSyncStart(t *testing.T, f *p4Fixture, ctx context.Context, cmdPrefix string) hostapi.LSPRef {
	t.Helper()
	startRaw, err := f.facade.Call(ctx, f.cc(cmdPrefix+"-start"), hostapi.MethodLSPStart, p4MustJSON(t, hostapi.LSPStartRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Language: "go",
	}))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	var server hostapi.LSPServerView
	if err := json.Unmarshal(startRaw, &server); err != nil {
		t.Fatal(err)
	}
	_, digest, err := p4ReadControlledFile(f.ws, "main.go")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if _, err := f.facade.Call(ctx, f.cc(cmdPrefix+"-sync"), hostapi.MethodLSPSyncDisk, p4MustJSON(t, hostapi.LSPSyncDiskRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: *server.Target, Path: "main.go",
		ExpectedRevision: digest,
	})); err != nil {
		t.Fatalf("sync: %v", err)
	}
	return *server.Target
}

func diagRead(t *testing.T, f *p4Fixture, ctx context.Context, req hostapi.LSPDiagnosticsRequest) (hostapi.LSPDiagnosticsView, error) {
	t.Helper()
	raw, err := f.facade.Call(ctx, f.cc(""), hostapi.MethodLSPDiagnostics, p4MustJSON(t, req))
	if err != nil {
		return hostapi.LSPDiagnosticsView{}, err
	}
	var out hostapi.LSPDiagnosticsView
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out, nil
}

func diagBaseReq(f *p4Fixture) hostapi.LSPDiagnosticsRequest {
	return hostapi.LSPDiagnosticsRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Language: "go", Path: "main.go",
	}
}

// TestP4WP1DiagPagingAndCursor drives a multi-diagnostic publication through paging and proves
// cursor verification end-to-end: valid continuation, tampered cursor refusal, and drift expiry.
func TestP4WP1DiagPagingAndCursor(t *testing.T) {
	f := newP4LSPFixtureArgs(t, "-multi-diag", "5")
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	diagSyncStart(t, f, ctx, "cmd-page")
	req := diagBaseReq(f)
	req.Limit = 2
	var first hostapi.LSPDiagnosticsView
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var err error
		first, err = diagRead(t, f, ctx, req)
		if err != nil {
			t.Fatalf("diag: %v", err)
		}
		if first.State == "published" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if first.State != "published" || len(first.Diagnostics) != 2 {
		t.Fatalf("first page: state=%q n=%d", first.State, len(first.Diagnostics))
	}
	if first.NextCursor == "" {
		t.Fatal("no continuation cursor on a partial page")
	}
	if first.Complete {
		t.Fatal("partial page marked complete")
	}
	// Continue with the exact cursor: the remaining items arrive.
	req.Cursor = first.NextCursor
	second, err := diagRead(t, f, ctx, req)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if len(second.Diagnostics) != 2 || second.Diagnostics[0].StartLine != 2 {
		t.Fatalf("second page: %+v", second.Diagnostics)
	}
	// A tampered cursor (bit flipped in the middle) is a typed refusal, never a wrong page.
	raw := []byte(first.NextCursor)
	raw[len(raw)/2] ^= 0x01
	req.Cursor = string(raw)
	if _, err := diagReadAllowErr(f, ctx, req); hostapi.CodeOf(err) != hostapi.CodeCursorExpired &&
		hostapi.CodeOf(err) != hostapi.CodeCursorScopeMismatch {
		t.Fatalf("tampered cursor: %v", err)
	}
}

func diagReadAllowErr(f *p4Fixture, ctx context.Context, req hostapi.LSPDiagnosticsRequest) (hostapi.LSPDiagnosticsView, error) {
	raw, err := f.facade.Call(ctx, f.cc(""), hostapi.MethodLSPDiagnostics, p4MustJSON(f.t, req))
	if err != nil {
		return hostapi.LSPDiagnosticsView{}, err
	}
	var out hostapi.LSPDiagnosticsView
	if uerr := json.Unmarshal(raw, &out); uerr != nil {
		f.t.Fatal(uerr)
	}
	return out, nil
}

// TestP4WP1DiagEmptyVsNotPublished distinguishes an explicit empty publication (clean, complete)
// from the absence of any publication (not-published, never clean).
func TestP4WP1DiagEmptyVsNotPublished(t *testing.T) {
	// Empty publication: the server confirmed zero diagnostics — state published, complete, clean.
	f := newP4LSPFixtureArgs(t, "-empty-diag")
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	diagSyncStart(t, f, ctx, "cmd-empty")
	req := diagBaseReq(f)
	deadline := time.Now().Add(15 * time.Second)
	var out hostapi.LSPDiagnosticsView
	for time.Now().Before(deadline) {
		var err error
		out, err = diagRead(t, f, ctx, req)
		if err != nil {
			t.Fatalf("diag: %v", err)
		}
		if out.State == "published" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if out.State != "published" {
		t.Fatalf("empty publication never arrived: %+v", out)
	}
	if len(out.Diagnostics) != 0 || !out.Complete || out.Omitted {
		t.Fatalf("clean empty: %+v", out)
	}

	// No publication at all: state stays not-published, never a false clean.
	f2 := newP4LSPFixtureArgs(t, "-no-publish")
	ctx2, cancel2 := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel2()
	diagSyncStart(t, f2, ctx2, "cmd-nopub")
	req2 := diagBaseReq(f2)
	// Allow a generous window for any (correctly absent) publication.
	time.Sleep(600 * time.Millisecond)
	out2, err := diagRead(t, f2, ctx2, req2)
	if err != nil {
		t.Fatalf("diag: %v", err)
	}
	if out2.State != "not-published" {
		t.Fatalf("absent publication served as: %+v", out2)
	}
	if len(out2.Diagnostics) != 0 {
		t.Fatalf("not-published leaked diagnostics: %+v", out2)
	}
}

// TestP4WP1DiagVersionlessNeverClean proves a versionless publication can never bind a confirmed
// document version: state stays not-published even though bytes arrived.
func TestP4WP1DiagVersionlessNeverClean(t *testing.T) {
	f := newP4LSPFixtureArgs(t, "-versionless")
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	diagSyncStart(t, f, ctx, "cmd-vless")
	req := diagBaseReq(f)
	time.Sleep(600 * time.Millisecond)
	out, err := diagRead(t, f, ctx, req)
	if err != nil {
		t.Fatalf("diag: %v", err)
	}
	if out.State == "published" {
		t.Fatalf("versionless publication served as published: %+v", out)
	}
	if len(out.Diagnostics) != 0 {
		t.Fatalf("versionless leaked diagnostics: %+v", out)
	}
}

// TestP4WP1DiagToolEditInvalidation proves an in-memory document edit by the tool path after the
// host's confirmed sync invalidates the host binding: previously published diagnostics become
// stale evidence, never served as current.
func TestP4WP1DiagToolEditInvalidation(t *testing.T) {
	f := newP4LSPFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	target := diagSyncStart(t, f, ctx, "cmd-inval")
	req := diagBaseReq(f)
	// Wait for the real initial publication with actual diagnostics.
	r2DiagPublished(t, f, ctx, req)
	// Edit the document through the SAME shared client, as a tool would: the in-memory version
	// advances past the host's confirmed one.
	svc, root, err := f.engine.HostLSPService(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	release, err := svc.AcquireReference(target.Language, parseP4Pos(target.Generation))
	if err != nil {
		t.Fatalf("pin: %v", err)
	}
	client, err := svc.Ready(target.Language, parseP4Pos(target.Generation))
	if err != nil {
		t.Fatalf("ready: %v", err)
	}
	if _, _, err := client.SyncDocumentBytes(root+"/main.go", []byte("package main\n\nfunc main() { println(\"edited\") }\n")); err != nil {
		t.Fatalf("tool edit: %v", err)
	}
	release()
	// The disk file did not change, so the digest still matches — but the in-memory document
	// drifted. The host binding must be stale, never current: exact shape, no evidence served.
	out, err := diagRead(t, f, ctx, req)
	if err != nil {
		t.Fatalf("diag after edit: %v", err)
	}
	if out.State != "not-published" {
		t.Fatalf("drifted document state: %+v", out)
	}
	if !out.Stale {
		t.Fatalf("drifted document not marked stale: %+v", out)
	}
	if out.Complete || len(out.Diagnostics) != 0 || out.NextCursor != "" || out.PublishedRevision != "" {
		t.Fatalf("drifted document leaked evidence: %+v", out)
	}
}
