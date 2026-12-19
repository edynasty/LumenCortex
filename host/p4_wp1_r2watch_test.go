package host

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// TestP4WP1R2WatchGapResync proves exact watch resynchronization: coalesced bursts emit one gap
// followed by one fresh status each, sequences strictly increase across open/gap/status frames,
// the target never mutates, and an authority loss between gap and status never delivers stale state.
func TestP4WP1R2WatchGapResync(t *testing.T) {
	f := newP4LSPFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	target := diagSyncStart(t, f, ctx, "cmd-r2w")
	svc, _, err := f.engine.HostLSPService(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	gen, err := strconv.ParseUint(target.Generation, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := f.facade.OpenStream(ctx, f.cc(""), hostapi.MethodLSPWatch, p4MustJSON(t, hostapi.LSPWatchRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: target,
	}))
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	defer stream.Close()

	recv := func() hostapi.LSPWatchItem {
		t.Helper()
		rctx, rcancel := context.WithTimeout(ctx, 8*time.Second)
		defer rcancel()
		raw, err := stream.Recv(rctx)
		if err != nil {
			t.Fatalf("recv: %v", err)
		}
		var item hostapi.LSPWatchItem
		if err := json.Unmarshal(raw, &item); err != nil {
			t.Fatal(err)
		}
		return item
	}
	open := recv()
	if open.Kind != "open" || open.Sequence != "0" || open.Server == nil {
		t.Fatalf("open frame: %+v", open)
	}

	burst := func(n int, tag string) {
		for i := 0; i < n; i++ {
			svc.RecordSync("go", gen, fmt.Sprintf("burst-%s-%d.go", tag, i), i+1, "digest")
		}
	}

	expectPair := func(wantGapSeq, wantStatusSeq string, tag string) {
		t.Helper()
		gap := recv()
		if gap.Kind != "gap" {
			t.Fatalf("%s: first frame kind = %q, want gap: %+v", tag, gap.Kind, gap)
		}
		if gap.Sequence != wantGapSeq {
			t.Fatalf("%s: gap sequence = %q, want %q", tag, gap.Sequence, wantGapSeq)
		}
		if gap.Target != target {
			t.Fatalf("%s: gap target mutated: %+v", tag, gap.Target)
		}
		status := recv()
		if status.Kind != "status" {
			t.Fatalf("%s: second frame kind = %q, want status: %+v", tag, status.Kind, status)
		}
		if status.Sequence != wantStatusSeq {
			t.Fatalf("%s: status sequence = %q, want %q", tag, status.Sequence, wantStatusSeq)
		}
		if status.Server == nil {
			t.Fatalf("%s: status without server view: %+v", tag, status)
		}
		if status.Target != target {
			t.Fatalf("%s: status target mutated: %+v", tag, status.Target)
		}
	}

	// Two bursts of 3+ coalesced changes each: exactly gap+status per burst, sequences 1/2 then 3/4.
	burst(3, "a")
	expectPair("1", "2", "burst-a")
	burst(4, "b")
	expectPair("3", "4", "burst-b")
}

// TestP4WP1R2WatchGapAuthorityLoss is the negative subtest: when authorization is lost between
// the gap and its resynchronizing status, the stale status is never delivered.
func TestP4WP1R2WatchGapAuthorityLoss(t *testing.T) {
	f := newP4LSPFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	target := diagSyncStart(t, f, ctx, "cmd-r2wn")
	svc, _, err := f.engine.HostLSPService(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	gen, err := strconv.ParseUint(target.Generation, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := f.facade.OpenStream(ctx, f.cc(""), hostapi.MethodLSPWatch, p4MustJSON(t, hostapi.LSPWatchRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: target,
	}))
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	defer stream.Close()
	recvRaw := func() (json.RawMessage, error) {
		rctx, rcancel := context.WithTimeout(ctx, 8*time.Second)
		defer rcancel()
		return stream.Recv(rctx)
	}
	if _, err := recvRaw(); err != nil {
		t.Fatalf("open: %v", err)
	}
	for i := 0; i < 3; i++ {
		svc.RecordSync("go", gen, fmt.Sprintf("neg-%d.go", i), i+1, "digest")
	}
	raw, err := recvRaw()
	if err != nil {
		t.Fatalf("gap frame: %v", err)
	}
	var gap hostapi.LSPWatchItem
	if err := json.Unmarshal(raw, &gap); err != nil {
		t.Fatal(err)
	}
	if gap.Kind != "gap" {
		t.Fatalf("first frame kind = %q, want gap", gap.Kind)
	}
	// Authority lost between the gap and its resynchronizing status: no stale frame, ever.
	f.gate.SetGrants([]string{})
	if frame, err := recvRaw(); err == nil {
		t.Fatalf("stale status delivered after authority loss: %s", frame)
	}
}

// TestP4WP1R2WatchGapClosed proves resynchronization never crosses stream cancellation: closing
// the stream between the gap and its resynchronizing status ends delivery — the resync is never
// served on a dead stream.
func TestP4WP1R2WatchGapClosed(t *testing.T) {
	f := newP4LSPFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	target := diagSyncStart(t, f, ctx, "cmd-r2wc")
	svc, _, err := f.engine.HostLSPService(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	gen, err := strconv.ParseUint(target.Generation, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := f.facade.OpenStream(ctx, f.cc(""), hostapi.MethodLSPWatch, p4MustJSON(t, hostapi.LSPWatchRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: target,
	}))
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	recv := func() hostapi.LSPWatchItem {
		t.Helper()
		rctx, rcancel := context.WithTimeout(ctx, 8*time.Second)
		defer rcancel()
		raw, err := stream.Recv(rctx)
		if err != nil {
			t.Fatalf("recv: %v", err)
		}
		var item hostapi.LSPWatchItem
		if err := json.Unmarshal(raw, &item); err != nil {
			t.Fatal(err)
		}
		return item
	}
	if open := recv(); open.Kind != "open" {
		t.Fatalf("open frame: %+v", open)
	}
	for i := 0; i < 3; i++ {
		svc.RecordSync("go", gen, fmt.Sprintf("closed-%d.go", i), i+1, "digest")
	}
	if gap := recv(); gap.Kind != "gap" {
		t.Fatalf("first frame kind = %q, want gap", gap.Kind)
	}
	// Close between the gap and its resynchronizing status: the resync must never arrive.
	stream.Close()
	rctx, rcancel := context.WithTimeout(ctx, 2*time.Second)
	defer rcancel()
	raw, err := stream.Recv(rctx)
	if err == nil {
		var item hostapi.LSPWatchItem
		_ = json.Unmarshal(raw, &item)
		t.Fatalf("resync delivered after stream close: %+v", item)
	}
}
