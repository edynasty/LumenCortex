//go:build linux || darwin

package bot

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func createHome(t *testing.T) (string, *Home) {
	t.Helper()
	state := t.TempDir()
	h, err := Create(state, "muse", "Muse")
	if err != nil {
		t.Fatal(err)
	}
	return state, h
}

func TestHomeCreationRecovery(t *testing.T) {
	state, h := createHome(t)
	if h.Profile.Enabled || h.Profile.DBIncarnation != "" || h.Profile.Agent != "agent" {
		t.Fatalf("new Home unexpectedly authorized: %+v", h.Profile)
	}
	for _, path := range []string{filepath.Dir(h.Root), h.Root, h.WorkDir, h.StateDir, h.SkillsDir,
		filepath.Join(h.Root, profileFile), filepath.Join(h.Root, Soul), filepath.Join(h.Root, Memory), filepath.Join(h.StateDir, "lumencortex.db")} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.IsDir() && info.Mode().Perm() != 0700 || !info.IsDir() && (!info.Mode().IsRegular() || info.Mode().Perm() != 0600) {
			t.Fatalf("not private: %s %s", path, info.Mode())
		}
	}
	if _, err := Create(state, "muse", "Other"); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate = %v", err)
	}
	bots := filepath.Dir(h.Root)
	for _, leaf := range []string{".new-crashed", "incomplete"} {
		if err := os.Mkdir(filepath.Join(bots, leaf), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(h.Root, filepath.Join(bots, "alias")); err != nil {
		t.Fatal(err)
	}
	ids, err := IDs(state)
	if err != nil || !slices.Equal(ids, []string{"alias", "incomplete", "muse"}) {
		t.Fatalf("discovery = %v, %v", ids, err)
	}
	for _, id := range []string{"alias", "incomplete"} {
		if _, err = Open(state, id); err == nil {
			t.Fatalf("adopted broken home %s", id)
		}
		if _, err = Create(state, id, "Other"); !errors.Is(err, ErrConflict) {
			t.Fatalf("overwrote occupied ID %s: %v", id, err)
		}
	}
	if reopened, e := Open(state, "muse"); e != nil || reopened.Profile != h.Profile {
		t.Fatalf("healthy peer lost: %v", e)
	}
}

func TestInvalidHomeIdentities(t *testing.T) {
	state := t.TempDir()
	for _, id := range []string{"", ".", "..", "../muse", `/tmp/x`, `a\x`, "a.b", "a\x00b", "Muse", "muse ", "lpt1", "con", strings.Repeat("a", 65)} {
		if _, err := Create(state, id, "Muse"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted id %q: %v", id, err)
		}
	}
	for _, name := range []string{"", "  ", "A\nB", "password=topsecret", "Bearer abcdabcdabcd"} {
		if _, err := Create(state, "muse", name); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid display name: %v", err)
		}
	}
	if _, err := os.Lstat(filepath.Join(state, "bots")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid request touched disk: %v", err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(state, "bots")); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(state, "muse", "Muse"); err == nil {
		t.Fatal("followed a symlinked bots directory")
	}
	if files, err := os.ReadDir(outside); err != nil || len(files) != 0 {
		t.Fatalf("creation escaped: %v %v", files, err)
	}
}

func TestProfileCASAndDatabasePin(t *testing.T) {
	state, h := createHome(t)
	other, err := Open(state, "muse")
	if err != nil {
		t.Fatal(err)
	}
	if err = h.SetEnabled(true, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("enabled without incarnation: %v", err)
	}
	if err = h.SetEnabled(true, "inc_1234"); err != nil {
		t.Fatal(err)
	}
	if err = other.SetEnabled(true, "inc_0000"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale handle changed profile: %v", err)
	}
	if err = h.SetEnabled(false, ""); err != nil {
		t.Fatal(err)
	}
	h, err = Open(state, "muse")
	if err != nil {
		t.Fatal(err)
	}
	if h.Profile.Enabled || h.Profile.DBIncarnation != "inc_1234" || h.Profile.Revision != 3 {
		t.Fatalf("pin lost on disable: %+v", h.Profile)
	}
	if err = h.SetEnabled(true, "inc_5678"); !errors.Is(err, ErrConflict) {
		t.Fatalf("rebound logical database: %v", err)
	}
	if err = os.WriteFile(filepath.Join(h.Root, profileFile), []byte(`{"schemaVersion":1,"id":"muse"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(state, "muse"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted corrupt profile: %v", err)
	}
	if err = h.SetEnabled(true, "inc_1234"); err == nil {
		t.Fatal("silently repaired corrupt profile")
	}
}

func TestHomeRejectsReplacedPaths(t *testing.T) {
	for _, path := range []string{"work", "state", "skills", "state/lumencortex.db", "state/lumencortex.db-journal", "state/lumencortex.db-wal", "state/lumencortex.db-shm", "state/backups", Memory, Soul, profileFile} {
		t.Run(path, func(t *testing.T) {
			state, h := createHome(t)
			file := filepath.Join(h.Root, path)
			outside := filepath.Join(t.TempDir(), "original")
			if err := os.Rename(file, outside); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, file); err != nil {
				t.Fatal(err)
			}
			if _, err := Open(state, "muse"); err == nil {
				t.Fatal("followed a linked path on restart")
			}
			if path != Soul && path != Memory {
				if err := h.SetEnabled(true, "inc_1234"); err == nil {
					t.Fatal("changed profile through stale Home")
				}
			}
			if path == "state" || path == "work" || path == "skills" || path == "state/lumencortex.db" {
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
				if path == "state/lumencortex.db" {
					if err := os.WriteFile(file, nil, 0600); err != nil {
						t.Fatal(err)
					}
				} else if err := os.Mkdir(file, 0700); err != nil {
					t.Fatal(err)
				}
				if _, err := Open(state, "muse"); err == nil {
					t.Fatal("accepted a new inode on restart")
				}
			}
		})
	}
}
