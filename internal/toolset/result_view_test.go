package toolset

import (
	"bytes"
	"context"
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/streambuf"
)

// A stream result never repeats a byte, loses none the capture kept, and marks a gap as before.
func TestStreamViewHoldsTheOutputOnce(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	const head, tail = 24, 16
	for n := 0; n < 90; n++ {
		out := make([]byte, n)
		for i := range out {
			out[i] = "ab\n"[rng.Intn(3)]
		}
		b := streambuf.New(head, tail)
		for rest := out; len(rest) > 0; {
			k := 1 + rng.Intn(len(rest))
			_, _ = b.Write(rest[:k])
			rest = rest[k:]
		}
		s := b.Snapshot()
		// A command that could move to the background captured more and narrows it for the inline result.
		wide := streambuf.New(2*head, 3*tail)
		_, _ = wide.Write(out)
		w := wide.Snapshot()
		wh, wt := string(w.Head[:min(len(w.Head), head)]), string(w.Tail[max(0, len(w.Tail)-tail):])
		if wh != string(s.Head) || wt != string(s.Tail) {
			t.Fatalf("n=%d: narrowed capture differs", n)
		}
		v := streamView(string(s.Head), string(s.Tail), s.Total, s.Truncated)
		h, tl := v["head"].(string), v["tail"].(string)
		if n <= head+tail {
			if h != string(out) || tl != "" || v["truncated"] != false {
				t.Fatalf("n=%d head=%q tail=%q truncated=%v", n, h, tl, v["truncated"])
			}
			continue
		}
		if !bytes.HasPrefix(out, []byte(h)) || !bytes.HasSuffix(out, []byte(tl)) || v["truncated"] != true || h != string(s.Head) || tl != string(s.Tail) {
			t.Fatalf("n=%d: a gapped capture changed", n)
		}
	}
	// A total that does not match the parts proves nothing: the capture stays as it is.
	for _, total := range []int64{0, 3, 5, 100} {
		if v := streamView("abcd", "wxyz", total, false); v["head"] != "abcd" || v["tail"] != "wxyz" {
			t.Fatalf("total=%d: %v", total, v)
		}
	}
}

// Source and command text reaches the model as it is, not as HTML escapes, and still decodes to itself.
func TestTextResultsKeepMarkup(t *testing.T) {
	const src = "<a href=\"x\">1 && 2</a>\n"
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.html"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := New(Options{Workspace: root, Policy: "full"})
	if err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string]map[string]any{
		"read_file": {"path": "a.html"}, "search_text": {"query": "href"}, "bash": {"command": "cat a.html"},
	} {
		res, err := set.Execute(context.Background(), name, args, nil)
		if err != nil || !res.OK || strings.Contains(res.Content, `\u00`) || !strings.Contains(res.Content, "1 && 2</a>") || !json.Valid([]byte(res.Content)) {
			t.Fatalf("%s: %v %+v", name, err, res)
		}
	}
}
