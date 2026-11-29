package session

import (
	"context"
	"testing"
)

func TestRequestEffortIsDurableAtAdmissionAndContainsNoProviderText(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	gapSession(t, s, "s", "running", "")
	want := RequestEffort{Source: "heuristic", Requested: "auto", Resolved: "high", Effective: "low", Encoding: "budget:1024"}
	a := mainAdmission("s", "first")
	a.Effort = &want
	admit(t, s, a)
	visible := assistant("visible")
	if _, err := s.AppendAnswered(ctx, "s", "first", visible); err != nil {
		t.Fatal(err)
	}
	a.RequestID = "lost-reply"
	admit(t, s, a)
	for _, invalid := range []RequestEffort{
		{Source: "override", Requested: "high", Effective: "low", Encoding: "named:low"},
		{Source: "heuristic", Requested: "auto", Resolved: "low", Effective: "max", Encoding: "named:max"},
		{Source: "default", Requested: "low", Effective: "low", Encoding: "PRIVATE-PROVIDER-TEXT"},
		{Source: "PRIVATE-PROVIDER-TEXT", Requested: "high"},
	} {
		a.RequestID, a.Effort = "bad", &invalid
		if _, err := s.AdmitRequest(ctx, a); err == nil {
			t.Fatalf("invalid evidence accepted: %+v", invalid)
		}
	}
	if n := count(t, s, `SELECT count(*) FROM request_envelopes`); n != 2 {
		t.Fatalf("invalid admissions left rows; total=%d", n)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if _, err := s2.Reconcile(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	for id, state := range map[string]RequestState{"first": RequestAnswered, "lost-reply": RequestUnknown} {
		env, err := s2.Request(ctx, id)
		if err != nil || env.State != state || env.Effort == nil || *env.Effort != want || len(env.Decision) != 0 {
			t.Fatalf("reopened %s: %+v %v", id, env, err)
		}
	}
	rows := rowsOf(t, s2, "s")
	if len(rows) != 1 || rows[0].Content != visible.Content || rows[0].Role != "assistant" {
		t.Fatalf("effort evidence entered recovery messages: %+v", rows)
	}
}
