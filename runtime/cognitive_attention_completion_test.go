package runtime

import (
	"context"
	"testing"

	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestCompletionAttentionSelectsTaskBeforeLocatorBudget(t *testing.T) {
	f := newCognitionFixture(t, true)
	source := f.run(t, "inspect service port", cogAnswer("service listens on 8080"))
	adopted := f.adoptFacts(t, source, portFact("8080"))
	if adopted.Qualified != 1 {
		t.Fatalf("origin not qualified: %+v", adopted)
	}
	id := adopted.Inserted[0]
	p := scripted(func(protocol.ProviderRequest) protocol.ProviderResponse {
		return cogStep("miss", "read_knowledge", `{"query":"encryption policy"}`)
	}, func(protocol.ProviderRequest) protocol.ProviderResponse {
		if obs := f.observations(t, id); len(obs) != 1 {
			t.Errorf("no-match query or Start ran a check: %+v", obs)
		}
		return cogStep("hit", "read_knowledge", `{"query":"service port"}`)
	})
	consumer := f.run(t, "use the service port", p)
	assertNoCognitionNotice(t, p.request(t, 0), id)
	if list := listedKnowledge(t, p.request(t, 1), "miss"); len(list) != 0 {
		t.Fatalf("unrelated knowledge selected: %+v", list)
	}
	if got := listedApplicability(listedKnowledge(t, p.request(t, 2), "hit"), id); got != knowledge.Current {
		t.Fatalf("relevant checked knowledge missing: %s", got)
	}
	if n := countRows(t, f.engine, `SELECT count(*) FROM derived_origins WHERE session_id=? AND source_ref=?`, consumer, adopted.MaintenanceSessionID); n == 0 {
		t.Fatal("a search match without a cited path still depends on the maintenance session")
	}
	// The same principle applies to explicit Experience recall. Shared tokens
	// select the observed procedure without requiring its whole original title.
	n, _ := expValidated(t, f, "build marker procedure")
	reader := expNewSession(t, f, "reuse marker")
	matches, err := f.engine.RecallExperiences(context.Background(), reader, "marker build", 8)
	if err != nil || len(matches) != 1 || matches[0].ID != n.ID {
		t.Fatalf("related experience not recalled: %+v %v", matches, err)
	}
	matches, err = f.engine.RecallExperiences(context.Background(), reader, "unrelated encryption policy", 8)
	if err != nil || len(matches) != 0 {
		t.Fatalf("unrelated experience recalled: %+v %v", matches, err)
	}
}
