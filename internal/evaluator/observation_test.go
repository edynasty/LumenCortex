package evaluator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestObservationFingerprintMatchesOrRefuses(t *testing.T) {
	ctx, f := t.Context(), newFixture(t, true)
	f.write("status.txt", "changed\n")
	f.write(".gitignore", "ignored\n")
	f.write("ignored", "ignored input")
	f.write("untracked", "generated input")
	full, err := f.ev.Environment(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.ev.ObservationEnvironment(ctx)
	if err != nil || got.String() != full.String() || got.DirtyHash == "" || got.IgnoredHash == "" {
		t.Fatalf("observation=%+v full=%+v err=%v", got, full, err)
	}
	// Sparse files keep this independent of I/O speed. Neither one is over the cap by itself.
	for _, name := range []string{"untracked", "ignored"} {
		if err := os.Truncate(filepath.Join(f.dir, name), fingerprintMaxBytes/2+1); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := f.ev.ObservationEnvironment(ctx); !errors.Is(err, errObservationLimit) || got.Head != "" {
		t.Fatalf("partial evidence from large files: %+v %v", got, err)
	}
	if err := os.Truncate(filepath.Join(f.dir, "untracked"), fingerprintMaxBytes+1); err != nil {
		t.Fatal(err)
	}
	if got, err := f.ev.ObservationEnvironment(ctx); !errors.Is(err, errObservationLimit) || got.Head != "" {
		t.Fatalf("oversize untracked evidence: %+v %v", got, err)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.ev.ObservationEnvironment(stopped); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled fingerprint: %v", err)
	}
	if _, err := newFixture(t, false).ev.ObservationEnvironment(ctx); !errors.Is(err, ErrNoFingerprint) {
		t.Fatalf("no Git history: %v", err)
	}
}

func TestObservationListingRefusesPartialSet(t *testing.T) {
	f := newFixture(t, true)
	f.write("one", "1")
	f.write("two", "2")
	old := fingerprintMaxFiles
	fingerprintMaxFiles = 1
	t.Cleanup(func() { fingerprintMaxFiles = old })
	if env, err := f.ev.ObservationEnvironment(t.Context()); !errors.Is(err, errObservationLimit) || env.Head != "" {
		t.Fatalf("accepted a partial listing: %+v %v", env, err)
	}
	if env, err := f.ev.Environment(t.Context()); err != nil || env.Head == "" || env.DirtyHash == "" {
		t.Fatalf("observation bound changed gate fingerprinting: %+v %v", env, err)
	}
}
