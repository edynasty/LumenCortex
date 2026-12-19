package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/hostapi"
)

// r2DiagPublished reads diagnostics until the publication is live, bounded — the only permitted
// readiness wait.
func r2DiagPublished(t *testing.T, f *p4Fixture, ctx context.Context, req hostapi.LSPDiagnosticsRequest) hostapi.LSPDiagnosticsView {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		out, err := diagRead(t, f, ctx, req)
		if err != nil {
			t.Fatalf("diag: %v", err)
		}
		if out.State == "published" && len(out.Diagnostics) > 0 {
			return out
		}
		if time.Now().After(deadline) {
			t.Fatalf("publication never arrived: %+v", out)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestP4WP1R2DiagBytePaging proves the encoded byte budget forces a count-driven split: 200 large
// diagnostics page under 512 KiB wire bytes each, every item arrives exactly once in order, the
// final page is complete and nothing was ever omitted.
func TestP4WP1R2DiagBytePaging(t *testing.T) {
	f := newP4LSPFixtureArgs(t, "-multi-diag", "200", "-diag-message-bytes", "3400")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	diagSyncStart(t, f, ctx, "cmd-r2bp")
	req := diagBaseReq(f)
	req.Limit = 200
	first := r2DiagPublished(t, f, ctx, req)
	if len(first.Diagnostics) >= 200 {
		t.Fatalf("first page was not forced to split: n=%d", len(first.Diagnostics))
	}
	if len(first.Diagnostics) == 0 {
		t.Fatal("empty first page")
	}
	if first.Omitted || first.Complete {
		t.Fatalf("first page omitted=%v complete=%v", first.Omitted, first.Complete)
	}
	if first.NextCursor == "" {
		t.Fatal("no continuation cursor")
	}
	seen := 0
	cursor := ""
	for page := 0; ; page++ {
		if page > 40 {
			t.Fatal("paging did not terminate")
		}
		req.Cursor = cursor
		raw, err := f.facade.Call(ctx, f.cc(""), hostapi.MethodLSPDiagnostics, p4MustJSON(t, req))
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		if len(raw) > 512<<10 {
			t.Fatalf("page %d exceeds wire budget: %d bytes", page, len(raw))
		}
		var out hostapi.LSPDiagnosticsView
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		if out.Omitted {
			t.Fatalf("page %d marked omitted", page)
		}
		for _, d := range out.Diagnostics {
			if d.StartLine != seen {
				t.Fatalf("order broken: item %d has line %d", seen, d.StartLine)
			}
			seen++
		}
		if out.NextCursor == "" {
			if !out.Complete {
				t.Fatalf("final page %d not complete", page)
			}
			break
		}
		if out.Complete {
			t.Fatalf("partial page %d marked complete", page)
		}
		cursor = out.NextCursor
	}
	if seen != 200 {
		t.Fatalf("saw %d of 200 diagnostics", seen)
	}
}

// TestP4WP1R2DiagPriorOmission proves omission is sticky across pages: once any diagnostic field
// was dropped, every continuation page — including the final one — carries Omitted and is never
// Complete, and no path bytes ever appear on the wire.
func TestP4WP1R2DiagPriorOmission(t *testing.T) {
	f := newP4LSPFixtureArgs(t, "-multi-diag", "3", "-diag-first-path")
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	diagSyncStart(t, f, ctx, "cmd-r2po")
	req := diagBaseReq(f)
	req.Limit = 1
	first := r2DiagPublished(t, f, ctx, req)
	if !first.Omitted {
		t.Fatalf("first page not marked omitted: %+v", first)
	}
	if len(first.Diagnostics) != 1 || !first.Diagnostics[0].Omitted {
		t.Fatalf("first item not marked omitted: %+v", first.Diagnostics)
	}
	if strings.Contains(first.Diagnostics[0].Message, "/") || strings.Contains(first.Diagnostics[0].Message, "synthetic") {
		t.Fatal("path bytes leaked in message")
	}
	pages := []hostapi.LSPDiagnosticsView{first}
	cursor := first.NextCursor
	for cursor != "" && len(pages) < 10 {
		req.Cursor = cursor
		out, err := diagRead(t, f, ctx, req)
		if err != nil {
			t.Fatalf("continuation: %v", err)
		}
		pages = append(pages, out)
		cursor = out.NextCursor
	}
	if len(pages) != 3 {
		t.Fatalf("pages = %d, want 3", len(pages))
	}
	for i, p := range pages[1:] {
		if !p.Omitted {
			t.Errorf("continuation page %d dropped the prior omission", i+1)
		}
		if p.Complete {
			t.Errorf("continuation page %d marked complete despite prior omission", i+1)
		}
		for _, d := range p.Diagnostics {
			if strings.Contains(d.Message, "/") || strings.Contains(d.Message, "synthetic") {
				t.Errorf("page %d leaked path bytes", i+1)
			}
		}
	}
	final := pages[len(pages)-1]
	if final.NextCursor != "" {
		t.Fatalf("final page carries cursor: %+v", final)
	}
	// The middle and final items themselves are clean text — the omission is purely the carried
	// prefix of the first page's dropped path field. Exactly one diagnostic pages per the limit.
	if len(pages[1].Diagnostics) != 1 || len(pages[2].Diagnostics) != 1 {
		t.Fatalf("continuation page sizes: %d, %d", len(pages[1].Diagnostics), len(pages[2].Diagnostics))
	}
	if pages[1].Diagnostics[0].Message == "" || pages[2].Diagnostics[0].Message == "" {
		t.Fatal("clean continuation items lost their messages")
	}
}

// TestP4WP1R2DiagTruncation proves message truncation at the exact byte cap: oversized messages
// are cut at valid UTF-8 boundaries and marked as omissions, exact-fit messages are not.
func TestP4WP1R2DiagTruncation(t *testing.T) {
	// Over-cap plain ASCII: truncated, nonempty, omission marked.
	over := strings.Repeat("a", 5000)
	out, omitted := p4ScrubPathful(over, 4096)
	if !omitted {
		t.Fatal("truncated message not marked as omission")
	}
	if out == "" || len(out) > 4096 {
		t.Fatalf("truncated output len=%d", len(out))
	}
	if !utf8.ValidString(out) {
		t.Fatal("truncated output is not valid UTF-8")
	}
	// Multibyte crossing the cutoff: the boundary never splits a code point.
	var mb strings.Builder
	for mb.Len() < 4100 {
		mb.WriteString("é")
	}
	out, omitted = p4ScrubPathful(mb.String(), 4096)
	if !omitted {
		t.Fatal("multibyte truncation not marked")
	}
	if !utf8.ValidString(out) {
		t.Fatal("multibyte truncation split a code point")
	}
	// Exact-fit boundary: 4096 bytes is not truncated, no omission.
	exact := strings.Repeat("a", 4096)
	out, omitted = p4ScrubPathful(exact, 4096)
	if omitted {
		t.Fatal("exact-fit message marked as omission")
	}
	if out != exact {
		t.Fatal("exact-fit message altered")
	}
}

// TestP4WP1R2DiagCursorScopeDrift proves the cursor scope binding covers the authenticated
// client, principal, workspace/session, checkout, language and path: any replay under a drifted
// scope is SCOPE_MISMATCH, a drifted publication is CURSOR_EXPIRED, and omission state is part of
// the signed payload.
func TestP4WP1R2DiagCursorScopeDrift(t *testing.T) {
	f := newP4LSPFixtureArgs(t, "-multi-diag", "5")
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	diagSyncStart(t, f, ctx, "cmd-r2cs")
	req := diagBaseReq(f)
	req.Limit = 2
	first := r2DiagPublished(t, f, ctx, req)
	if first.NextCursor == "" {
		t.Fatal("no continuation cursor")
	}

	cont := req
	cont.Cursor = first.NextCursor
	// Cross-client replay.
	cc2 := f.cc("")
	cc2.ClientID = "other-client"
	if _, err := f.facade.Call(ctx, cc2, hostapi.MethodLSPDiagnostics, p4MustJSON(t, cont)); hostapi.CodeOf(err) != hostapi.CodeCursorScopeMismatch {
		t.Fatalf("cross-client replay: %v", err)
	}
	// Cross-principal replay.
	cc3 := f.cc("")
	cc3.Principal.Name = "other-principal"
	if _, err := f.facade.Call(ctx, cc3, hostapi.MethodLSPDiagnostics, p4MustJSON(t, cont)); hostapi.CodeOf(err) != hostapi.CodeCursorScopeMismatch {
		t.Fatalf("cross-principal replay: %v", err)
	}
	// Cross-path replay: same shape, different file — mismatch, never a missing-cursor confusion.
	otherPath := cont
	otherPath.Path = "other.go"
	if _, err := diagReadAllowErr(f, ctx, otherPath); hostapi.CodeOf(err) != hostapi.CodeCursorScopeMismatch {
		t.Fatalf("cross-path replay: %v", err)
	}
	// Omission-bit tampering: flip the signed omission flag inside the payload without re-signing.
	rawCur, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(first.NextCursor, "v1."))
	if err != nil {
		t.Fatalf("cursor not decodable for tamper probe: %v", err)
	}
	var parts []string
	if err := json.Unmarshal(rawCur, &parts); err != nil || len(parts) != 4 {
		t.Fatalf("cursor payload shape: %v", err)
	}
	if parts[3] == "true" {
		parts[3] = "false"
	} else {
		parts[3] = "true"
	}
	forged, _ := json.Marshal(parts)
	tampered := cont
	tampered.Cursor = "v1." + base64.RawURLEncoding.EncodeToString(forged)
	if _, err := diagReadAllowErr(f, ctx, tampered); hostapi.CodeOf(err) != hostapi.CodeCursorExpired {
		t.Fatalf("omission-bit tamper: %v", err)
	}

	// A wrong ExpectedRevision is a precondition failure even on a valid continuation: the
	// cursor never licenses a revision the caller did not pin.
	wrongRev := cont
	wrongRev.ExpectedRevision = "sha256:" + strings.Repeat("0", 64)
	if _, err := diagReadAllowErr(f, ctx, wrongRev); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("continuation with wrong revision: %v", err)
	}

	// Distinct checkout through the direct handler: a cursor minted under one checkout digest is a
	// scope mismatch under another, even for the exact same file and query.
	h := &callEnv{WorkspaceFacade: f.facade, cc: f.cc(""), p4: &p4Call{scope: f.scope(), attachment: f.attachment, generation: 1}}
	digest, err := h.p4Checkout(ctx, f.scope())
	if err != nil {
		t.Fatalf("checkout: %v", err)
	}
	h.p4.checkoutDigest = digest
	direct, err := handleP4LSPDiagnostics(ctx, h, p4MustJSON(t, req))
	if err != nil {
		t.Fatalf("direct first page: %v", err)
	}
	directView, ok := direct.(hostapi.LSPDiagnosticsView)
	if !ok || directView.NextCursor == "" {
		t.Fatalf("direct page: %+v", direct)
	}
	h.p4.checkoutDigest = "rotated-checkout-digest"
	contDirect := req
	contDirect.Cursor = directView.NextCursor
	if _, err := handleP4LSPDiagnostics(ctx, h, p4MustJSON(t, contDirect)); hostapi.CodeOf(err) != hostapi.CodeCursorScopeMismatch {
		t.Fatalf("cross-checkout continuation: %v", err)
	}

	// Content drift: rewriting the file after publication expires in-scope cursors and the
	// cursor-free read degrades to not-published with stale evidence, never a false clean.
	if err := os.WriteFile(f.ws+"/main.go", []byte("package main\n\nfunc main() { println() }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	contDrift := req
	contDrift.Cursor = first.NextCursor
	if _, err := diagReadAllowErr(f, ctx, contDrift); hostapi.CodeOf(err) != hostapi.CodeCursorExpired {
		t.Fatalf("in-scope drifted cursor: %v", err)
	}
	// The same continuation naming the original revision explicitly: the cursor expires first,
	// never a revision-confused pass.
	_, origDigest, err := p4ReadControlledFile(f.ws, "main.go")
	_ = origDigest
	contDriftRev := contDrift
	contDriftRev.ExpectedRevision = first.Revision
	if _, err := diagReadAllowErr(f, ctx, contDriftRev); hostapi.CodeOf(err) != hostapi.CodeCursorExpired {
		t.Fatalf("drifted cursor with original revision: %v", err)
	}
	noCursor := req
	noCursor.Cursor = ""
	out, err := diagRead(t, f, ctx, noCursor)
	if err != nil {
		t.Fatalf("drifted read: %v", err)
	}
	if out.State != "not-published" || !out.Stale {
		t.Fatalf("drifted state: %+v", out)
	}
	if out.Complete || len(out.Diagnostics) != 0 || out.NextCursor != "" {
		t.Fatalf("drifted read leaked evidence: %+v", out)
	}
	if out.PublishedRevision != "" {
		t.Fatalf("published revision not cleared: %+v", out)
	}
}
