//go:build !windows

package shell

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/streambuf"
)

func TestOutputActivityAgesAndReusesBuckets(t *testing.T) {
	start := time.Unix(120, 0)
	var a OutputActivity
	a.Add(start, 7)
	a.Add(start.Add(time.Second), 5)
	if n := a.Recent(start.Add(time.Minute)); n != 5 {
		t.Fatalf("expired bytes still count: %d", n)
	}
	a.Add(start.Add(time.Minute), 3)
	a.Add(start.Add(time.Minute), 4)
	if n := a.Recent(start.Add(time.Minute)); n != 12 {
		t.Fatalf("output from reused bucket = %d", n)
	}
	if n := a.Recent(start.Add(2 * time.Minute)); n != 0 {
		t.Fatalf("idle stream reports %d recent bytes", n)
	}
}

func TestRenewableHandoffDoesNotInheritInitialLeaseAsDeadline(t *testing.T) {
	r := New(t.TempDir())
	r.LeaseOnPromotion = true
	r.Interpreter = System()
	r.Interpreter.Args = []string{"-c"}
	var attempted, bounded bool
	res, id, err := r.RunForeground(t.Context(), "exec sleep 30", 250*time.Millisecond, 100*time.Millisecond, 1024, nil, func(ctx context.Context, p *Foreground) (string, error) {
		attempted = true
		_, bounded = ctx.Deadline()
		return "", ErrPromotionDeclined
	})
	if !attempted || bounded || err != nil || id != "" || !res.TimedOut || res.Cancelled || res.Duration < 250*time.Millisecond {
		t.Fatalf("admission attempted=%v bounded=%v; fallback did not retain the original deadline: %+v id=%s err=%v", attempted, bounded, res, id, err)
	}
}

// A command that may move to the background captures more than it returns inline. Output that fits the
// inline limits but not the head alone keeps every byte: the two ends
// still cover the middle.
func TestPromotableForegroundKeepsUncutOutput(t *testing.T) {
	var want strings.Builder
	for i := 1000; i < 5000; i++ {
		want.WriteString(string([]byte{byte('0' + i/1000), byte('0' + i/100%10), byte('0' + i/10%10), byte('0' + i%10), '\n'}))
	}
	const command = `i=1000; while [ $i -lt 5000 ]; do echo $i; i=$((i+1)); done`
	check := func(t *testing.T, out streambuf.Snapshot) {
		t.Helper()
		overlap := len(out.Head) + len(out.Tail) - int(out.Total)
		if out.Total != int64(want.Len()) || want.Len() != 20000 || out.Truncated || overlap < 0 {
			t.Fatalf("total=%d head=%d tail=%d truncated=%v", out.Total, len(out.Head), len(out.Tail), out.Truncated)
		}
		if got := string(out.Head) + string(out.Tail[overlap:]); got != want.String() {
			t.Fatalf("%d of %d bytes returned", len(got), want.Len())
		}
	}
	t.Run("finished in the foreground", func(t *testing.T) {
		result, id, err := New(t.TempDir()).RunForeground(context.Background(), command, 60*time.Second, 50*time.Second, 64<<10, nil, func(context.Context, *Foreground) (string, error) {
			return "", ErrPromotionDeclined
		})
		if err != nil || id != "" || result.ExitCode != 0 {
			t.Fatalf("id=%q exit=%d err=%v", id, result.ExitCode, err)
		}
		check(t, result.Stdout)
	})
	t.Run("moved to the background", func(t *testing.T) {
		var seeded streambuf.Snapshot
		result, id, err := New(t.TempDir()).RunForeground(context.Background(), command+"; sleep 30", 60*time.Second, 100*time.Millisecond, 64<<10, nil, func(ctx context.Context, p *Foreground) (string, error) {
			t.Cleanup(func() { _ = p.Process.Kill(); _ = p.Wait() })
			for total := int64(0); total < int64(want.Len()); time.Sleep(10 * time.Millisecond) {
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
				p.stdout.mu.Lock()
				total = p.stdout.buf.Snapshot().Total
				p.stdout.mu.Unlock()
			}
			return "job", p.Redirect(io.Discard, io.Discard, func(out, _ streambuf.Snapshot) error {
				seeded = out
				return nil
			})
		})
		if err != nil || id != "job" {
			t.Fatalf("id=%q err=%v", id, err)
		}
		check(t, result.Stdout)
		check(t, seeded)
		if result.RecentOutputBytes != int64(want.Len()) {
			t.Fatalf("recent output at handoff = %d, want %d", result.RecentOutputBytes, want.Len())
		}
	})
}
