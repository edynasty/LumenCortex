//go:build darwin || linux

package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/internal/safefs"
)

func TestEngRem02OpaqueMembershipSave(t *testing.T) {
	ctx := context.Background()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	gd, err := GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	known, untracked, added := filepath.Join(base, "known"), filepath.Join(base, "untracked"), filepath.Join(base, "added")
	for _, dir := range []string{gd, known, added} {
		if err = os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	doc := filepath.Join(gd, FileName)
	old, err := Save(doc, File{TrustedWorkspaces: []string{untracked}}, "")
	if err != nil {
		t.Fatal("legacy config with a missing directory", err)
	}
	cfg := File{TrustedWorkspaces: []string{known, untracked}}
	dig, err := Save(doc, cfg, old)
	if err != nil {
		t.Fatal("legacy membership change with a missing directory", err)
	}
	if err = os.Mkdir(untracked, 0o700); err != nil {
		t.Fatal(err)
	}
	meta, _, err := safefs.CatalogDocumentAddress(doc, "trust")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(meta, 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := OpenCatalogTrustParticipant(meta, doc, known)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	initialize := func() {
		l, err := p.root.TryCatalogLease("trust.lock", true, false)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		j := trustJournal{l, p.key}
		raw, err := os.ReadFile(doc)
		if err != nil {
			t.Fatal(err)
		}
		members, err := physicalMembership(cfg.TrustedWorkspaces, p.key)
		if err != nil {
			t.Fatal(err)
		}
		set, err := setWitness(members)
		if err != nil {
			t.Fatal(err)
		}
		if err = j.bootstrap(docWitness(raw, true), set); err != nil {
			t.Fatal(err)
		}
		if _, err = j.enroll(wsTrustTestKey(t, known, p.key), true); err != nil {
			t.Fatal(err)
		}
	}
	initialize()
	hold := func() string {
		t.Helper()
		snap, err := p.Hold(ctx)
		if err != nil || !snap.Tracked || !snap.Granted {
			t.Fatalf("established workspace became unavailable: %+v %v", snap, err)
		}
		defer snap.Close()
		return snap.Epoch
	}
	epoch := hold()
	parked := filepath.Join(base, "parked")
	if err = os.Rename(untracked, parked); err != nil {
		t.Fatal(err)
	}
	cfg.Model = "local/updated"
	dig, err = Save(doc, cfg, dig)
	if err != nil {
		t.Fatal("ordinary save preserving the unresolved set", err)
	}
	cfg.TrustedWorkspaces = append(cfg.TrustedWorkspaces, added)
	if _, err = Save(doc, cfg, dig); !errors.Is(err, ErrTrustMembershipUnresolved) || !errors.Is(err, ErrSaveUnpublished) || errors.Is(err, ErrConflict) {
		t.Fatalf("want a distinct pre-publication membership refusal, got %v", err)
	}
	assertDigest := func(want string) {
		t.Helper()
		got, err := ReadDocument(doc)
		if err != nil || got.Digest != want {
			t.Fatalf("configuration changed despite refusal: digest=%s error=%v", got.Digest, err)
		}
	}
	assertDigest(dig)
	if hold() != epoch {
		t.Fatal("unrelated membership epoch changed")
	}
	if err = os.Rename(parked, untracked); err != nil {
		t.Fatal(err)
	}
	dig, err = Save(doc, cfg, dig)
	if err != nil || hold() != epoch {
		t.Fatalf("membership change with positively established identities failed: %v", err)
	}

	// Simulate an unavailable authority record while its managed namespace remains.
	if err = os.Rename(filepath.Join(meta, "trust.v2"), filepath.Join(meta, "saved.v2")); err != nil {
		t.Fatal(err)
	}
	if _, err = Save(doc, File{}, dig); !errors.Is(err, ErrSaveUnpublished) || errors.Is(err, ErrTrustMembershipUnresolved) {
		t.Fatalf("remaining managed namespace must prevent legacy publication: %v", err)
	}
	assertDigest(dig)
}
