package safefs

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Exercise the distinct write-through state machine with an injected move.
// This checks order and error propagation, not native Windows guarantees.
func TestPlainConfigMoveOutcomes(t *testing.T) {
	fault := os.ErrPermission
	for _, tc := range []struct {
		name, visible string
		outcome       SaveOutcome
	}{
		{"create", "new", FileSyncedAndRenamed},
		{"replace", "new", FileSyncedAndRenamed},
		{"file-sync", "old", DefinitelyUnpublished},
		{"move-before", "old", PrecommitOutcomeUnknown},
		{"move-after", "new", PrecommitOutcomeUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "nested", "doc.json")
			p := NewPublication(path, "", "next")
			if tc.name != "create" {
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
					t.Fatal(err)
				}
				p.Expected = "old-digest"
			}
			var staged *os.File
			moved := false
			h := publishIO{
				syncFile: func(f *os.File) error {
					staged = f
					if tc.name == "file-sync" {
						return fault
					}
					return f.Sync()
				},
				configMove: func(parent *os.File, from, to string, replace bool) error {
					if staged == nil || moved || replace != (p.Expected != "") || filepath.Join(parent.Name(), to) != path {
						t.Fatal("incorrect flush, move, target or replacement policy")
					}
					// Seek uses Go's closed-file check on both Unix and Windows.
					if _, err := staged.Seek(0, io.SeekCurrent); !errors.Is(err, os.ErrClosed) {
						t.Fatalf("staging file was not closed: %v", err)
					}
					moved = true
					if tc.name == "move-before" {
						return fault
					}
					if err := renamePublicationTemp(parent, from, to); err != nil {
						return err
					}
					if tc.name == "move-after" {
						return fault
					}
					return nil
				},
			}
			result, err := publishDocument(p, []byte("new"), h)
			pre := tc.outcome == DefinitelyUnpublished
			if result.Outcome != tc.outcome || result.NoEffect != pre || moved == pre ||
				(err == nil) != (tc.outcome == FileSyncedAndRenamed) ||
				errors.Is(err, ErrSaveUnpublished) != pre || (err != nil && !errors.Is(err, fault)) {
				t.Fatalf("publication=%+v err=%v", result, err)
			}
			entries, listErr := os.ReadDir(filepath.Dir(path))
			data, readErr := os.ReadFile(path)
			if listErr != nil || len(entries) != 1 || readErr != nil || string(data) != tc.visible {
				t.Fatalf("entries=%v body=%q errors=%v/%v", entries, data, listErr, readErr)
			}
		})
	}
	p := NewPublication(filepath.Join(t.TempDir(), "managed.json"), "", "next")
	p.Transaction = "managed"
	h := publishIO{configMove: func(*os.File, string, string, bool) error {
		t.Fatal("managed publication entered compatibility move")
		return nil
	}}
	if result, err := publishDocument(p, nil, h); !errors.Is(err, ErrSaveUnpublished) || result.Stage != "managed-config" {
		t.Fatalf("managed publication was not rejected: %+v, %v", result, err)
	}
}
