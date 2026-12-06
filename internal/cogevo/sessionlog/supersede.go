package sessionlog

import (
	"slices"
	"time"
)

// Supersede reorders a session ranking so that, among the sessions whose best unit matched exactly
// the same query terms as the top session, the most recently updated comes first (EXP-001
// revision R1). Sessions that match the same terms hold the same kind of evidence about the query;
// when such evidence was recorded more than once, the later record is the current one (a changed
// setting, a re-run command, a fixed error). Hits outside that group keep their order and follow
// the group. The rule has no parameter. updated reports a session's last update time.
func Supersede(hits []SessionHit, updated func(sessionID string) time.Time) []SessionHit {
	if len(hits) < 2 || len(hits[0].Units) == 0 {
		return hits
	}
	key := termSet(hits[0].Units[0].Matched)
	var group, rest []SessionHit
	for _, h := range hits {
		if len(h.Units) > 0 && slices.Equal(termSet(h.Units[0].Matched), key) {
			group = append(group, h)
		} else {
			rest = append(rest, h)
		}
	}
	slices.SortStableFunc(group, func(a, b SessionHit) int {
		return updated(b.SessionID).Compare(updated(a.SessionID))
	})
	return append(group, rest...)
}

func termSet(terms []string) []string {
	out := slices.Clone(terms)
	slices.Sort(out)
	return slices.Compact(out)
}
