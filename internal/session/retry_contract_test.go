package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

// RetryContract: the stored form is typed and bounded. Unknown keys, negative counts and malformed model keys are
// refused on decode, and the public session JSON carries none of it.
func TestRetryContractStoresOnlyBoundedTypedFields(t *testing.T) {
	c := RetryContract{Limit: 2, Used: 1, Pending: true, NotBefore: map[config.ModelRef]time.Time{"p/m": time.Unix(100, 0).UTC()}}
	applyRetryObservation(&c, RetryObservation{Model: "p/m", Refusal: OptionRefusal{Route: sha("a"), Reason: protocol.ReasonCacheUnsupported}})
	applyRetryObservation(&c, RetryObservation{Model: "p/native", Refusal: OptionRefusal{Route: sha("b"), Reason: protocol.ReasonRetentionUnsupported, Value: "1h"}})
	raw, err := c.encode()
	if err != nil {
		t.Fatal(err)
	}
	back, err := decodeRetryContract(raw)
	if err != nil || back.Limit != 2 || back.Used != 1 || !back.Pending || len(back.Refusals) != 2 || !slices.Equal(back.Refusals, c.Refusals) {
		t.Fatalf("round trip %+v err=%v", back, err)
	}
	for _, bad := range []string{
		`{"limit":1,"used":0,"extra":"provider text"}`,
		`{"limit":1,"used":0} {}`,
		`{"optionRefusals":[{"route":"https://private.invalid/","reason":"cache_parameter_unsupported"}]}`,
		`{"optionRefusals":[{"route":"` + sha("a") + `","reason":"other"}]}`,
		`{"optionRefusals":[{"route":"` + sha("a") + `","reason":"cache_parameter_unsupported","value":"key"}]}`,
		`{"optionRefusals":[{"route":"` + sha("a") + `","reason":"cache_retention_unsupported","value":"5m"}]}`,
		`{"optionRefusals":[{"route":"` + sha("a") + `","reason":"service_tier_unsupported","value":"none"}]}`,
		`{"optionRefusals":[{"route":"` + sha("a") + `","reason":"service_tier_unsupported","value":"flex"},{"route":"` + sha("a") + `","reason":"service_tier_unsupported","value":"flex"}]}`,
		`{"limit":-1,"used":0}`,
		`{"limit":1,"used":-2}`,
		`{"limit":1,"used":0,"cacheOff":{"no-slash":true}}`,
		`{"limit":1,"used":0,"retentionOff":{"no-slash":true}}`,
		`{"limit":1,"used":0,"tierOff":{"no-slash":true}}`,
		`{"limit":1,"used":0,"tierOffByValue":{"no-slash":["priority"]}}`,
		`{"limit":1,"used":0,"tierOffByValue":{"p/m":["none"]}}`,
		`{"limit":1,"used":0,"tierOffByValue":{"p/m":["provider text"]}}`,
		`{"limit":1,"used":0,"tierOffByValue":{"p/m":["flex","flex"]}}`,
		`{"limit":1,"used":0,"cacheOff":{"p/` + strings.Repeat("m", config.MaxModelKeyBytes+1) + `":true}}`,
	} {
		if _, err := decodeRetryContract(bad); err == nil {
			t.Fatalf("stored contract %s was accepted", bad)
		}
	}
	if _, err := (RetryContract{Limit: 1, NotBefore: map[config.ModelRef]time.Time{"bad\x01ref": time.Unix(1, 0)}}).encode(); err == nil {
		t.Fatal("a control character in a model key was encoded")
	}
}

func TestRefusalHistoryCannotBlockFreshTurnSettlement(t *testing.T) {
	ctx := t.Context()
	store, err := Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	gapSession(t, store, "s", "completed", "")
	c := RetryContract{Limit: 2, Used: 1}
	for i := range maxOptionRefusals {
		applyRetryObservation(&c, RetryObservation{Model: "p/m", Refusal: OptionRefusal{Route: config.Digest([]byte(fmt.Sprint(i))), Reason: protocol.ReasonCacheUnsupported}})
	}
	raw, err := c.encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE sessions SET retry_contract_json = ? WHERE id = 's'`, raw); err != nil {
		t.Fatal(err)
	}
	admission, err := store.AdmitRun(ctx, "s", "turn", CognitionInherit, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.BeginRun(ctx, "s", RunStart{RunID: "turn", Admission: &admission, RetryLimit: &c.Limit, Input: &protocol.Message{Role: "user", Content: "continue"}}); err != nil {
		t.Fatal(err)
	}
	owner := RunOwner{SessionID: "s", RunID: "turn", Epoch: 1}
	options := []OptionRefusal{
		{Route: sha("a"), Reason: protocol.ReasonRetentionUnsupported, Value: "24h"},
		{Route: sha("a"), Reason: protocol.ReasonCacheUnsupported},
		{Route: sha("a"), Reason: protocol.ReasonServiceTierUnsupported, Value: "flex"},
	}
	for i, option := range options {
		id := fmt.Sprintf("attempt%d", i)
		a := mainAdmission("s", id)
		a.RunID = owner.RunID
		obs := RetryObservation{Owner: owner, Model: "p/new", Refusal: option}
		admit(t, store, a)
		if err := store.SettleRequest(ctx, id, Settlement{To: RequestUnknown, Reason: "option", Retry: &obs}); err != nil {
			t.Fatal(err)
		}
	}
	a := mainAdmission("s", "retry")
	a.RunID = owner.RunID
	admit(t, store, a)
	if _, err := store.AppendAnswered(ctx, "s", "retry", protocol.Message{Role: "assistant", Content: "done"}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, "s")
	if err != nil || got.Retry == nil || got.Retry.Used != 0 || got.Retry.Limit != 2 || len(got.Retry.Refusals) != maxOptionRefusals ||
		!slices.Equal(got.Retry.Refusals[:maxOptionRefusals-len(options)], c.Refusals[len(options):]) || !slices.Equal(got.Retry.Refusals[maxOptionRefusals-len(options):], options) {
		t.Fatalf("refusals corrupted retry accounting: %v, %+v", err, got.Retry)
	}
}

func TestOversizeOptionalRefusalsPreserveMandatoryRetryState(t *testing.T) {
	until := time.Now().UTC().Add(time.Minute)
	c := RetryContract{Limit: 3, Used: 2, Pending: true, NotBefore: map[config.ModelRef]time.Time{"p/m": until}}
	for i := range 40 {
		ref := config.ModelRef(fmt.Sprintf("p/%d%s", i, strings.Repeat("&", 185)))
		c.NotBefore[ref] = until
	}
	for i := range maxOptionRefusals {
		applyRetryObservation(&c, RetryObservation{Model: "p/m", Refusal: OptionRefusal{Route: config.Digest([]byte(fmt.Sprint(i))), Reason: protocol.ReasonCacheUnsupported}})
	}
	raw, err := c.encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeRetryContract(raw)
	if err != nil || len(raw) > 65536 || got.Used != 2 || got.Limit != 3 || !got.Pending || !got.NotBefore["p/m"].Equal(until) || len(got.NotBefore) != len(c.NotBefore) || len(got.Refusals) >= len(c.Refusals) {
		t.Fatalf("mandatory state lost on overflow: %v", err)
	}
}

func TestRetryContractLegacyRefusalsHaveNoRouteAuthority(t *testing.T) {
	c, err := decodeRetryContract(`{"limit":2,"used":1,"pending":true,"notBefore":{"p/m":"2030-01-01T00:00:00Z"},
		"cacheOff":{"p/m":true},"retentionOff":{"p/m":true},"tierOff":{"p/m":true},"tierOffByValue":{"p/m":["flex"]}}`)
	if err != nil || len(c.Refusals) != 0 {
		t.Fatalf("a legacy hint acquired a route: %+v err=%v", c, err)
	}
	for _, tier := range []string{"priority", "flex", "priority"} {
		applyRetryObservation(c, RetryObservation{Model: "p/m", Refusal: OptionRefusal{Route: sha("a"), Reason: protocol.ReasonServiceTierUnsupported, Value: tier}})
	}
	raw, err := c.encode()
	if err != nil {
		t.Fatal(err)
	}
	back, err := decodeRetryContract(raw)
	want := []OptionRefusal{{sha("a"), protocol.ReasonServiceTierUnsupported, "priority"}, {sha("a"), protocol.ReasonServiceTierUnsupported, "flex"}}
	if err != nil || back.Limit != 2 || back.Used != 1 || !back.Pending || back.NotBefore["p/m"].Year() != 2030 || !slices.Equal(back.Refusals, want) {
		t.Fatalf("incorrectly scoped tier refusals: %+v err=%v", back, err)
	}
	var legacy strings.Builder
	for i := range maxRetryContractRefs + 1 {
		fmt.Fprintf(&legacy, `,"p/m%d":true`, i)
	}
	if _, err := decodeRetryContract(`{"tierOff":{` + legacy.String()[1:] + `}}`); err == nil {
		t.Fatal("legacy refusals bypassed the model bound")
	}
}

// RecoveryContract: a charge spends one allowance once per admitted main request, refuses exhaustion and duplicates,
// and a stale run cannot debit after a newer Start has taken the session.
func TestRecoveryContractChargesOncePerRequestAndRefusesStaleRuns(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	gapSession(t, store, "s", "created", "")
	limit := 1
	begin := func(runID string) {
		t.Helper()
		admission, err := store.AdmitRun(ctx, "s", runID, CognitionInherit, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.BeginRun(ctx, "s", RunStart{RunID: runID, Admission: &admission, RetryLimit: &limit}); err != nil {
			t.Fatal(err)
		}
	}
	admitMain := func(runID, id string) {
		t.Helper()
		a := mainAdmission("s", id)
		a.RunID = runID
		admit(t, store, a)
	}
	run1 := RunOwner{SessionID: "s", RunID: "run-1", Epoch: 1}
	begin("run-1")
	admitMain("run-1", "req-1")
	if err := store.ChargeRecovery(ctx, run1, "req-1"); err != nil {
		t.Fatalf("first charge: %v", err)
	}
	if err := store.ChargeRecovery(ctx, run1, "req-1"); !errors.Is(err, ErrRecoveryCharged) {
		t.Fatalf("duplicate charge: %v, want ErrRecoveryCharged", err)
	}
	admitMain("run-1", "req-2")
	if err := store.ChargeRecovery(ctx, run1, "req-2"); !errors.Is(err, ErrRecoveryLimit) {
		t.Fatalf("charge past the limit: %v, want ErrRecoveryLimit", err)
	}
	got, err := store.Get(ctx, "s")
	if err != nil || got.Retry == nil || got.Retry.Used != 1 || !got.Retry.Pending {
		t.Fatalf("contract after two charges: %+v %v", got.Retry, err)
	}
	if n := retryInt(t, store, `SELECT count(*) FROM request_envelopes WHERE recovery_charged = 1`); n != 1 {
		t.Fatalf("charged envelopes = %d, want 1", n)
	}
	begin("run-2")
	if err := store.ChargeRecovery(ctx, run1, "req-2"); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("stale run debited after a newer Start: %v", err)
	}
	if n := retryInt(t, store, `SELECT count(*) FROM request_envelopes WHERE recovery_charged = 1`); n != 1 {
		t.Fatalf("stale run changed the charge flags: %d", n)
	}
}

// RecoveryContract: an injected failure in the contract write rolls back the envelope flag with it.
func TestRecoveryContractChargeRollsBackOnInjectedFailure(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	gapSession(t, store, "s", "created", "")
	limit := 2
	admission, err := store.AdmitRun(ctx, "s", "run-1", CognitionInherit, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.BeginRun(ctx, "s", RunStart{RunID: "run-1", Admission: &admission, RetryLimit: &limit}); err != nil {
		t.Fatal(err)
	}
	a := mainAdmission("s", "req-1")
	a.RunID = "run-1"
	admit(t, store, a)
	if _, err := store.db.ExecContext(ctx, `CREATE TRIGGER refuse_contract BEFORE UPDATE OF retry_contract_json ON sessions
		BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	if err := store.ChargeRecovery(ctx, RunOwner{SessionID: "s", RunID: "run-1", Epoch: 1}, "req-1"); err == nil || !strings.Contains(err.Error(), "injected") {
		t.Fatalf("charge with a failing contract write: %v", err)
	}
	if n := retryInt(t, store, `SELECT count(*) FROM request_envelopes WHERE recovery_charged = 1`); n != 0 {
		t.Fatalf("the envelope flag survived the rollback: %d", n)
	}
	if got, _ := store.Get(ctx, "s"); got.Retry == nil || got.Retry.Used != 0 {
		t.Fatalf("the allowance was spent by a rolled-back charge: %+v", got.Retry)
	}
}

// RetryContract: a settlement observation applies to the same transaction as the unknown settlement; an answer clears
// the pending flag only for the run that sent it, and an answer with no contract writes nothing.
func TestRecoveryContractObservationAndAnswerClear(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	gapSession(t, store, "s", "created", "")
	limit := 3
	admission, err := store.AdmitRun(ctx, "s", "run-1", CognitionInherit, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.BeginRun(ctx, "s", RunStart{RunID: "run-1", Admission: &admission, RetryLimit: &limit}); err != nil {
		t.Fatal(err)
	}
	owner := RunOwner{SessionID: "s", RunID: "run-1", Epoch: 1}
	a := mainAdmission("s", "req-1")
	a.RunID = "run-1"
	admit(t, store, a)
	until := time.Now().Add(time.Hour).UTC()
	obs := &RetryObservation{Owner: owner, Model: "p/m", AvailableFailure: true, NotBefore: until}
	if err := store.SettleRequest(ctx, "req-1", Settlement{To: RequestUnknown, Reason: "availability", Retry: obs}); err != nil {
		t.Fatalf("settle with an availability observation: %v", err)
	}
	got, _ := store.Get(ctx, "s")
	if got.Retry == nil || !got.Retry.Pending || got.Retry.Used != 0 || got.Retry.NotBefore["p/m"].IsZero() {
		t.Fatalf("observation not recorded: %+v", got.Retry)
	}
	cache := OptionRefusal{Route: sha("c"), Reason: protocol.ReasonCacheUnsupported}
	both := &RetryObservation{Owner: owner, Model: "p/m", AvailableFailure: true, Refusal: cache}
	a2 := mainAdmission("s", "req-2")
	a2.RunID = "run-1"
	a2.Prefix = &PrefixShape{Route: cache.Route, System: sha("a"), Tools: a2.ToolSpecsDigest, State: sha("b"), Mode: "full"}
	a2.Effort = &RequestEffort{Source: "default"}
	admit(t, store, a2)
	if err := store.SettleRequest(ctx, "req-2", Settlement{To: RequestUnknown, Reason: "bad", Retry: both}); err == nil {
		t.Fatal("an observation naming both an availability failure and a cache refusal was accepted")
	}
	cacheRefusal := &RetryObservation{Owner: owner, Model: "p/m", Refusal: cache}
	wrongRoute := *cacheRefusal
	wrongRoute.Refusal.Route = sha("d")
	if err := store.SettleRequest(ctx, "req-2", Settlement{To: RequestUnknown, Reason: "cache", Retry: &wrongRoute}); err == nil {
		t.Fatal("an observation from a different route was accepted")
	}
	if err := store.SettleRequest(ctx, "req-2", Settlement{To: RequestFailed, Reason: "cache", Retry: cacheRefusal}); err == nil {
		t.Fatal("a cache refusal was recorded on a failed settlement")
	}
	if got, _ := store.Get(ctx, "s"); len(got.Retry.Refusals) != 0 || got.Retry.Used != 0 {
		t.Fatalf("a refused cache observation changed the contract: %+v", got.Retry)
	}
	if err := store.SettleRequest(ctx, "req-2", Settlement{To: RequestUnknown, Reason: "cache", Retry: &RetryObservation{Owner: owner, Model: "p/m", Refusal: cache, NotBefore: time.Now().Add(time.Hour)}}); err == nil {
		t.Fatal("a cache refusal carried a provider not-before instant")
	}
	if err := store.SettleRequest(ctx, "req-2", Settlement{To: RequestUnknown, Reason: "cache", Retry: cacheRefusal}); err != nil {
		t.Fatalf("cache observation: %v", err)
	}
	if got, _ := store.Get(ctx, "s"); !slices.Contains(got.Retry.Refusals, cache) || got.Retry.Used != 0 || !got.Retry.Pending || !got.Retry.NotBefore["p/m"].Equal(until) {
		t.Fatalf("cache refusal spent or unrecorded: %+v", got.Retry)
	}
	a3 := mainAdmission("s", "req-3")
	a3.RunID = "run-1"
	admit(t, store, a3)
	if _, err := store.AppendAnsweredForRun(ctx, owner, "req-3", protocol.Message{Role: "assistant", Content: "answer"}, "", nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Get(ctx, "s"); got.Retry.Pending {
		t.Fatalf("answer did not clear the pending recovery: %+v", got.Retry)
	}
}

// Raising the limit on resume is not a renewal. Explicit input starts a new top-level turn without
// forgetting the session's cooldowns or option refusals, even across reopen.
func TestRetryContractStartNarrowsAndResetsOnlyNewTurns(t *testing.T) {
	for _, status := range []string{"completed", "interrupted"} {
		t.Run(status, func(t *testing.T) { testRetryContractNewTurn(t, status) })
	}
}

func testRetryContractNewTurn(t *testing.T, status string) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	gapSession(t, store, "s", "created", "")
	three, five, two := 3, 5, 2
	start := func(runID string, limit *int, input bool) {
		t.Helper()
		admission, err := store.AdmitRun(ctx, "s", runID, CognitionInherit, nil)
		if err != nil {
			t.Fatal(err)
		}
		rs := RunStart{RunID: runID, Admission: &admission, RetryLimit: limit}
		if input {
			rs.Input = &protocol.Message{Role: "user", Content: "next"}
		}
		if _, _, err := store.BeginRun(ctx, "s", rs); err != nil {
			t.Fatal(err)
		}
	}
	start("run-1", &three, true)
	owner := RunOwner{SessionID: "s", RunID: "run-1", Epoch: 1}
	a := mainAdmission("s", "req-1")
	a.RunID = "run-1"
	admit(t, store, a)
	if err := store.ChargeRecovery(ctx, owner, "req-1"); err != nil {
		t.Fatal(err)
	}
	if err := store.SettleRequest(ctx, "req-1", Settlement{To: RequestUnknown, Reason: "x", Retry: &RetryObservation{Owner: owner, Model: "p/m", AvailableFailure: true, NotBefore: time.Now().Add(time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendAnswered(ctx, "s", "req-1", protocol.Message{Role: "assistant", Content: "x"}); err == nil {
		t.Fatal("an unknown request was answered")
	}
	options := []OptionRefusal{
		{Route: sha("a"), Reason: protocol.ReasonCacheUnsupported},
		{Route: sha("b"), Reason: protocol.ReasonRetentionUnsupported, Value: "24h"},
		{Route: sha("b"), Reason: protocol.ReasonServiceTierUnsupported, Value: "priority"},
	}
	for _, option := range options {
		id := string(option.Reason)
		obs := RetryObservation{Owner: owner, Model: "p/m", Refusal: option}
		a := mainAdmission("s", id)
		a.RunID = owner.RunID
		admit(t, store, a)
		if err := store.SettleRequest(ctx, id, Settlement{To: RequestUnknown, Reason: "x", Retry: &obs}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Update(ctx, "s", Patch{Status: &status}); err != nil {
		t.Fatal(err)
	}
	start("run-2", &five, false)
	if got, _ := store.Get(ctx, "s"); got.Retry.Limit != 3 || got.Retry.Used != 1 || !got.Retry.Pending || got.Retry.NotBefore["p/m"].IsZero() {
		t.Fatalf("a resume with a larger limit renewed or dropped the contract: %+v", got.Retry)
	}
	// Model-wide opt-outs only exist in legacy records; new observations never write them.
	recSQL(t, store, `UPDATE sessions SET retry_contract_json=json_set(retry_contract_json,
		'$.tierOff',json('{"p/legacy":true}'),'$.notBefore."p/expired"','2000-01-01T00:00:00Z') WHERE id='s'`)
	if err := store.Update(ctx, "s", Patch{Status: &status}); err != nil {
		t.Fatal(err)
	}
	start("run-3", &two, true)
	if got, _ := store.Get(ctx, "s"); got.Retry.Limit != 2 || got.Retry.Used != 0 || got.Retry.Pending || got.Retry.NotBefore["p/m"].IsZero() {
		t.Fatalf("a new turn did not start a fresh allowance keeping the cooldown: %+v", got.Retry)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if got, _ := store.Get(ctx, "s"); got.Retry == nil || got.Retry.Limit != 2 || got.Retry.NotBefore["p/m"].IsZero() ||
		!slices.Equal(got.Retry.Refusals, options) || len(got.Retry.NotBefore) != 1 {
		t.Fatalf("contract after reopen: %+v", got.Retry)
	}
}

func TestRetryContractInterruptedTurnKeepsChildOnSpentGeneration(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	gapSession(t, s, "root", "created", "")
	root := recoveryStart(t, s, "root", "", "first", 2, true)
	recoverySubject(t, s, "child", "root", config.Budget{}, nil)
	child := recoveryStart(t, s, "child", "root", "background", 6, false)
	charge := func(o RunOwner) error {
		t.Helper()
		a := mainAdmission(o.SessionID, "req-"+o.RunID)
		a.RunID = o.RunID
		admit(t, s, a)
		return s.ChargeRecovery(ctx, o, a.RequestID)
	}
	for _, o := range []RunOwner{root, child} {
		if err := charge(o); err != nil {
			t.Fatal(err)
		}
		obs := RetryObservation{Owner: o, Model: "p/m", AvailableFailure: true}
		if err := s.SettleRequest(ctx, "req-"+o.RunID, Settlement{To: RequestUnknown, Reason: "availability", Retry: &obs}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Update(ctx, "root", Patch{Status: statusPtr("interrupted")}); err != nil {
		t.Fatal(err)
	}
	next := recoveryStart(t, s, "root", "", "next", 2, true)
	if _, err := s.ReconcileNativeChild(ctx, "root", "child"); err != nil {
		t.Fatal(err)
	}
	cmd := ChildRecoveryCommand{CommandID: "recover", ParentID: "root", ChildID: "child", RunID: child.RunID, Epoch: child.Epoch, Action: ChildResume}
	ctx = WithHostRecovery(ctx, cmd)
	a, _, err := s.AdmitChildRecovery(ctx, cmd, "resume")
	if err != nil {
		t.Fatal(err)
	}
	limit := 6
	row, _, err := s.BeginRun(ctx, "child", RunStart{RunID: "resume", Admission: &a, Recovery: &cmd, RetryLimit: &limit,
		Input: &protocol.Message{Role: "user", Content: "continue child"}})
	if err != nil || row.Retry == nil || row.Retry.Used != 1 || !row.Retry.Pending {
		t.Fatalf("child recovery lost its own debit: %+v, err=%v", row.Retry, err)
	}
	if err := charge(RunOwner{SessionID: "child", RunID: "resume", Epoch: row.RunEpoch}); !errors.Is(err, ErrRecoveryLimit) {
		t.Fatalf("child accessed the new generation: %v", err)
	}
	if err := charge(next); err != nil {
		t.Fatalf("new top-level input retained the exhausted generation: %v", err)
	}
}

func statusPtr(v string) *string { return &v }

func retryInt(t *testing.T, store *Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := store.db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A fresh session with its first transcript row is a new conversation and may recover; a session that has already run
// or was interrupted gets no allowance on a bare resume, and a child never starts a fresh turn.
func TestRetryContractStartDistinguishesFreshAndPriorSessions(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateWithMessage(ctx, Session{ID: "fresh", Goal: "g", Status: "idle"}, protocol.Message{Role: "user", Content: "goal"}); err != nil {
		t.Fatal(err)
	}
	gapSession(t, store, "old", "interrupted", `{"kind":"provider:availability"}`)
	gapSession(t, store, "unk", "interrupted", "")
	admission := mainAdmission("unk", "req-unk")
	admission.RunID = "run-old"
	admit(t, store, admission)
	if err := store.SettleRequest(ctx, "req-unk", Settlement{To: RequestUnknown, Reason: "restart_without_answer"}); err != nil {
		t.Fatal(err)
	}
	two := 2
	begin := func(id string, input bool) {
		t.Helper()
		admission, err := store.AdmitRun(ctx, id, "run-1", CognitionInherit, nil)
		if err != nil {
			t.Fatal(err)
		}
		rs := RunStart{RunID: "run-1", Admission: &admission, RetryLimit: &two}
		if input {
			rs.Input = &protocol.Message{Role: "user", Content: "again"}
		}
		if _, _, err := store.BeginRun(ctx, id, rs); err != nil {
			t.Fatal(err)
		}
	}
	begin("fresh", false)
	if got, _ := store.Get(ctx, "fresh"); got.Retry == nil || got.Retry.Limit != 2 || got.Retry.Used != 0 {
		t.Fatalf("fresh session without input: %+v, want a full allowance", got.Retry)
	}
	begin("old", false)
	if got, _ := store.Get(ctx, "old"); got.Retry == nil || got.Retry.Limit != 0 || got.Retry.Used != 0 || !got.Retry.Pending {
		t.Fatalf("interrupted session without input: %+v, want no allowance and the owed recovery", got.Retry)
	}
	begin("unk", false)
	if got, _ := store.Get(ctx, "unk"); got.Retry == nil || got.Retry.Limit != 0 || got.Retry.Used != 0 || !got.Retry.Pending {
		t.Fatalf("interrupted session with an unknown last request: %+v, want no allowance and the owed recovery", got.Retry)
	}
	gapSession(t, store, "done", "completed", "")
	begin("done", true)
	if got, _ := store.Get(ctx, "done"); got.Retry == nil || got.Retry.Limit != 2 || got.Retry.Used != 0 {
		t.Fatalf("completed top-level session with a new input: %+v, want a fresh allowance", got.Retry)
	}
}

// An answer is stored only for the owner's current run and epoch. A stale handle is refused with nothing written, and
// the current owner's answer clears the pending recovery it was charged for.
func TestAnswerClearIsBoundToCurrentEpoch(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state")
	owner, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	peer, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	gapSession(t, owner, "s", "created", "")
	limit := 3
	begin := func(store *Store, runID string) {
		t.Helper()
		admission, err := store.AdmitRun(ctx, "s", runID, CognitionInherit, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.BeginRun(ctx, "s", RunStart{RunID: runID, Admission: &admission, RetryLimit: &limit}); err != nil {
			t.Fatal(err)
		}
	}
	admitRun := func(runID, id string) {
		t.Helper()
		a := mainAdmission("s", id)
		a.RunID = runID
		admit(t, owner, a)
	}
	begin(owner, "run-1")
	admitRun("run-1", "req-1")
	run1 := RunOwner{SessionID: "s", RunID: "run-1", Epoch: 1}
	if err := owner.ChargeRecovery(ctx, run1, "req-1"); err != nil {
		t.Fatal(err)
	}
	begin(peer, "run-2")
	answer := protocol.Message{Role: "assistant", Content: "answer"}
	if _, err := owner.AppendAnsweredForRun(ctx, run1, "req-1", answer, "stale", nil); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("stale answer: %v, want ErrRunSuperseded", err)
	}
	if n := retryInt(t, owner, `SELECT count(*) FROM session_messages WHERE session_id = 's' AND role = 'assistant'`); n != 0 {
		t.Fatalf("a stale answer stored %d assistant row(s)", n)
	}
	if got, _ := owner.Get(ctx, "s"); got.Retry == nil || got.Retry.Used != 1 || !got.Retry.Pending {
		t.Fatalf("a stale answer changed the contract: %+v", got.Retry)
	}
	admitRun("run-2", "req-2")
	run2 := RunOwner{SessionID: "s", RunID: "run-2", Epoch: 2}
	if _, err := peer.AppendAnsweredForRun(ctx, run2, "req-2", answer, "", nil); err != nil {
		t.Fatalf("current answer: %v", err)
	}
	if got, _ := peer.Get(ctx, "s"); got.Retry == nil || got.Retry.Pending || got.Retry.Used != 1 {
		t.Fatalf("the current answer did not clear the pending recovery: %+v", got.Retry)
	}
}
