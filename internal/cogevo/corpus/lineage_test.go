package corpus

import (
	"testing"
	"time"
)

// An OMP session resumed into a new file repeats its source's calls with their ids (EXP-008 §9 T1):
// the copy's repeated calls are not new events, its own later calls are, and the two sessions, with
// anything else sharing their ids, are one lineage. The earliest session owns an id even when a
// later-listed session holds it too, and equal start times fall back to id order, as in the replay.
func TestLineageAttributesCopiedCallsToTheEarliestSession(t *testing.T) {
	t0 := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	refs := []CallRef{
		{Session: "copy", Created: t0.Add(4 * time.Hour), Calls: []string{"a", "b", "d", "d"}},
		{Session: "orig", Created: t0, Calls: []string{"a", "b", "c"}},
		{Session: "other", Created: t0.Add(time.Hour), Calls: []string{"e"}},
		{Session: "child", Created: t0.Add(2 * time.Hour), Calls: []string{"a", "f"}},
		{Session: "tieB", Created: t0.Add(3 * time.Hour), Calls: []string{"g"}},
		{Session: "tieA", Created: t0.Add(3 * time.Hour), Calls: []string{"g"}},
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
	if l.Owner("b") != "orig" || l.Owner("d") != "copy" {
		t.Errorf("owners: b=%q d=%q", l.Owner("b"), l.Owner("d"))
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

	// A later session holding ids of two lineages joins them into one.
	l = NewLineage(append(refs, CallRef{Session: "bridge", Created: t0.Add(5 * time.Hour), Calls: []string{"g", "a"}}))
	if !l.Related("tieB", "copy") || !l.Related("bridge", "orig") || l.Related("other", "orig") {
		t.Error("a session sharing ids with two lineages must join them, and only them")
	}
	if n, s := l.Shared(); n != 1 || s != 6 {
		t.Errorf("Shared() after the bridge = %d, %d; want 1, 6", n, s)
	}
}
