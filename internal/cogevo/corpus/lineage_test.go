package corpus

import (
	"testing"
	"time"
)

// keys gives each id the content key a faithful copy repeats.
func keys(ids ...string) []CallKey {
	out := make([]CallKey, len(ids))
	for i, id := range ids {
		out[i] = CallKey{ID: id, Key: id + "\x00recorded"}
	}
	return out
}

// An OMP session resumed into a new file repeats its source's calls with their ids and content
// (EXP-008 §9 T1): the copy's repeated calls are not new events, its own later calls are, and the
// two sessions, with anything else sharing their calls, are one lineage. The earliest session owns
// a call even when a later-listed session holds it too, and equal start times fall back to id
// order, as in the replay.
func TestLineageAttributesCopiedCallsToTheEarliestSession(t *testing.T) {
	t0 := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	refs := []CallRef{
		{Session: "copy", Created: t0.Add(4 * time.Hour), Calls: keys("a", "b", "d", "d")},
		{Session: "orig", Created: t0, Calls: keys("a", "b", "c")},
		{Session: "other", Created: t0.Add(time.Hour), Calls: keys("e")},
		{Session: "child", Created: t0.Add(2 * time.Hour), Calls: keys("a", "f")},
		{Session: "tieB", Created: t0.Add(3 * time.Hour), Calls: keys("g")},
		{Session: "tieA", Created: t0.Add(3 * time.Hour), Calls: keys("g")},
	}
	l := NewLineage(refs)
	for _, c := range []struct {
		session, id string
		copied      bool
	}{
		{"orig", "a", false}, {"copy", "a", true}, {"copy", "b", true}, {"child", "a", true},
		{"copy", "d", false}, {"child", "f", false}, {"other", "e", false},
		{"tieA", "g", false}, {"tieB", "g", true}, {"copy", "", false}, {"copy", "zz", false},
	} {
		if got := l.Copied(c.session, c.id); got != c.copied {
			t.Errorf("Copied(%s, %s) = %v, want %v", c.session, c.id, got, c.copied)
		}
	}
	if l.Owner("copy", "b") != "orig" || l.Owner("copy", "d") != "copy" || l.Owner("other", "a") != "" {
		t.Errorf("owners: b=%q d=%q other/a=%q", l.Owner("copy", "b"), l.Owner("copy", "d"), l.Owner("other", "a"))
	}
	for _, c := range []struct {
		a, b    string
		related bool
	}{
		{"orig", "copy", true}, {"copy", "child", true}, {"orig", "orig", true}, {"other", "orig", false},
		{"tieA", "tieB", true}, {"tieA", "orig", false}, {"orig", "missing", false},
	} {
		if got := l.Related(c.a, c.b); got != c.related {
			t.Errorf("Related(%s, %s) = %v, want %v", c.a, c.b, got, c.related)
		}
	}
	if n, s := l.Shared(); n != 2 || s != 5 {
		t.Errorf("Shared() = %d lineages, %d sessions; want 2, 5", n, s)
	}
	if l.Collisions() != 0 {
		t.Errorf("Collisions() = %d with faithful copies only", l.Collisions())
	}

	// A later session holding calls of two lineages joins them into one.
	l = NewLineage(append(refs, CallRef{Session: "bridge", Created: t0.Add(5 * time.Hour), Calls: keys("g", "a")}))
	if !l.Related("tieB", "copy") || !l.Related("bridge", "orig") || l.Related("other", "orig") {
		t.Error("a session sharing calls with two lineages must join them, and only them")
	}
	if n, s := l.Shared(); n != 1 || s != 6 {
		t.Errorf("Shared() after the bridge = %d, %d; want 1, 6", n, s)
	}
}

// Independent calls can carry one id: TB2 probe providers emit fixed ids (`call_bash`, `probe1`), and
// an upstream derives `call_<n>_<hash>` from the call's name and arguments, so `list_dir {"path":
// "."}` has the same id in unrelated trials (EXP-008 §9 T3). The results differ; such a call is the
// session's own event and does not join the sessions. A copy of the second call joins only its source.
func TestLineageKeepsIndependentCallsThatReuseAnID(t *testing.T) {
	t0 := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	l := NewLineage([]CallRef{
		{Session: "trialA", Created: t0, Calls: []CallKey{{ID: "call_1_647d", Key: "call_1_647d\x00ls-of-A"}}},
		{Session: "trialB", Created: t0.Add(time.Hour), Calls: []CallKey{{ID: "call_1_647d", Key: "call_1_647d\x00ls-of-B"}, {ID: "x", Key: "x\x00k"}}},
		{Session: "forkB", Created: t0.Add(2 * time.Hour), Calls: []CallKey{{ID: "call_1_647d", Key: "call_1_647d\x00ls-of-B"}}},
	})
	if l.Copied("trialB", "call_1_647d") || l.Related("trialA", "trialB") {
		t.Error("an independent call reusing an id was taken for a copy")
	}
	if !l.Copied("forkB", "call_1_647d") || l.Owner("forkB", "call_1_647d") != "trialB" || !l.Related("forkB", "trialB") || l.Related("forkB", "trialA") {
		t.Error("a copy of trialB's call must be owned by trialB and join only trialB's lineage")
	}
	if l.Collisions() != 1 {
		t.Errorf("Collisions() = %d, want 1 (trialB's call)", l.Collisions())
	}
}
