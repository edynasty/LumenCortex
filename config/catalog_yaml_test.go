//go:build linux || darwin

package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/safefs"
)

func TestYAMLTrustPublicationAndRecovery(t *testing.T) {
	home, dir := env(t)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	ws := canon(t, t.TempDir())
	path := filepath.Join(dir, "lumencortex.yml")
	const input = "# reviewed locally\nproviders: {p: {name: local}}\n"
	writeFile(t, path, input)
	meta, _, err := safefs.CatalogDocumentAddress(path, "trust")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(meta, 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := OpenCatalogTrustParticipant(meta, path, ws)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	func() {
		l, err := p.root.TryCatalogLease("trust.lock", true, false)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		j := trustJournal{l, p.key}
		set, err := setWitness(nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := j.bootstrap(docWitness([]byte(input), true), set); err != nil {
			t.Fatal(err)
		}
		if _, err := j.enroll(wsTrustTestKey(t, ws, p.key), false); err != nil {
			t.Fatal(err)
		}
	}()
	doc, err := ReadDocument(path)
	if err != nil {
		t.Fatal(err)
	}
	doc.File.TrustedWorkspaces = []string{ws}
	digest, err := Save(path, doc.File, doc.Digest)
	if err != nil {
		t.Fatal(err)
	}
	if raw := readFile(t, path); !strings.Contains(raw, "# reviewed locally") || digest != Digest([]byte(raw)) {
		t.Fatalf("journaled YAML publication: %s", raw)
	}
	if err := p.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	snap, err := p.Hold(t.Context())
	if err != nil || !snap.Granted || !snap.Tracked {
		t.Fatalf("expected managed grant after YAML save: %v", err)
	}
	snap.Close()
	writeFile(t, filepath.Join(dir, FileName), "{}")
	snap, err = p.Hold(t.Context())
	defer snap.Close()
	if !errors.Is(err, errTrustUnknown) || snap != nil {
		t.Fatalf("ambiguous directory exposed a trust snapshot: %v", err)
	}
}
