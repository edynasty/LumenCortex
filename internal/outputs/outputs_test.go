package outputs

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func testStore(t *testing.T, limits Limits) *Store {
	t.Helper()
	return New(filepath.Join(t.TempDir(), "outputs"), limits)
}

// keep stores out as one published copy, written in random chunks.
func keep(t *testing.T, s *Store, session string, out []byte, rng *rand.Rand) (string, int64) {
	t.Helper()
	c := s.Capture(session)
	w := c.Writer("stdout")
	for rest := out; len(rest) > 0; {
		n := 1 + rng.IntN(len(rest))
		if got, err := w.Write(rest[:n]); got != n || err != nil {
			t.Fatalf("write %d: %d %v", n, got, err)
		}
		rest = rest[n:]
	}
	handle, kept := c.Publish("stdout", int64(len(out)), 0)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	return handle, kept
}

func names(t *testing.T, s *Store) []string {
	t.Helper()
	files, err := os.ReadDir(s.dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		out = append(out, f.Name())
	}
	return out
}

func TestDefaultStreamRetentionKeepsLastByteButNotOverflow(t *testing.T) {
	const limit = 16 << 20
	s := testStore(t, DefaultLimits)
	c := s.Capture("session_a")
	w := c.Writer("stdout")
	block := bytes.Repeat([]byte{'x'}, 64<<10)
	for range limit/len(block) - 1 {
		_, _ = w.Write(block)
	}
	_, _ = w.Write(block[:len(block)-1])
	_, _ = w.Write([]byte("yz"))
	handle, kept := c.Publish("stdout", limit+1, 0)
	if err := c.Close(); err != nil || kept != limit {
		t.Fatalf("kept=%d, err=%v", kept, err)
	}
	page, err := s.Read("session_a", handle, Query{Offset: limit - 2, Limit: 3})
	if err != nil || page.Data != "xy" || page.Next != limit || page.Total != limit+1 {
		t.Fatalf("last page: %+v, err=%v", page, err)
	}
	if _, err := s.Read("session_a", handle, Query{Offset: limit, Limit: 1}); !errors.Is(err, ErrRange) {
		t.Fatalf("byte past retention limit: %v", err)
	}
}

// Following next from offset 0 returns every kept byte once, in order, whatever the chunks it was
// written in, the page size and the content; text pages never split a character.
func TestPagesReturnEveryKeptByteOnce(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 0))
	text := []byte(strings.Repeat("line é 漢字 🙂 \"quoted\" \\ tab\t<&>\n", 900))
	binary := make([]byte, 40000)
	_, _ = rand.NewChaCha8([32]byte{}).Read(binary)
	latin1 := bytes.Repeat([]byte("caf\xe9 au lait\n"), 2000) // invalid UTF-8 without a NUL
	for name, out := range map[string][]byte{"text": text, "binary": binary, "latin1": latin1} {
		for _, streamBytes := range []int64{int64(len(out)) - 1, int64(len(out)), int64(len(out)) + 1, 1000} {
			s := testStore(t, Limits{StreamBytes: streamBytes, SessionBytes: 1 << 30, SessionFiles: 64, Files: 512})
			handle, kept := keep(t, s, "session_a", out, rng)
			want := min(int64(len(out)), streamBytes)
			if !ValidHandle(handle) || kept != want {
				t.Fatalf("%s: handle %q kept %d, want %d", name, handle, kept, want)
			}
			for next := int64(0); next < kept; {
				limit := 1 + rng.IntN(MaxPage)
				p, err := s.Read("session_a", handle, Query{Offset: next, Limit: limit})
				if err != nil {
					t.Fatal(err)
				}
				if p.Offset != next || p.Next <= next || p.Next-next > int64(limit+utf8.UTFMax-1) || p.Kept != kept || p.Total != int64(len(out)) {
					t.Fatalf("%s limit %d at %d: page %d..%d kept %d total %d", name, limit, next, p.Offset, p.Next, p.Kept, p.Total)
				}
				raw := out[p.Offset:p.Next]
				if p.Binary {
					if got, err := base64.StdEncoding.DecodeString(p.Data); err != nil || !bytes.Equal(got, raw) {
						t.Fatalf("%s: base64 page %d..%d differs (%v)", name, p.Offset, p.Next, err)
					}
				} else if p.Data != strings.ToValidUTF8(string(raw), "\uFFFD") || !utf8.ValidString(p.Data) || (p.Invalid == 0) != utf8.Valid(raw) {
					t.Fatalf("%s: text page %d..%d differs, invalid=%d", name, p.Offset, p.Next, p.Invalid)
				}
				if name == "text" && p.Next < kept && p.Invalid != 0 {
					t.Fatalf("page %d..%d split a character", p.Offset, p.Next)
				}
				next = p.Next
			}
			if _, err := s.Read("session_a", handle, Query{Offset: kept, Limit: 1}); !errors.Is(err, ErrRange) {
				t.Fatalf("offset past the kept bytes: %v", err)
			}
		}
	}
}

// The first page is binary, the next text. A rune across the boundary must not be
// returned first as part of the base64 data and again as text.
func TestBinaryToTextPagesDoNotRepeatBytes(t *testing.T) {
	out := []byte("\x00界y")
	for limit := 2; limit <= 3; limit++ {
		var got []byte
		for at := int64(0); at < int64(len(out)); {
			p, err := readPage(bytes.NewReader(out), int64(len(out)), int64(len(out)), Query{Offset: at, Limit: limit})
			if err != nil || p.Offset != at || p.Next <= at {
				t.Fatalf("limit %d, requested %d: got %d..%d, %v", limit, at, p.Offset, p.Next, err)
			}
			data := []byte(p.Data)
			if p.Binary {
				data, err = base64.StdEncoding.DecodeString(p.Data)
				if err != nil {
					t.Fatal(err)
				}
			}
			got = append(got, data...)
			at = p.Next
		}
		if !bytes.Equal(got, out) {
			t.Fatalf("limit %d: reconstructed %x, want %x", limit, got, out)
		}
	}
}

// An offset inside a character returns the page from the character's first byte.
func TestPageStartsAtACharacter(t *testing.T) {
	s := testStore(t, DefaultLimits)
	handle, _ := keep(t, s, "session_a", []byte("a🙂b"), rand.New(rand.NewPCG(1, 0)))
	for offset, want := range map[int64]string{0: "a🙂b", 1: "🙂b", 2: "🙂b", 4: "🙂b", 5: "b"} {
		p, err := s.Read("session_a", handle, Query{Offset: offset, Limit: 100})
		if err != nil || p.Data != want || p.Invalid != 0 || p.Next != 6 {
			t.Fatalf("offset %d: %+v %v, want %q", offset, p, err, want)
		}
	}
}

// Bytes JSON writes as six do not make a page several times its limit.
func TestPageOfControlBytesStaysBounded(t *testing.T) {
	s := testStore(t, DefaultLimits)
	handle, _ := keep(t, s, "session_a", bytes.Repeat([]byte{1}, 2*MaxPage), rand.New(rand.NewPCG(1, 0)))
	p, err := s.Read("session_a", handle, Query{Limit: MaxPage})
	raw, _ := json.Marshal(p.Data)
	if err != nil || p.Next == 0 || len(raw) > 2*MaxPage+2 {
		t.Fatalf("page of %d bytes takes %d in JSON: %v", p.Next, len(raw), err)
	}
}

func TestFindMovesToTheLineOfTheNextMatch(t *testing.T) {
	s := testStore(t, DefaultLimits)
	filler := strings.Repeat("noise\n", scanStep/6-2)
	out := "x needle 0\n" + filler + "at the edge of a step: needle 1\n" + filler + filler + "needle 2"
	handle, _ := keep(t, s, "session_a", []byte(out), rand.New(rand.NewPCG(1, 0)))
	var found []string
	for offset := int64(0); offset < int64(len(out)); {
		p, err := s.Read("session_a", handle, Query{Offset: offset, Limit: 64, Find: "needle"})
		if err != nil {
			t.Fatal(err)
		}
		if p.Match < 0 {
			t.Fatalf("no match from %d", offset)
		}
		if want := strings.Index(out[offset:], "needle") + int(offset); p.Match != int64(want) || p.Offset > p.Match || p.Offset < offset {
			t.Fatalf("from %d: match %d in page %d.., want %d", offset, p.Match, p.Offset, want)
		}
		found = append(found, strings.SplitN(p.Data, "\n", 2)[0])
		offset = p.Next
	}
	if fmt.Sprint(found) != "[x needle 0 at the edge of a step: needle 1 needle 2]" {
		t.Fatalf("found %q", found)
	}
	// A line start that leaves no room for the match, for its JSON size or a wide character, gives way to it.
	for _, lead := range []string{"\x01\x01\x01", "🙂", "é"} {
		handle, _ := keep(t, s, "session_c", []byte(lead+"X"), rand.New(rand.NewPCG(1, 0)))
		for limit := 1; limit <= 8; limit++ {
			p, err := s.Read("session_c", handle, Query{Limit: limit, Find: "X"})
			if err != nil || p.Match != int64(len(lead)) || p.Next != p.Match+1 || !strings.HasSuffix(p.Data, "X") {
				t.Fatalf("after %q, limit %d: %+v %v", lead, limit, p, err)
			}
		}
	}
	p, err := s.Read("session_a", handle, Query{Limit: 64, Find: "absent"})
	if err != nil || p.Match != -1 || p.Data != "" {
		t.Fatalf("absent: %+v %v", p, err)
	}
	// Every position of a match around the end of the first step, which reads len(needle) bytes more, is found.
	for shift := -12; shift <= 6; shift++ {
		out := strings.Repeat(".", scanStep-shift) + "needle"
		handle, _ := keep(t, s, "session_b", []byte(out), rand.New(rand.NewPCG(1, 0)))
		if p, err := s.Read("session_b", handle, Query{Limit: 64, Find: "needle"}); err != nil || p.Match != int64(scanStep-shift) {
			t.Fatalf("shift %d: %d %v", shift, p.Match, err)
		}
	}
}

// A new command makes room by removing the session's oldest copies, never more than the limits ask and
// never another session's unless the directory itself is full.
func TestLimitsRemoveTheOldestCopies(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 0))
	age := time.Now().Add(-time.Hour)
	add := func(s *Store, session string, size int) string {
		handle, _ := keep(t, s, session, bytes.Repeat([]byte("x"), size), rng)
		for _, e := range must(s.list(session)) {
			if e.handle == handle {
				if err := os.Chtimes(e.path, age, age); err != nil {
					t.Fatal(err)
				}
			}
		}
		age = age.Add(time.Minute)
		return handle
	}
	held := func(s *Store, session, handle string) bool {
		_, err := s.Read(session, handle, Query{Limit: 1})
		if err != nil && !errors.Is(err, ErrGone) {
			t.Fatal(err)
		}
		return err == nil
	}
	t.Run("bytes", func(t *testing.T) {
		s := testStore(t, Limits{StreamBytes: 100, SessionBytes: 500, SessionFiles: 64, Files: 512})
		other := add(s, "session_b", 100)
		var handles []string
		for i := range 9 {
			handles = append(handles, add(s, "session_a", 100))
			var used int64
			for _, e := range must(s.list("session_a")) {
				used += e.size
			}
			if used > 500 {
				t.Fatalf("copy %d: %d bytes kept", i, used)
			}
		}
		// Two streams of 100 are reserved for the last command, which used one.
		for i, h := range handles {
			if held(s, "session_a", h) != (i >= 5) {
				t.Fatalf("copy %d of 9 held=%v", i, held(s, "session_a", h))
			}
		}
		if !held(s, "session_b", other) {
			t.Fatal("another session's copy was removed")
		}
	})
	t.Run("files", func(t *testing.T) {
		s := testStore(t, Limits{StreamBytes: 100, SessionBytes: 1 << 20, SessionFiles: 4, Files: 6})
		b1, b2 := add(s, "session_b", 1), add(s, "session_b", 1)
		for range 8 {
			add(s, "session_a", 1)
		}
		if n := len(must(s.list("session_a"))); n > 4 || !held(s, "session_b", b2) {
			t.Fatalf("%d copies of the busy session, other session held %v %v", n, held(s, "session_b", b1), held(s, "session_b", b2))
		}
		for _, session := range []string{"session_c", "session_d", "session_e"} {
			add(s, session, 1)
			if n := len(must(s.list(""))); n > 6 {
				t.Fatalf("%d copies in the directory", n)
			}
		}
		if held(s, "session_b", b1) {
			t.Fatal("the directory's oldest copy outlived newer ones")
		}
	})
	t.Run("residue of a crash", func(t *testing.T) {
		s := testStore(t, DefaultLimits)
		_, _ = s.Capture("session_a").Writer("stdout").Write([]byte("lost with the process"))
		live := s.Capture("session_b")
		_, _ = live.Writer("stdout").Write([]byte("still running"))
		add(s, "session_a", 1)
		if n := len(must(s.list("session_a"))); n != 1 {
			t.Fatalf("%d files, want only the finished copy", n)
		}
		if handle, _ := live.Publish("stdout", 13, 0); !held(s, "session_b", handle) {
			t.Fatal("another session's running copy was removed")
		}
	})
}

func must(entries []entry, err error) []entry {
	if err != nil {
		panic(err)
	}
	return entries
}

// A disk that cannot keep the output never fails the command's writes, and what the copy reports is what
// it holds.
func TestAFailingDiskShortensTheCopy(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c := New(filepath.Join(blocked, "outputs"), DefaultLimits).Capture("session_a")
	if n, err := c.Writer("stdout").Write([]byte("abc")); n != 3 || err != nil {
		t.Fatalf("write: %d %v", n, err)
	}
	if handle, kept := c.Publish("stdout", 3, 0); handle != "" || kept != 0 || c.Close() == nil {
		t.Fatalf("published %q with %d bytes on a directory that cannot exist", handle, kept)
	}

	s := testStore(t, DefaultLimits)
	c = s.Capture("session_a")
	w := c.Writer("stdout").(*writer)
	_, _ = w.Write([]byte("kept"))
	w.err = errors.New("disk full")
	if n, err := w.Write([]byte("lost")); n != 4 || err != nil {
		t.Fatalf("write on a full disk: %d %v", n, err)
	}
	handle, kept := c.Publish("stdout", 8, 2)
	if p, err := s.Read("session_a", handle, Query{Limit: 100}); err != nil || kept != 4 || p.Data != "kept" || p.Kept != 4 || p.Total != 8 {
		t.Fatalf("kept %d: %+v %v", kept, p, err)
	}
	if err := c.Close(); err == nil {
		t.Fatal("the failure is not reported")
	}
	// A copy that ends inside what the result shows is worth nothing.
	c = s.Capture("session_a")
	_, _ = c.Writer("stdout").Write([]byte("kept"))
	if handle, _ := c.Publish("stdout", 8, 4); handle != "" || len(names(t, s)) != 1 {
		t.Fatalf("published %q, files %q", handle, names(t, s))
	}
}

// Only the exact handle, under the session that holds it, opens a finished copy.
func TestAHandleOpensOnlyItsSessionsFinishedCopy(t *testing.T) {
	s := testStore(t, DefaultLimits)
	handle, _ := keep(t, s, "session_a", []byte("private"), rand.New(rand.NewPCG(1, 0)))
	running := s.Capture("session_a")
	w := running.Writer("stdout").(*writer)
	_, _ = w.Write([]byte("partial"))
	for _, c := range []struct {
		session, handle string
		want            error
	}{
		{"session_b", handle, ErrGone},
		{"session_a", w.handle, ErrGone},
		{"session_a", handle[:len(handle)-1], ErrUnavailable},
		{"session_a", handle + ".7", ErrUnavailable},
		{"session_a", "../" + handle, ErrUnavailable},
		{"session_a", "*", ErrUnavailable},
		{"", handle, ErrUnavailable},
		{"..", handle, ErrUnavailable},
	} {
		if p, err := s.Read(c.session, c.handle, Query{Limit: 100}); !errors.Is(err, c.want) || p.Data != "" {
			t.Errorf("%q %q: %+v %v, want %v", c.session, c.handle, p, err, c.want)
		}
	}
	if err := running.Close(); err != nil || len(names(t, s)) != 1 {
		t.Fatalf("an unpublished copy stayed: %q %v", names(t, s), err)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]fs.FileMode{s.dir: 0o700, filepath.Join(s.dir, names(t, s)[0]): 0o600} {
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
				t.Fatalf("%s: %v %v, want %v", path, info.Mode(), err, want)
			}
		}
	}
}

func TestDeletionCoversUnpublishedMentions(t *testing.T) {
	s := testStore(t, DefaultLimits)
	other := New(s.dir, DefaultLimits)
	live := other.Capture("session_b")
	_, _ = live.Writer("stdout").Write([]byte("session_a private"))
	_, _ = live.Writer("stderr").Write([]byte("unrelated"))
	if err := s.Remove([]string{"session_a"}); err != nil {
		t.Fatal(err)
	}
	if h, _ := live.Publish("stdout", 17, 0); h != "" {
		t.Error("a cross-session copy naming the deleted session was published after cleanup")
	}
	h, _ := live.Publish("stderr", 9, 0)
	if p, err := s.Read("session_b", h, Query{Limit: 10}); err != nil || p.Data != "unrelated" {
		t.Fatalf("unrelated output: %q, %v", p.Data, err)
	}
	_ = live.Close()
	if files := names(t, s); len(files) != 1 {
		t.Fatalf("%d files after deletion; wanted only the unrelated stream", len(files))
	}
}

func TestKeptOutputDirectoryMustNotBeALink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating links may require additional privileges")
	}
	out := testStore(t, DefaultLimits)
	h, _ := keep(t, out, "session_a", []byte("outside"), rand.New(rand.NewPCG(1, 0)))
	s := testStore(t, DefaultLimits)
	if err := os.Symlink(out.dir, s.dir); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Read("session_a", h, Query{Limit: 20}); err == nil || p.Data != "" {
		t.Error("read through a linked output directory")
	}
	c := s.Capture("session_b")
	_, _ = c.Writer("stdout").Write([]byte("private"))
	if h, _ := c.Publish("stdout", 7, 0); h != "" || c.Close() == nil {
		t.Error("stored a private copy through a linked output directory")
	}
	if err := s.Remove([]string{"session_a"}); err == nil {
		t.Error("deletion followed a linked output directory")
	}
	if p, err := out.Read("session_a", h, Query{Limit: 20}); err != nil || p.Data != "outside" || len(names(t, out)) != 1 {
		t.Fatalf("foreign directory modified: %v", err)
	}
}

func TestSweepAndRemove(t *testing.T) {
	s := testStore(t, DefaultLimits)
	rng := rand.New(rand.NewPCG(1, 0))
	for _, session := range []string{"session_a", "session_ab", "session_gone", "session_old"} {
		keep(t, s, session, []byte(session), rng)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(must(s.list("session_old"))[0].path, old, old); err != nil {
		t.Fatal(err)
	}
	exists := func(id string) (bool, error) { return id != "session_gone", nil }
	if err := s.Sweep(time.Now().Add(-24*time.Hour), exists); err != nil {
		t.Fatal(err)
	}
	if n := len(must(s.list(""))); n != 2 || len(must(s.list("session_gone"))) != 0 || len(must(s.list("session_old"))) != 0 {
		t.Fatalf("after the sweep: %q", names(t, s))
	}
	if err := s.Sweep(time.Now().Add(time.Hour), func(string) (bool, error) { return false, errors.New("database is closed") }); err == nil || len(names(t, s)) != 2 {
		t.Fatalf("a failed lookup removed copies: %v %q", err, names(t, s))
	}
	if files, err := s.Files([]string{"session_a"}); err != nil || len(files) != 1 {
		t.Fatalf("files %q %v", files, err)
	}
	// What another session kept goes too when it names the deleted one: it may hold a copy of its content.
	keep(t, s, "session_b", []byte(strings.Repeat("x", scanStep-3)+"session_none printed this"), rng)
	keep(t, s, "session_b", []byte("unrelated"), rng)
	if err := s.Remove([]string{"session_x", "session_none"}); err != nil {
		t.Fatal(err)
	}
	if left := must(s.list("session_b")); len(left) != 1 || left[0].size != int64(len("unrelated")) || len(must(s.list("session_a"))) != 1 {
		t.Fatalf("after a named session's removal: %q", names(t, s))
	}
	if err := s.Remove([]string{"session_a", "session_b"}); err != nil {
		t.Fatal(err)
	}
	if left := must(s.list("")); len(left) != 0 {
		t.Fatalf("after the removal: %q", names(t, s))
	}
}
