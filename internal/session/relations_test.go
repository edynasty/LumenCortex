package session

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestRelationsAndCheckpointsPersistAndCascade(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ctx := context.Background()
	if err := store.Create(ctx, Session{ID: "parent", Goal: "parent", Status: "created"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(ctx, Session{ID: "child", Goal: "child", Status: "created"}); err != nil {
		t.Fatal(err)
	}

	if err := store.AddRelation(ctx, Relation{
		ParentSessionID: "parent",
		ChildSessionID:  "child",
		Kind:            "subagent",
		Metadata:        json.RawMessage(`{"role":"research"}`),
	}); err != nil {
		t.Fatal(err)
	}

	parent, err := store.ParentRelation(ctx, "child")
	if err != nil {
		t.Fatal(err)
	}
	if parent.ParentSessionID != "parent" || parent.ChildSessionID != "child" || parent.Kind != "subagent" {
		t.Fatalf("relation=%#v", parent)
	}

	children, err := store.ChildRelations(ctx, "parent", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(children) != 1 || children[0].ChildSessionID != "child" {
		t.Fatalf("children=%#v", children)
	}
	count, err := store.CountChildren(ctx, "parent", "subagent")
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("count=%d", count)
	}

	first, err := store.AppendCheckpoint(ctx, "parent", "before-subagent", map[string]any{"step": 1})
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.AppendCheckpoint(ctx, "parent", "after-subagent", map[string]any{"step": 2})
	if err != nil {
		t.Fatal(err)
	}
	if first.Seq != 0 || second.Seq != 1 {
		t.Fatalf("checkpoint seq=%d,%d", first.Seq, second.Seq)
	}
	checkpoints, err := store.Checkpoints(ctx, "parent", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(checkpoints) != 2 || checkpoints[0].Seq != 1 || checkpoints[1].Seq != 0 {
		t.Fatalf("checkpoints=%#v", checkpoints)
	}

	if _, err := store.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, "parent"); err != nil {
		t.Fatal(err)
	}
	var relations int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_relations`).Scan(&relations); err != nil {
		t.Fatal(err)
	}
	if relations != 0 {
		t.Fatalf("relations after parent delete=%d", relations)
	}
	var checkpointCount int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_checkpoints WHERE session_id = ?`, "parent").Scan(&checkpointCount); err != nil {
		t.Fatal(err)
	}
	if checkpointCount != 0 {
		t.Fatalf("checkpoints after parent delete=%d", checkpointCount)
	}
}

func TestUsageLedgerCountsSubtreeOnceAndSeparatesUnknownPrices(t *testing.T) {
	ctx := t.Context()
	s := provStore(t)
	for _, id := range []string{"root", "child", "grandchild", "other", "withdrawn", "hidden"} {
		v := Session{ID: id, Status: "completed", Goal: "PRIVATE"}
		if id == "root" {
			// One priced step, plus tokens from a metered discard not in agent_steps.
			v.Usage = json.RawMessage(`{"requests":2,"promptTokens":16,"completionTokens":4,"totalTokens":20,"inputUsage":{"cacheRead":{"tokens":3}}}`)
		}
		if err := s.Create(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []Relation{
		{ParentSessionID: "root", ChildSessionID: "child"},
		{ParentSessionID: "child", ChildSessionID: "grandchild", Kind: "execution"},
		{ParentSessionID: "root", ChildSessionID: "withdrawn"},
		{ParentSessionID: "withdrawn", ChildSessionID: "hidden"},
	} {
		if err := s.AddRelation(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	addFence(t, s, "session", "withdrawn")
	reach(t, s, "root", "accepted", PurposeMain, RequestAnswered)
	reach(t, s, "root", "discarded", PurposeMain, RequestUnknown)
	reach(t, s, "root", "unsent", PurposeMain, RequestFailed)
	reach(t, s, "root", "in-flight", PurposeMain, RequestAdmitted)
	read := 1.0
	price := &config.Cost{Input: 2, Output: 4, CacheRead: &read}
	u := protocol.Usage{PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12, InputUsage: &protocol.InputUsage{
		Ordinary: protocol.TokenBucket{Tokens: 7, Known: 1}, Read: protocol.TokenBucket{Tokens: 3, Known: 1},
		WriteNotApplicable: 1, CompleteInputs: 1, CompleteOutputs: 1,
	}}
	if ExactUsagePrice(u, &config.Cost{Input: 2, Output: 4}) != nil || ExactUsagePrice(u, nil) != nil {
		t.Fatal("missing cache tariff or missing catalog returned a price")
	}
	for _, id := range []string{"root", "child", "other", "withdrawn", "hidden"} {
		var usd *float64
		if id == "root" {
			usd = ExactUsagePrice(u, price)
		}
		if err := s.AppendStep(ctx, id, 1, struct {
			protocol.Usage
			Price *float64 `json:"pricedUsd,omitempty"`
		}{u, usd}); err != nil {
			t.Fatal(err)
		}
	}
	admit(t, s, RequestAdmission{SessionID: "grandchild", RequestID: "summary", Purpose: PurposeCompaction})
	st, err := AuxiliaryAnswer(u, price)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SettleRequest(ctx, "summary", st); err != nil {
		t.Fatal(err)
	}
	self, below, err := s.UsageLedger(ctx, "root")
	if err != nil || self != (protocol.UsageTotals{Requests: 3, InputTokens: 16, CachedTokens: 3, OutputTokens: 4, PricedUSD: 25e-6, UnpricedTokens: 8}) ||
		below != (protocol.UsageTotals{Requests: 2, InputTokens: 20, CachedTokens: 6, OutputTokens: 4, PricedUSD: 25e-6, UnpricedTokens: 12}) {
		t.Fatalf("self=%+v descendants=%+v err=%v", self, below, err)
	}
	if _, _, err := s.UsageLedger(ctx, "withdrawn"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("withdrawn root was readable: %v", err)
	}
}

// A privacy fence is a revocation too: a deleted session is neither a readable root nor part of an
// ancestor's subtree, so no receipt counts it again.
func TestUsageLedgerStopsAtPrivacyFences(t *testing.T) {
	ctx := t.Context()
	s := provStore(t)
	usage := json.RawMessage(`{"requests":1,"promptTokens":10,"completionTokens":2}`)
	for _, id := range []string{"root", "child", "private"} {
		if err := s.Create(ctx, Session{ID: id, Status: "completed", Goal: "PRIVATE", Usage: usage}); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []Relation{
		{ParentSessionID: "root", ChildSessionID: "child"},
		{ParentSessionID: "child", ChildSessionID: "private"},
	} {
		if err := s.AddRelation(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	addFence(t, s, "privacy", "private")
	want := protocol.UsageTotals{Requests: 1, InputTokens: 10, OutputTokens: 2, UnpricedTokens: 12}
	self, below, err := s.UsageLedger(ctx, "root")
	if err != nil || self != want || below != want {
		t.Fatalf("self=%+v descendants=%+v err=%v", self, below, err)
	}
	if _, _, err := s.UsageLedger(ctx, "private"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("privacy-fenced root was readable: %v", err)
	}
	// A cleaned privacy record is audit history. The session fence remains
	// authoritative until an explicit re-import supersedes it.
	if _, err := s.db.Exec(`UPDATE source_fences SET state='cleaned' WHERE scope_kind='privacy' AND scope_ref='private'`); err != nil {
		t.Fatal(err)
	}
	if own, _, err := s.UsageLedger(ctx, "private"); err != nil || own != want {
		t.Fatalf("cleaned history blocked new usage: %+v %v", own, err)
	}
	if _, tree, err := s.UsageLedger(ctx, "root"); err != nil || tree.Requests != 2 || tree.InputTokens != 20 {
		t.Fatalf("missing descendant after re-import: %+v %v", tree, err)
	}
	addFence(t, s, "session", "private")
	if _, _, err := s.UsageLedger(ctx, "private"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cleaned history bypassed session fence: %v", err)
	}
}

func TestSubagentTreeMissingRelationTarget(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	for _, id := range []string{"parent", "next"} {
		if err := s.Create(ctx, Session{ID: id, Status: "completed"}); err != nil {
			t.Fatal(err)
		}
	}
	// Simulate an older, inconsistent database. A missing row doesn't spend
	// the Host's node budget and doesn't turn into an invented session.
	if _, err := s.db.Exec(`PRAGMA foreign_keys=OFF;
		INSERT INTO session_relations VALUES ('missing','parent','subagent','1','{}'), ('next','parent','execution','2','{}');
		PRAGMA foreign_keys=ON`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SubagentTree(ctx, "parent", 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ordinary tree: %v", err)
	}
	tree, incomplete, err := s.SubagentTree(ctx, "parent", 4096)
	if err != nil || !incomplete || len(tree) != 1 || tree[0].Session.ID != "next" {
		t.Fatalf("Host tree: %+v, incomplete=%t, err=%v", tree, incomplete, err)
	}
}

func TestRelationRejectsSelfReference(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Create(context.Background(), Session{ID: "same", Goal: "same", Status: "created"}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddRelation(context.Background(), Relation{
		ParentSessionID: "same",
		ChildSessionID:  "same",
		Kind:            "subagent",
	}); err == nil {
		t.Fatal("expected self relation rejection")
	}
}

func TestCheckpointRetentionIsBounded(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ctx := context.Background()
	if err := store.Create(ctx, Session{ID: "bounded", Goal: "bounded", Status: "created"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 240; i++ {
		if _, err := store.AppendCheckpoint(ctx, "bounded", "agent.safe", map[string]any{"i": i}); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_checkpoints WHERE session_id = ?`, "bounded").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 200 {
		t.Fatalf("retained checkpoints=%d want=200", count)
	}
	items, err := store.Checkpoints(ctx, "bounded", 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 200 || items[0].Seq != 239 || items[len(items)-1].Seq != 40 {
		t.Fatalf("checkpoint window=%#v ... %#v", items[0], items[len(items)-1])
	}
}
