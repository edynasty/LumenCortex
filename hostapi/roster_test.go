package hostapi

import "testing"

func TestRosterNegotiation(t *testing.T) {
	for _, action := range []string{"appoint", "clone", "update", "archive", "list"} {
		name := "bot.roster." + action
		m, ok := LookupMethod(name)
		if !ok || !IsBotMethod(name) || MethodAvailableAt(m, 24) || !MethodAvailableAt(m, 25) {
			t.Error("bad 1.25 negotiation", name)
		}
	}
}
