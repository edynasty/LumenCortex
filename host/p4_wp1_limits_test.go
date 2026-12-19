package host

import (
	"context"
	"testing"
	"time"
)

// TestP4WP1DiagOmissionCountAndPathMasking proves pre-truncation omission evidence and wholesale
// path-field dropping: a publication over the 2000-entry cap reports exact omission carried across
// every page, and any diagnostic field embedding a path separator is dropped whole.
func TestP4WP1DiagOmissionCountAndPathMasking(t *testing.T) {
	f := newP4LSPFixtureArgs(t, "-multi-diag", "2001")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	diagSyncStart(t, f, ctx, "cmd-omit")
	req := diagBaseReq(f)
	req.Limit = 200
	first := r2DiagPublished(t, f, ctx, req)
	// The capture cap drops the 2001st diagnostic: omission is exact capture evidence, carried on
	// every page and never complete.
	total := 0
	cursor := ""
	pages := 0
	for {
		pages++
		if pages > 30 {
			t.Fatal("paging did not terminate")
		}
		req.Cursor = cursor
		out, err := diagRead(t, f, ctx, req)
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		if !out.Omitted {
			t.Fatalf("page %d not marked omitted", pages)
		}
		if out.Complete {
			t.Fatalf("page %d marked complete despite capture omission", pages)
		}
		total += len(out.Diagnostics)
		if out.NextCursor == "" {
			break
		}
		cursor = out.NextCursor
	}
	if total != 2000 {
		t.Fatalf("paged total = %d, want exactly 2000 (capture cap of 2001)", total)
	}
	if len(first.Diagnostics) == 0 {
		t.Fatal("first page empty")
	}
	// The fake server messages embed no path separators; verify sanitization directly instead:
	// a message containing a path is dropped wholesale.
	view, omitted := p4SanitizeDiagnosticForTest("see /etc/passwd for details")
	if !omitted || view != "" {
		t.Fatalf("path-bearing message not dropped whole: %q omitted=%v", view, omitted)
	}
	clean, cleanOmitted := p4SanitizeDiagnosticForTest("plain message")
	if cleanOmitted || clean == "" {
		t.Fatalf("clean message mishandled: %q omitted=%v", clean, cleanOmitted)
	}
}

// helper exposing sanitizer semantics for the masking test.
func p4SanitizeDiagnosticForTest(message string) (string, bool) {
	out, omit := p4ScrubPathful(message, 4096)
	return out, omit
}
