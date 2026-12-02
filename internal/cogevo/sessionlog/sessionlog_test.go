package sessionlog

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/threadctx"
)

// The LC tokenizer mode must stay the recall tokenizer, or EXP-001 would compare a different
// baseline than the one Core ships.
func TestStreamLCMatchesThreadctx(t *testing.T) {
	samples := []string{
		"Fix the flaky uploadsHandler test in internal/session/context.go",
		"ModuleNotFoundError: No module named 'mujoco' (exit code 1)",
		"连接被拒绝：代理端口 18080 无法访问，改用 8080",
		"HTTPServerError at parseURL2Json; retries=3 uploads uploaded class",
		"commit d0e631d fixes OPUS-RC2-N02 in session/checkpoint_write_lock_test.go",
		"ひらがな カタカナ 한국어 mixed with ASCII",
		"",
	}
	for _, s := range samples {
		got := Distinct(s, TokensLC)
		want := threadctx.Tokens(s)
		if len(got) == 0 && len(want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Distinct(%q, lc)\n got %q\nwant %q", s, got, want)
		}
	}
}

func TestCodeTokensKeepCompoundIdentifiers(t *testing.T) {
	toks := Distinct("see internal/session/context.go and ERR_CONNECTION_REFUSED at os.path.join; OPUS-RC2-N02 fixed in d0e631d5e3a1b2c4d5e6f708192a3b4c5d6e7f80.", TokensCode)
	for _, want := range []string{
		"internal/session/context.go", "context.go", "err_connection_refused", "os.path.join", "opus-rc2-n02", "#h:d0e631d",
		// The plain words stay, so a query in words still matches.
		"session", "context", "connection", "refused",
	} {
		if !slices.Contains(toks, want) {
			t.Errorf("code tokens lack %q: %q", want, toks)
		}
	}
	// A short and a full object name of the same commit meet on the prefix token.
	if !slices.Contains(Distinct("HEAD is d0e631d", TokensCode), "#h:d0e631d") {
		t.Error("short object name lacks its prefix token")
	}
	// A plain hex-free word never gets a prefix token.
	for _, tok := range Distinct("deadline and facade", TokensCode) {
		if strings.HasPrefix(tok, "#h:") {
			t.Errorf("non-hex word produced %q", tok)
		}
	}
}

// Only visible protocol fields reach the index: a provider-private reasoning field in a stored row is
// dropped by decoding (AGENTS.md reasoning boundary).
func TestDecodeRowsDropsFieldsOutsideTheProtocol(t *testing.T) {
	rows := []Row{
		{Seq: 0, Role: "user", JSON: `{"role":"user","content":"why does the proxy fail"}`},
		{Seq: 1, Role: "assistant", JSON: `{"role":"assistant","content":"checking the port","reasoning_content":"SENTINELREASONING hidden","thinking":"SENTINELTHINKING"}`},
		{Seq: 2, Role: "tool", JSON: `not json`},
	}
	msgs, seqs, skipped := DecodeRows(rows)
	if skipped != 1 || len(msgs) != 2 || !reflect.DeepEqual(seqs, []int64{0, 1}) {
		t.Fatalf("decode: %d msgs, seqs %v, skipped %d", len(msgs), seqs, skipped)
	}
	ix := Build(Extract("s1", msgs, seqs, GranularityMessage), TokensCode, DefaultBM25)
	for _, q := range []string{"SENTINELREASONING", "SENTINELTHINKING"} {
		if hits := ix.Search(q, 0); len(hits) != 0 {
			t.Errorf("hidden field %s is indexed: %+v", q, hits)
		}
	}
	if hits := ix.Search("port", 0); len(hits) != 1 {
		t.Errorf("visible content not indexed: %+v", hits)
	}
}

func TestExtractPairsAToolCallWithItsResult(t *testing.T) {
	rows := []Row{
		{0, "user", `{"role":"user","content":"run the tests"}`},
		{1, "assistant", `{"role":"assistant","content":"","tool_calls":[{"id":"c1","name":"shell","arguments":{"command":"go test ./internal/session"}}]}`},
		{2, "tool", `{"role":"tool","tool_call_id":"c1","name":"shell","content":"--- FAIL: TestCheckpointSeq (0.01s)"}`},
		{3, "assistant", `{"role":"assistant","content":"The checkpoint test fails."}`},
	}
	msgs, seqs, _ := DecodeRows(rows)
	byMessage := Extract("s1", msgs, seqs, GranularityMessage)
	if kinds := unitKinds(byMessage); !reflect.DeepEqual(kinds, []Kind{KindUser, KindCall, KindResult, KindAssistant}) {
		t.Fatalf("message units %v", kinds)
	}
	byExchange := Extract("s1", msgs, seqs, GranularityExchange)
	if kinds := unitKinds(byExchange); !reflect.DeepEqual(kinds, []Kind{KindUser, KindAction, KindAssistant}) {
		t.Fatalf("exchange units %v", kinds)
	}
	action := byExchange[1]
	if action.Locator() != "s1#1-2" || action.Tool != "shell" || !strings.Contains(action.Text, "TestCheckpointSeq") || !strings.Contains(action.Text, "go test") {
		t.Fatalf("action unit %+v", action)
	}
	whole := Extract("s1", msgs, seqs, GranularitySession)
	if len(whole) != 1 || whole[0].Locator() != "s1#0-3" {
		t.Fatalf("session unit %+v", whole)
	}
}

func unitKinds(us []Unit) []Kind {
	out := make([]Kind, len(us))
	for i, u := range us {
		out[i] = u.Kind
	}
	return out
}

func TestSearchRanksTheRareEvidenceFirstAndIsDeterministic(t *testing.T) {
	units := []Unit{
		{SessionID: "a", FirstSeq: 0, LastSeq: 0, Text: "build passes, all tests ok"},
		{SessionID: "a", FirstSeq: 1, LastSeq: 1, Text: "pip install failed: No matching distribution found for mujoco==9.9"},
		{SessionID: "b", FirstSeq: 0, LastSeq: 0, Text: "pip install numpy ok"},
		{SessionID: "c", FirstSeq: 0, LastSeq: 0, Text: "pip install numpy ok"},
	}
	ix := Build(units, TokensCode, DefaultBM25)
	hits := ix.Sessions("no matching distribution mujoco", 0, AggMax, 2)
	if len(hits) == 0 || hits[0].SessionID != "a" || hits[0].Units[0].Unit != 1 {
		t.Fatalf("hits %+v", hits)
	}
	if hits[0].Coverage < 0.99 {
		t.Errorf("full match coverage %v", hits[0].Coverage)
	}
	// b and c tie on "numpy"; ids break the tie.
	tie := ix.Sessions("numpy", 0, AggMax, 1)
	if len(tie) != 2 || tie[0].SessionID != "b" || tie[1].SessionID != "c" {
		t.Fatalf("tie order %+v", tie)
	}
	if got := ix.Snippet(hits[0].Units[0]); !strings.Contains(got, "mujoco") {
		t.Errorf("snippet %q", got)
	}
}

// A history grown by Add must rank exactly as one Build over the same units (EXP-008 §3), and Add
// must not write into the slice Build was given.
func TestAddRanksAsOneBuild(t *testing.T) {
	units := []Unit{
		{SessionID: "a", FirstSeq: 0, LastSeq: 0, Text: "build passes, all tests ok"},
		{SessionID: "a", FirstSeq: 1, LastSeq: 1, Text: "pip install failed: No matching distribution found for mujoco==9.9"},
		{SessionID: "b", FirstSeq: 0, LastSeq: 0, Text: "pip install numpy ok"},
		{SessionID: "c", FirstSeq: 0, LastSeq: 0, Text: "ModuleNotFoundError: No module named 'numpy'"},
		{SessionID: "c", FirstSeq: 1, LastSeq: 1, Text: "pip install numpy; python -c 'import numpy' ok"},
		{SessionID: "d", FirstSeq: 0, LastSeq: 0, Text: "连接被拒绝 connection refused on port 18080"},
	}
	whole := Build(slices.Clone(units), TokensCode, DefaultBM25)
	// The caller's slice has spare capacity holding other data; Add must not overwrite it.
	spare := make([]Unit, len(units)+4)
	copy(spare, units[:2])
	for i := 2; i < len(spare); i++ {
		spare[i] = Unit{SessionID: "z", Text: "sentinel"}
	}
	grown := Build(spare[:2], TokensCode, DefaultBM25)
	grown.Add(nil)
	grown.Add(units[2:4])
	grown.Add(units[4:])
	for i := 2; i < len(spare); i++ {
		if spare[i].Text != "sentinel" {
			t.Fatalf("Add wrote into the caller's backing array at %d: %+v", i, spare[i])
		}
	}
	if whole.Tokens != grown.Tokens || len(whole.Units) != len(grown.Units) {
		t.Fatalf("sizes: whole %d tokens %d units, grown %d tokens %d units", whole.Tokens, len(whole.Units), grown.Tokens, len(grown.Units))
	}
	for _, q := range []string{"numpy", "no module named numpy", "pip install failed mujoco", "connection refused 18080", "连接", "absent"} {
		if a, b := whole.Search(q, 0), grown.Search(q, 0); !reflect.DeepEqual(a, b) {
			t.Errorf("%q: Build %+v, Add %+v", q, a, b)
		}
	}
	empty := Build(nil, TokensCode, DefaultBM25)
	if hits := empty.Search("numpy", 0); hits != nil {
		t.Fatalf("empty index hits %+v", hits)
	}
	empty.Add(units)
	if a, b := whole.Search("numpy", 0), empty.Search("numpy", 0); !reflect.DeepEqual(a, b) {
		t.Errorf("Add to an empty index: %+v vs %+v", b, a)
	}
}

func TestRRFFusesRanks(t *testing.T) {
	got := RRF(RRFK, []string{"a", "b", "c"}, []string{"c", "a"})
	ids := make([]string, len(got))
	for i, f := range got {
		ids[i] = f.ID
	}
	if !reflect.DeepEqual(ids, []string{"a", "c", "b"}) {
		t.Fatalf("fused %v", got)
	}
}

// A unit holding a long tool call and its result must show the result line that holds most query
// terms, not the first place one term occurs (EXP-001 run 1).
func TestSnippetShowsTheDensestWindow(t *testing.T) {
	call := "bash command: cd /app && python run.py --config settings.yaml " + strings.Repeat("--verbose ", 40)
	result := strings.Repeat("INFO step ok\n", 30) + "Traceback: settings.yaml could not be parsed: mapping values are not allowed here\n"
	ix := Build([]Unit{{SessionID: "s", Kind: KindAction, Text: call + "\n" + result}}, TokensCode, DefaultBM25)
	hits := ix.Search("settings.yaml mapping values not allowed", 1)
	if len(hits) != 1 {
		t.Fatalf("hits %v", hits)
	}
	sn := ix.Snippet(hits[0])
	if len(sn) > MaxSnippetBytes || !strings.Contains(sn, "mapping values are not allowed") {
		t.Fatalf("snippet %q", sn)
	}
}

func TestArgsTextRendersValuesNotJSONEscapes(t *testing.T) {
	got := ArgsText([]byte(`{"command":"go test ./...\nfoo","timeout":30,"env":{"A":"b"},"paths":["x.go","y.go"]}`))
	want := "command: go test ./...\nfoo\nA: b\npaths: x.go\npaths: y.go\ntimeout: 30"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if got := ArgsText([]byte(`not json`)); got != "not json" {
		t.Fatalf("undecodable arguments: %q", got)
	}
}

// The runtime's per-call deadline report must not reach the index in either form, while tool output
// that happens to use the same word stays (EXP-001 revision 1: the report's numbers fingerprinted every
// error result).
func TestResultTextDropsTheRuntimeDeadlineReport(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{"error":"path escapes workspace /tmp/x.diff","deadline":{"remainingSec":867,"reserveSec":89,"usedSec":{"model":26,"tools":4,"wait":0}}}`,
			"error: path escapes workspace /tmp/x.diff"},
		{`{"exitCode":1,"stderr":"Traceback\nModuleNotFoundError: x","deadline":{"remainingSec":5}}`,
			"exitCode: 1\nstderr: Traceback\nModuleNotFoundError: x"},
		// A nested member named deadline is tool output, not the runtime report.
		{`{"job":{"deadline":"2026-12-01"}}`, "deadline: 2026-12-01"},
		{"plain output\n[runtime] deadline: {\"remainingSec\":12}", "plain output"},
		// The marker inside the output, followed by more output, is not the trailing report.
		{"a\n[runtime] deadline: x\nmore", "a\n[runtime] deadline: x\nmore"},
		{"not json {", "not json {"},
	}
	for _, c := range cases {
		if got := ResultText(c.in); got != c.want {
			t.Errorf("ResultText(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// A setting recorded in two sessions: the newer record must lead even when the older one scores
// higher, and a session that matched different terms must not be pulled into the group.
func TestSupersedePrefersNewerRecordOfTheSameTerms(t *testing.T) {
	ix := Build([]Unit{
		{SessionID: "old", Kind: KindResult, Text: "billing-proxy listen_port = 8080 billing-proxy listen_port"},
		{SessionID: "new", Kind: KindResult, Text: "updated billing-proxy listen_port: 8080 -> 9090, restarted the service and checked health"},
		{SessionID: "other", Kind: KindResult, Text: "billing-proxy restarted"},
	}, TokensCode, DefaultBM25)
	hits := ix.Sessions("billing-proxy listen_port", 0, AggMax, 1)
	if len(hits) != 3 || hits[0].SessionID != "old" {
		t.Fatalf("precondition: BM25 should rank the shorter old record first, got %+v", hits)
	}
	at := map[string]time.Time{"old": time.Unix(100, 0), "new": time.Unix(200, 0), "other": time.Unix(300, 0)}
	got := Supersede(hits, func(id string) time.Time { return at[id] })
	var ids []string
	for _, h := range got {
		ids = append(ids, h.SessionID)
	}
	if want := []string{"new", "old", "other"}; !slices.Equal(ids, want) {
		t.Fatalf("Supersede order = %v, want %v", ids, want)
	}
}
