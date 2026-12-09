package safefs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestD5NestedMetadataDoesNotChangeConfigOutcome(t *testing.T) {
	ioerr := errors.New("metadata not written")
	meta := NewPublication("scope.v2", "", "").Rejected("open-temp", ioerr)
	p := NewPublication("real-config", "", "target")
	p.Transaction = "config-id"
	_, unknown := p.failed(VisibleDurabilityUnknown, "sync-parent", false, errors.New("uncertain config"))
	committed := p
	committed.Outcome = DurablyPublished
	for _, e := range []error{WithPublicationDiagnostic(unknown, meta), committed.FinalizationFailed(meta)} {
		var out *PublicationError
		if errors.Is(e, ErrSaveUnpublished) || !errors.Is(e, ioerr) || !errors.As(e, &out) || out.Evidence.Transaction != "config-id" {
			t.Fatalf("wrong publication provenance: %v", e)
		}
	}
}
func TestD5CheckedDocumentPhysicalOutcomes(t *testing.T) {
	fault := errors.New("injected barrier failure")
	for _, tc := range []struct {
		name     string
		want     SaveOutcome
		visible  string
		noEffect bool
		hook     func(*publishIO)
	}{
		{"durable", DurablyPublished, "new", false, func(*publishIO) {}},
		{"file-sync", DefinitelyUnpublished, "old", true, func(h *publishIO) { h.syncFile = func(*os.File) error { return fault } }},
		{"rename-indeterminate-before", PrecommitOutcomeUnknown, "old", false, func(h *publishIO) { h.rename = func(*os.File, string, string) error { return fault } }},
		{"rename-indeterminate-after", PrecommitOutcomeUnknown, "new", false, func(h *publishIO) {
			orig := h.rename
			h.rename = func(d *os.File, a, b string) error {
				if e := orig(d, a, b); e != nil {
					return e
				}
				return fault
			}
		}},
		{"parent-sync", VisibleDurabilityUnknown, "new", false, func(h *publishIO) { h.syncDirectory = func(*os.File) error { return fault } }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "fixture.json")
			if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			h := systemPublicationIO()
			tc.hook(&h)
			got, err := publishDocument(NewPublication(path, "prev", "target"), []byte("new"), h)
			if got.Outcome != tc.want || len(got.Transaction) != 32 || got.Expected != "prev" || got.Target != "target" || got.NoEffect != tc.noEffect {
				t.Fatalf("evidence = %+v", got)
			}
			if (err == nil) != (tc.want == DurablyPublished) || errors.Is(err, ErrSaveUnpublished) != tc.noEffect || err != nil && !errors.Is(err, fault) {
				t.Fatalf("classification %v", err)
			}
			entries, re := os.ReadDir(filepath.Dir(path))
			raw, e := os.ReadFile(path)
			if re != nil || len(entries) != 1 || e != nil || string(raw) != tc.visible {
				t.Fatalf("disk = %q entries %v errors %v %v", raw, entries, e, re)
			}
			if tc.want == DurablyPublished {
				var pe *PublicationError
				if err := got.FinalizationFailed(fault); !errors.As(err, &pe) || pe.Evidence.Outcome != PostcommitFinalizeUnknown || errors.Is(err, ErrSaveUnpublished) {
					t.Fatal(err)
				}
			}
		})
	}
	p := NewPublication("doc", "e", "t")
	for _, tc := range []struct {
		err      error
		noEffect bool
	}{{p.Conflict(fault), true}, {p.Replaced(fault), false}} {
		var pe *PublicationError
		if !errors.As(tc.err, &pe) || pe.Evidence.Outcome != Superseded || errors.Is(tc.err, ErrSaveUnpublished) != tc.noEffect || !errors.Is(tc.err, fault) {
			t.Fatal(tc.err)
		}
	}
}
