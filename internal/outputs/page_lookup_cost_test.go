package outputs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadRetainedPageSelectsSameOrderedCopy(t *testing.T) {
	s := testStore(t, DefaultLimits)
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const session = "session_a"
	handle := "out_" + strings.Repeat("1", 32)
	other := "out_" + strings.Repeat("2", 32)
	for suffix, content := range map[string]string{
		handle + ".12":      "first",
		handle + ".8":       "second",
		handle + ".part":    "pending",
		handle + ".0.extra": "ignored",
		handle + ".junk":    "ignored",
		other + ".4":        "other",
	} {
		if err := os.WriteFile(filepath.Join(s.dir, session+"."+suffix), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string, total int64) {
		t.Helper()
		got, err := s.Read(session, handle, Query{Limit: 16})
		if err != nil || got.Data != want || got.Total != total || got.Kept != int64(len(want)) || got.Next != got.Kept || got.Match != -1 {
			t.Fatalf("wanted %q total=%d: %+v %v", want, total, got, err)
		}
	}
	all, err := s.list(session)
	if err != nil || len(all) != 4 {
		t.Fatalf("general list changed: %+v %v", all, err)
	}
	check("first", 12) // filename order, not numeric total order
	if err := os.Remove(s.path(session, handle, "12")); err != nil {
		t.Fatal(err)
	}
	check("second", 8)
	if err := os.Remove(s.path(session, handle, "8")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(session, handle, Query{Limit: 16}); !errors.Is(err, ErrGone) {
		t.Fatalf("only the unpublished copy remains, got %v", err)
	}
}

type lookupDirEntry struct {
	name string
	info os.FileInfo
	err  error
	seen *[]string
}

func (e lookupDirEntry) Name() string      { return e.name }
func (e lookupDirEntry) IsDir() bool       { return false }
func (e lookupDirEntry) Type() os.FileMode { return 0 }
func (e lookupDirEntry) Info() (os.FileInfo, error) {
	*e.seen = append(*e.seen, e.name)
	return e.info, e.err
}

// Fault injection uses ordinary in-memory directory descriptors. No access
// or filesystem policy is changed to force a stat failure.
func TestReadRetainedPagePreservesListingErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fixture")
	if err := os.WriteFile(path, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	const session = "session_a"
	target := "out_" + strings.Repeat("1", 32)
	other := "out_" + strings.Repeat("2", 32)
	targetName := session + "." + target + ".2"
	otherName := session + "." + other + ".2"
	missingName := session + "." + other + ".part"
	var seen []string
	fault := errors.New("fixture metadata failed")
	files := []os.DirEntry{
		lookupDirEntry{name: targetName, info: info, seen: &seen},
		lookupDirEntry{name: session + "." + other + ".2.extra", err: fault, seen: &seen},
		lookupDirEntry{name: missingName, err: os.ErrNotExist, seen: &seen},
		lookupDirEntry{name: otherName, err: fault, seen: &seen},
	}
	wantCalls := strings.Join([]string{targetName, missingName, otherName}, ",")
	for _, filter := range []string{"", target} {
		seen = nil
		got, err := collectCopies(dir, session, filter, files)
		if !errors.Is(err, fault) || got != nil || strings.Join(seen, ",") != wantCalls {
			t.Fatalf("filter=%q got=%+v err=%v info calls=%v", filter, got, err, seen)
		}
	}
	files[3] = lookupDirEntry{name: otherName, info: info, seen: &seen}
	seen = nil
	all, err := collectCopies(dir, session, "", files)
	if err != nil || len(all) != 2 || strings.Join(seen, ",") != wantCalls {
		t.Fatalf("general list: %+v %v calls=%v", all, err, seen)
	}
	seen = nil
	selected, err := collectCopies(dir, session, target, files)
	if err != nil || len(selected) != 1 || selected[0] != all[0] || strings.Join(seen, ",") != wantCalls {
		t.Fatalf("selected result: %+v %v calls=%v", selected, err, seen)
	}
}

func BenchmarkReadRetainedPageLookup(b *testing.B) {
	for _, count := range []int{1, 512} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			s := New(b.TempDir(), DefaultLimits)
			const body = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
			for i := range count {
				session := fmt.Sprintf("session_%d", i/64)
				handle := fmt.Sprintf("out_%032x", i)
				path := s.path(session, handle, fmt.Sprint(len(body)))
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				p, err := s.Read("session_0", "out_"+strings.Repeat("0", 32), Query{Offset: 8, Limit: 16})
				if err != nil || p.Data != body[8:24] || p.Offset != 8 || p.Next != 24 || p.Kept != int64(len(body)) || p.Total != p.Kept {
					b.Fatalf("page %+v err=%v", p, err)
				}
			}
		})
	}
}
