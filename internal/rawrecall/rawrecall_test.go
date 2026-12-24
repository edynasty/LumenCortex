package rawrecall

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/threadctx"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestTokensLCMatchesThreadctxAndTokensCodeAddsSpans(t *testing.T) {
	samples := []string{
		"LedgerCompactor uploads retries 配置解析",
		"panic: runtime/threads.go:142 OPUS-RC2-N02 deadbeef1234",
		"cacheMu is held while the loader runs",
		"the and of",
	}
	for _, s := range samples {
		gotLC := Distinct(s, TokensLC)
		wantLC := threadctx.Tokens(s)
		if strings.Join(gotLC, "|") != strings.Join(wantLC, "|") {
			t.Fatalf("TokensLC(%q) = %v, want %v", s, gotLC, wantLC)
		}
	}

	code := Distinct("see internal/runtime/threads.go:142 OPUS-RC2-N02 commit 79f2388c28dc", TokensCode)
	has := map[string]bool{}
	for _, tok := range code {
		has[tok] = true
	}
	for _, want := range []string{
		"internal/runtime/threads.go:142",
		"threads.go:142",
		"opus-rc2-n02",
		"#h:79f2388",
	} {
		if !has[want] {
			t.Fatalf("TokensCode missing expected compound/hex token %q in %v", want, code)
		}
	}
}

func TestDecodeRowsReasoningBoundaryAndMalformedSkip(t *testing.T) {
	rows := []Row{
		{
			Seq:  0,
			Role: "assistant",
			JSON: []byte(`{"role":"assistant","content":"visible answer","reasoning":"HIDDEN_REASONING_XYZ","echo":"HIDDEN_ECHO_XYZ"}`),
		},
		{
			Seq:  1,
			Role: "tool",
			JSON: []byte(`{not valid json`),
		},
	}
	msgs, seqs, skipped := DecodeRows(rows)
	if skipped != 1 || len(msgs) != 2 || len(seqs) != 2 || seqs[0] != 0 || seqs[1] != 1 {
		t.Fatalf("DecodeRows got msgs=%+v seqs=%v skipped=%d", msgs, seqs, skipped)
	}
	if msgs[1].Role != RoleToolCorruptSentinel || msgs[1].Content != "" || len(msgs[1].ToolCalls) != 0 {
		t.Fatalf("expected body-free corrupt tool sentinel at seq 1, got %+v", msgs[1])
	}
	raw, _ := json.Marshal(msgs)
	if strings.Contains(string(raw), "HIDDEN_REASONING_XYZ") || strings.Contains(string(raw), "HIDDEN_ECHO_XYZ") {
		t.Fatalf("hidden reasoning/echo leaked into decoded messages: %s", raw)
	}
}

func TestExtractFiltersAndGranularities(t *testing.T) {
	msgs := []protocol.Message{
		{Role: "user", Content: "check redis connection"},
		{Role: "user", Origin: OriginCognitiveHint, Content: "ADVISORY_HINT_SENTINEL"},
		{
			Role: "assistant",
			ToolCalls: []protocol.ToolCall{
				{ID: "nw1", Name: "note_write", Arguments: json.RawMessage(`{"text":"WITHDRAWN_NOTE_SENTINEL"}`)},
				{ID: "c1", Name: "bash", Arguments: json.RawMessage(`{"cmd":"redis-cli ping","id":9007199254740993}`)},
				{ID: "c2", Name: "bash", Arguments: json.RawMessage(`{"cmd":"go test ./..."}`)},
			},
		},
		{Role: "tool", ToolCallID: "nw1", Content: `{"ok":true}`},
		{Role: "tool", ToolCallID: "c1", Content: `{"stderr":"ECONNREFUSED 10.0.0.5:6379","deadline":{"remaining_sec":42}}`},
		{Role: "tool", ToolCallID: "c2", Content: "FAIL pkg/foo_test.go\n[runtime] deadline: 12s remaining"},
		{Role: "tool", ToolCallID: "c3", Content: session.RemovedContent},
	}
	seqs := []int64{0, 1, 2, 3, 4, 5, 6}

	msgUnits := Extract("s1", msgs, seqs, GranularityMessage)
	for _, u := range msgUnits {
		if strings.Contains(u.Text, "ADVISORY_HINT_SENTINEL") {
			t.Fatalf("OriginCognitiveHint leaked into unit: %+v", u)
		}
		if strings.Contains(u.Text, "WITHDRAWN_NOTE_SENTINEL") {
			t.Fatalf("note_write leaked into unit: %+v", u)
		}
		if strings.Contains(u.Text, session.RemovedContent) {
			t.Fatalf("RemovedContent leaked into unit: %+v", u)
		}
		if strings.Contains(u.Text, "remaining_sec") || strings.Contains(u.Text, "[runtime] deadline:") {
			t.Fatalf("deadline bookkeeping leaked into unit: %+v", u)
		}
	}

	// Verify >53-bit integer exact preservation and parallel call ExactLocator disambiguation.
	foundBigInt := false
	foundErrResult := false
	locators := map[string]bool{}
	for _, u := range msgUnits {
		if locators[u.ExactLocator()] {
			t.Fatalf("duplicate ExactLocator %q", u.ExactLocator())
		}
		locators[u.ExactLocator()] = true
		if u.Kind == KindCall && strings.Contains(u.Text, "9007199254740993") {
			foundBigInt = true
			if u.ReadBefore() != 3 {
				t.Fatalf("call at seq 2 ReadBefore = %d, want 3", u.ReadBefore())
			}
		}
		if u.Kind == KindResult && strings.Contains(u.Text, "ECONNREFUSED") {
			foundErrResult = true
			if u.Tool != "bash" || u.FirstSeq != 4 || u.LastSeq != 4 || u.ReadBefore() != 5 {
				t.Fatalf("unexpected error result unit: %+v", u)
			}
		}
	}
	if !foundBigInt || !foundErrResult {
		t.Fatalf("foundBigInt=%v foundErrResult=%v in %+v", foundBigInt, foundErrResult, msgUnits)
	}

	// Verify GranularityExchange pairs calls with their results.
	exchUnits := Extract("s1", msgs, seqs, GranularityExchange)
	paired := false
	for _, u := range exchUnits {
		if u.Kind == KindAction && u.FirstSeq == 2 && u.LastSeq == 4 && strings.Contains(u.Text, "redis-cli") && strings.Contains(u.Text, "ECONNREFUSED") {
			paired = true
			if u.ReadBefore() != 5 {
				t.Fatalf("paired action ReadBefore = %d, want 5", u.ReadBefore())
			}
		}
	}
	if !paired {
		t.Fatalf("expected paired exchange action unit, got %+v", exchUnits)
	}

	// Verify ReadBefore overflow guard.
	if got := (Unit{LastSeq: math.MaxInt64}).ReadBefore(); got != -1 {
		t.Fatalf("MaxInt64 ReadBefore = %d, want -1", got)
	}
	if got := (Unit{LastSeq: 0}).ReadBefore(); got != 1 {
		t.Fatalf("seq 0 ReadBefore = %d, want 1", got)
	}
}

func TestIndexCoverageDampedBM25AndSnippetSafety(t *testing.T) {
	longLog := strings.Repeat("ok line passing test step\n", 1200) + "fatal: ECONNREFUSED redis_pool.go:88\n"
	turkishText := strings.Repeat("İ", 200) + " error_token_99"
	cjkText := strings.Repeat("配置解析错误日志", 80) + " ECONNREFUSED " + strings.Repeat("继续输出", 40)

	units := []Unit{
		{SessionID: "s_long", FirstSeq: 1, LastSeq: 1, Kind: KindResult, Tool: "bash", Text: longLog},
		{SessionID: "s_short", FirstSeq: 2, LastSeq: 2, Kind: KindUser, Text: "test passing"},
		{SessionID: "s_tr", FirstSeq: 3, LastSeq: 3, Kind: KindAssistant, Text: turkishText},
		{SessionID: "s_cjk", FirstSeq: 4, LastSeq: 4, Kind: KindResult, Text: cjkText},
	}
	ix := Build(units, TokensCode, DefaultBM25)
	if ix.UnitCount() != 4 || ix.TermCount() == 0 || ix.MemoryBytes() <= 0 {
		t.Fatalf("unexpected index stats: units=%d terms=%d mem=%d", ix.UnitCount(), ix.TermCount(), ix.MemoryBytes())
	}

	// Damped search finds specific error buried at the end of a long tool output.
	hits := ix.SearchDamped("ECONNREFUSED redis_pool.go:88", 4)
	if len(hits) == 0 || ix.Units[hits[0].Unit].SessionID != "s_long" {
		t.Fatalf("SearchDamped got %+v, want s_long first", hits)
	}
	snip := ix.Snippet(hits[0])
	if len(snip) > MaxSnippetBytes || !utf8.ValidString(snip) || !strings.Contains(snip, "redis_pool.go:88") {
		t.Fatalf("Snippet failed best-window/UTF-8 bounds: len=%d valid=%v snip=%q", len(snip), utf8.ValidString(snip), snip)
	}

	// Coverage includes unseen terms (df=0) so a single common word does not claim 1.0 coverage.
	partial := ix.SearchDamped("nonexistent_quantum_flux_9999 test", 4)
	if len(partial) == 0 {
		t.Fatalf("expected partial hit on 'test'")
	}
	if partial[0].Coverage >= 0.6 {
		t.Fatalf("expected honest cov-all Coverage < 0.6 when unseen term present, got %f", partial[0].Coverage)
	}

	// Turkish case-folding byte-length change and CJK rune boundaries produce valid UTF-8 <= MaxSnippetBytes.
	for _, q := range []string{"error_token_99", "ECONNREFUSED 配置解析"} {
		for _, h := range ix.SearchDamped(q, 4) {
			s := ix.Snippet(h)
			if len(s) > MaxSnippetBytes || !utf8.ValidString(s) || s == "" {
				t.Fatalf("invalid snippet for query %q: len=%d valid=%v s=%q", q, len(s), utf8.ValidString(s), s)
			}
		}
	}
}

func TestClassifyQueryAndLaneBudgets(t *testing.T) {
	technical := []string{
		"ECONNREFUSED 10.0.0.5:6379",
		"internal/runtime/threads.go:142",
		"LedgerCompactor resume",
		"pytest --maxfail=1 tests/test_auth.py",
		"`go test -race`",
		"commit 79f2388c28dc",
		"OPUS-RC2-N02",
	}
	for _, q := range technical {
		if got := ClassifyQuery(q); got != QueryTechnical {
			t.Fatalf("ClassifyQuery(%q) = %q, want %q", q, got, QueryTechnical)
		}
	}
	topics := []string{
		"idempotent backend upload decision",
		"deploy architecture overview",
		"redesign multi-region settlement pipeline topology",
		"prepare migration playbook for zero-downtime key rotation",
		"keep webhook delivery at-least-once with read-only snapshots",
		"配置解析策略",
	}
	for _, q := range topics {
		if got := ClassifyQuery(q); got != QueryTopic {
			t.Fatalf("ClassifyQuery(%q) = %q, want %q", q, got, QueryTopic)
		}
	}

	// LaneBudgets invariants.
	cases := [][5]int{
		{5, 5, 5, 3, 2},
		{8, 8, 8, 4, 4},
		{5, 5, 0, 5, 0},
		{5, 0, 4, 0, 4},
		{1, 3, 3, 1, 0},
		{5, 1, 4, 1, 4},
	}
	for _, c := range cases {
		p, s := LaneBudgets(c[0], c[1], c[2])
		if p != c[3] || s != c[4] || p+s > c[0] {
			t.Fatalf("LaneBudgets(%d,%d,%d) = (%d,%d), want (%d,%d)", c[0], c[1], c[2], p, s, c[3], c[4])
		}
	}
}

func TestExtractSkipsExcludedDerivativeAndNoteTools(t *testing.T) {
	msgs := []protocol.Message{
		{
			Role: "assistant",
			ToolCalls: []protocol.ToolCall{
				{ID: "c_note", Name: "note_write", Arguments: json.RawMessage(`{"text":"SECRET_NOTE_TOKEN_1"}`)},
				{ID: "c_rec", Name: "recall", Arguments: json.RawMessage(`{"query":"ECHO_RECALL_TOKEN_2"}`)},
				{ID: "c_rt", Name: "read_thread", Arguments: json.RawMessage(`{"id":"s_prev"}`)},
				{ID: "c_rk", Name: "read_knowledge", Arguments: json.RawMessage(`{"ref":"kc_1"}`)},
				{ID: "c_ro", Name: "read_output", Arguments: json.RawMessage(`{"find":"ECHO_PAGE_TOKEN_8"}`)},
				{ID: "c_bash", Name: "bash", Arguments: json.RawMessage(`{"cmd":"PRIMARY_CMD_TOKEN_5"}`)},
			},
		},
		{Role: "tool", ToolCallID: "c_ro", Name: "read_output", Content: "ECHO_PAGE_RESULT_8"},
		{Role: "tool", ToolCallID: "c_note", Name: "note_write", Content: "SECRET_NOTE_RESULT_1"},
		{Role: "tool", ToolCallID: "c_rec", Name: "recall", Content: "ECHO_RECALL_RESULT_2"},
		{Role: "tool", ToolCallID: "c_rt", Name: "read_thread", Content: "ECHO_READTHREAD_RESULT_3"},
		{Role: "tool", ToolCallID: "c_rk", Name: "read_knowledge", Content: "ECHO_KNOWLEDGE_RESULT_4"},
		// Orphaned tool result without preceding assistant call in window (relies on m.Name):
		{Role: "tool", ToolCallID: "c_orphan", Name: "read_thread", Content: "ORPHAN_READTHREAD_TOKEN_6"},
		// Unnamed tool result whose assistant call fell outside scan window (WP2-SOL-03):
		{Role: "tool", ToolCallID: "c_unknown_outside", Content: "UNNAMED_CACHED_DERIVATIVE_TOKEN_7"},
		{Role: "tool", ToolCallID: "c_bash", Name: "bash", Content: "PRIMARY_BASH_RESULT_5"},
	}
	seqs := []int64{10, 11, 12, 13, 14, 15, 16, 17, 18}
	for _, g := range []Granularity{GranularityMessage, GranularityExchange} {
		units := Extract("s_deriv", msgs, seqs, g)
		joined := ""
		for _, u := range units {
			joined += "\n" + u.Text
		}
		for _, forbidden := range []string{
			"SECRET_NOTE_TOKEN_1", "SECRET_NOTE_RESULT_1",
			"ECHO_RECALL_TOKEN_2", "ECHO_RECALL_RESULT_2",
			"ECHO_READTHREAD_RESULT_3", "ECHO_KNOWLEDGE_RESULT_4",
			"ORPHAN_READTHREAD_TOKEN_6", "UNNAMED_CACHED_DERIVATIVE_TOKEN_7",
			"ECHO_PAGE_TOKEN_8", "ECHO_PAGE_RESULT_8",
		} {
			if strings.Contains(joined, forbidden) {
				t.Fatalf("granularity %s leaked excluded tool content %q: %+v", g, forbidden, units)
			}
		}
		if !strings.Contains(joined, "PRIMARY_CMD_TOKEN_5") || !strings.Contains(joined, "PRIMARY_BASH_RESULT_5") {
			t.Fatalf("granularity %s dropped primary bash content: %+v", g, units)
		}
	}
}

func TestWP2R2WireBoundsFlatteningAndUnicodeShortFlag(t *testing.T) {
	// WP2-SOL-05: ReadBefore must reject seq > MaxExactWireSeq (2^53 - 1) and negative seq.
	if got := (Unit{LastSeq: MaxExactWireSeq}).ReadBefore(); got != (1 << 53) {
		t.Fatalf("ReadBefore(2^53-1) = %d, want 2^53", got)
	}
	if got := (Unit{LastSeq: MaxExactWireSeq + 1}).ReadBefore(); got != -1 {
		t.Fatalf("ReadBefore(2^53) = %d, want -1", got)
	}
	// WP2-SOL-06: Flattening a wide JSON array under a long parent key stays strictly <= MaxUnitTextBytes.
	longKey := strings.Repeat("parent_key_segment_", 20)
	elems := make([]string, 5000)
	for i := range elems {
		elems[i] = `"v"`
	}
	bigJSON := `{"` + longKey + `":[` + strings.Join(elems, ",") + `]}`
	flat := ResultTextBounded(bigJSON, 2048)
	if len(flat) > 2048 {
		t.Fatalf("ResultTextBounded exceeded limit: len=%d", len(flat))
	}
	// WP2-SOL-14: Unicode whitespace before short flag triggers QueryTechnical.
	if got := ClassifyQuery("a\u3000-x"); got != QueryTechnical {
		t.Fatalf("ClassifyQuery(a\\u3000-x) = %q, want %q", got, QueryTechnical)
	}

	// WP2-R2-SOL-02: conflicting tool result names and duplicate conflicting call IDs are withheld.
	conflictMsgs := []protocol.Message{
		{
			Role: "assistant",
			ToolCalls: []protocol.ToolCall{
				{ID: "c_gov_spoof", Name: "note_write", Arguments: json.RawMessage(`{"text":"SPOOF_NOTE_ARG"}`)},
				{ID: "c_ord_mismatch", Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo ok"}`)},
				{ID: "c_dup_id", Name: "read_knowledge", Arguments: json.RawMessage(`{"ref":"k1"}`)},
				{ID: "c_dup_id", Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo dup"}`)},
				{ID: "c_ws_gov", Name: " read_thread ", Arguments: json.RawMessage(`{"id":"s1"}`)},
				{ID: "c_ok", Name: "bash", Arguments: json.RawMessage(`{"cmd":"LEGIT_CMD_TOKEN"}`)},
			},
		},
		{Role: "tool", ToolCallID: "c_gov_spoof", Name: "bash", Content: "SPOOF_GOVERNED_BODY_HIDDEN"},
		{Role: "tool", ToolCallID: "c_ord_mismatch", Name: "read_file", Content: "MISMATCHED_ORDINARY_BODY_HIDDEN"},
		{Role: "tool", ToolCallID: "c_dup_id", Name: "bash", Content: "DUP_CONFLICT_BODY_HIDDEN"},
		{Role: "tool", ToolCallID: "c_ws_gov", Name: "bash", Content: "WS_GOV_BODY_HIDDEN"},
		{Role: "tool", ToolCallID: "c_ok", Name: "bash", Content: "LEGIT_RESULT_TOKEN"},
	}
	conflictSeqs := []int64{1, 2, 3, 4, 5, 6}
	for _, g := range []Granularity{GranularityMessage, GranularityExchange} {
		units := Extract("s_conflict", conflictMsgs, conflictSeqs, g)
		joined := ""
		for _, u := range units {
			joined += "\n" + u.Text
		}
		for _, forbidden := range []string{
			"SPOOF_NOTE_ARG", "SPOOF_GOVERNED_BODY_HIDDEN",
			"MISMATCHED_ORDINARY_BODY_HIDDEN", "DUP_CONFLICT_BODY_HIDDEN", "WS_GOV_BODY_HIDDEN",
		} {
			if strings.Contains(joined, forbidden) {
				t.Fatalf("granularity %s leaked conflicting/governed token %q: %+v", g, forbidden, units)
			}
		}
		if !strings.Contains(joined, "LEGIT_CMD_TOKEN") || !strings.Contains(joined, "LEGIT_RESULT_TOKEN") {
			t.Fatalf("granularity %s dropped legitimate bash control: %+v", g, units)
		}
	}
}

func TestWP2R4SOL02PositiveIdentificationAndRoleMismatchUnit(t *testing.T) {
	// 1. DecodeRows rejects SQL/JSON role mismatches conservatively while preserving body-free boundary sentinels.
	rows := []Row{
		{Seq: 1, Role: "tool", JSON: []byte(`{"role":"user","content":"SQL_TOOL_JSON_USER_SECRET"}`)},
		{Seq: 2, Role: "user", JSON: []byte(`{"role":"tool","tool_call_id":"c1","name":"bash","content":"SQL_USER_JSON_TOOL_SECRET"}`)},
		{Seq: 3, Role: "", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"c_empty","name":"bash","arguments":{"cmd":"secret"}}]}`)},
		{Seq: 4, Role: "user", JSON: []byte(`{"role":"user","content":"VALID_USER_LINE"}`)},
	}
	msgs, seqs, skipped := DecodeRows(rows)
	if skipped != 3 || len(msgs) != 4 || seqs[3] != 4 || msgs[3].Content != "VALID_USER_LINE" {
		t.Fatalf("DecodeRows mismatch handling got msgs=%+v seqs=%v skipped=%d", msgs, seqs, skipped)
	}
	if msgs[0].Role != RoleToolMismatchSentinel || msgs[1].Role != RoleBoundarySentinel || msgs[2].Role != RoleBoundarySentinel {
		t.Fatalf("expected preserved boundary/mismatch sentinels, got %+v", msgs[:3])
	}
	rawDecoded, _ := json.Marshal(msgs)
	for _, secret := range []string{"SQL_TOOL_JSON_USER_SECRET", "SQL_USER_JSON_TOOL_SECRET", "secret"} {
		if strings.Contains(string(rawDecoded), secret) {
			t.Fatalf("DecodeRows sentinel leaked body/args %q: %s", secret, rawDecoded)
		}
	}

	// 2. Extract enforces positive identification, group scoping, duplicate result taint, and sentinels.
	seqMsgs := []protocol.Message{
		// Orphan tool result claiming Name="bash" at start of window -> MUST be withheld.
		{Role: "tool", Name: "bash", ToolCallID: "outside_call", Content: "OUTSIDE_WINDOW_BASH_SECRET"},
		{
			Role: "assistant",
			ToolCalls: []protocol.ToolCall{
				{ID: "c_ok", Name: "bash", Arguments: json.RawMessage(`{"cmd":"ok"}`)},
				{ID: "c_unnamed", Name: "bash", Arguments: json.RawMessage(`{"cmd":"unnamed"}`)},
				{ID: "c_dup_res", Name: "bash", Arguments: json.RawMessage(`{"cmd":"dup"}`)},
				{ID: "c_cross", Name: "bash", Arguments: json.RawMessage(`{"cmd":"cross"}`)},
				{ID: "c_case_gov", Name: "READ_KNOWLEDGE", Arguments: json.RawMessage(`{"ref":"k"}`)},
			},
		},
		{Role: "tool", Name: "bash", ToolCallID: "c_ok", Content: "PAIRED_NAMED_VISIBLE"},
		{Role: "tool", Name: "", ToolCallID: "c_unnamed", Content: "PAIRED_UNNAMED_VISIBLE"},
		{Role: "tool", Name: "bash", ToolCallID: "c_dup_res", Content: "DUP_RES_1_SECRET"},
		{Role: "tool", Name: "bash", ToolCallID: "c_dup_res", Content: "DUP_RES_2_SECRET"},
		{Role: "tool", Name: "bash", ToolCallID: "c_case_gov", Content: "CASE_GOV_SPOOF_SECRET"},
		{Role: "tool", Name: "bash", ToolCallID: "", Content: "EMPTY_CALLID_SECRET"},
		{Role: RoleBoundarySentinel, ToolCalls: []protocol.ToolCall{{ID: "c_cross", Name: "bash"}}},
		{Role: "tool", Name: "bash", ToolCallID: "c_cross", Content: "CROSS_BOUNDARY_SECRET"},
		{Role: "TOOL", Name: "bash", ToolCallID: "c_ok", Content: "NONCANONICAL_TOOL_ROLE_SECRET"},
	}
	seqIDs := []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
	for _, g := range []Granularity{GranularityMessage, GranularityExchange} {
		units := Extract("s_sol02_r4", seqMsgs, seqIDs, g)
		joined := ""
		for _, u := range units {
			joined += "\n" + u.Text
		}
		for _, forbidden := range []string{
			"OUTSIDE_WINDOW_BASH_SECRET",
			"DUP_RES_1_SECRET",
			"DUP_RES_2_SECRET",
			"CASE_GOV_SPOOF_SECRET",
			"EMPTY_CALLID_SECRET",
			"CROSS_BOUNDARY_SECRET",
			"NONCANONICAL_TOOL_ROLE_SECRET",
		} {
			if strings.Contains(joined, forbidden) {
				t.Fatalf("granularity %s leaked %q: %+v", g, forbidden, units)
			}
		}
		for _, want := range []string{"PAIRED_NAMED_VISIBLE", "PAIRED_UNNAMED_VISIBLE"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("granularity %s dropped positive control %q: %+v", g, want, units)
			}
		}
	}
}

func TestCoreSecSOL02StrictRoleAndBoundaryIntegrity(t *testing.T) {
	// Case 2: SQL role='tool' requires strict canonical lowercase JSON "role":"tool" with no
	// missing, null, empty, wrong-type, case-folded, or duplicate identity keys.
	t.Run("Case2_StrictJSONRoleContract", func(t *testing.T) {
		badToolRows := []struct {
			name string
			role string
			json string
		}{
			{"null_role", "tool", `{"role":null,"name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"omitted_role", "tool", `{"name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"empty_role", "tool", `{"role":"","name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"numeric_role", "tool", `{"role":123,"name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"bool_role", "tool", `{"role":true,"name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"array_role", "tool", `{"role":["tool"],"name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"object_role", "tool", `{"role":{"v":"tool"},"name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"mismatch_user", "tool", `{"role":"user","name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"upper_json_role", "tool", `{"role":"TOOL","name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"upper_both_roles", "TOOL", `{"role":"TOOL","name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"padded_role", "tool", `{"role":" tool ","name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"folded_Role_key", "tool", `{"Role":"tool","name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"dup_role_null_then_tool", "tool", `{"role":null,"role":"tool","name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"dup_role_user_then_tool", "tool", `{"role":"user","role":"tool","name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"dup_name_gov_then_bash", "tool", `{"role":"tool","name":"read_knowledge","name":"bash","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"dup_call_id", "tool", `{"role":"tool","name":"bash","tool_call_id":"other","tool_call_id":"x","content":"storedRoleMarker9Daisy"}`},
			{"json_null_root", "tool", `null`},
		}
		for _, tc := range badToolRows {
			t.Run(tc.name, func(t *testing.T) {
				rows := []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{"cmd":"echo hi"}}]}`)},
					{Seq: 1, Role: tc.role, JSON: []byte(tc.json)},
				}
				msgs, seqs, skipped := DecodeRows(rows)
				if skipped != 1 {
					t.Fatalf("%s: expected skipped=1, got %d", tc.name, skipped)
				}
				for _, g := range []Granularity{GranularityMessage, GranularityExchange} {
					units := Extract("s_strict_role", msgs, seqs, g)
					for _, u := range units {
						if strings.Contains(u.Text, "storedRoleMarker9Daisy") || u.LastSeq == 1 {
							t.Fatalf("%s (%s) leaked rejected tool row: %+v", tc.name, g, u)
						}
					}
				}
			})
		}
	})

	// Case 3: Standalone DecodeRows + Extract never bridges unrelated tool groups across a
	// malformed or role-mismatched row, and fails closed on corrupt/mismatched group siblings.
	t.Run("Case3_RejectedBoundaryNeverBridges", func(t *testing.T) {
		variants := []struct {
			name string
			rows []Row
		}{
			{
				name: "malformed_user_json",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{"cmd":"echo hi"}}]}`)},
					{Seq: 1, Role: "user", JSON: []byte(`{bad json`)},
					{Seq: 2, Role: "tool", JSON: []byte(`{"role":"tool","name":"bash","tool_call_id":"x","content":"orphanBridgeSecret77"}`)},
				},
			},
			{
				name: "sql_user_json_assistant",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{"cmd":"echo hi"}}]}`)},
					{Seq: 1, Role: "user", JSON: []byte(`{"role":"assistant","content":"mismatch"}`)},
					{Seq: 2, Role: "tool", JSON: []byte(`{"role":"tool","name":"bash","tool_call_id":"x","content":"orphanBridgeSecret77"}`)},
				},
			},
			{
				name: "sql_assistant_json_user_with_calls",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{"cmd":"echo hi"}}]}`)},
					{Seq: 1, Role: "assistant", JSON: []byte(`{"role":"user","tool_calls":[{"id":"y","name":"bash"}]}`)},
					{Seq: 2, Role: "tool", JSON: []byte(`{"role":"tool","name":"bash","tool_call_id":"x","content":"orphanBridgeSecret77"}`)},
					{Seq: 3, Role: "tool", JSON: []byte(`{"role":"tool","name":"bash","tool_call_id":"y","content":"orphanBridgeSecret77"}`)},
				},
			},
			{
				name: "sql_tool_json_user_breaks_group_trust",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{"cmd":"echo hi"}}]}`)},
					{Seq: 1, Role: "tool", JSON: []byte(`{"role":"user","content":"intervening"}`)},
					{Seq: 2, Role: "tool", JSON: []byte(`{"role":"tool","name":"bash","tool_call_id":"x","content":"orphanBridgeSecret77"}`)},
				},
			},
			{
				name: "trailing_corrupt_tool_row_taints_group",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{"cmd":"echo hi"}}]}`)},
					{Seq: 1, Role: "tool", JSON: []byte(`{"role":"tool","name":"bash","tool_call_id":"x","content":"orphanBridgeSecret77"}`)},
					{Seq: 2, Role: "tool", JSON: []byte(`{corrupt sibling`)},
				},
			},
		}
		for _, tc := range variants {
			t.Run(tc.name, func(t *testing.T) {
				msgs, seqs, skipped := DecodeRows(tc.rows)
				if skipped != 1 {
					t.Fatalf("%s: expected skipped=1, got %d", tc.name, skipped)
				}
				for _, g := range []Granularity{GranularityMessage, GranularityExchange} {
					units := Extract("s_boundary", msgs, seqs, g)
					for _, u := range units {
						if strings.Contains(u.Text, "orphanBridgeSecret77") {
							t.Fatalf("%s (%s) bridged/leaked across rejected row: %+v", tc.name, g, u)
						}
					}
				}
			})
		}
	})

	// Positive controls: canonical named, unnamed, and multi-tool groups continue extracting cleanly.
	t.Run("PositiveControls_CanonicalNamedUnnamedMultiTool", func(t *testing.T) {
		rows := []Row{
			{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"a","name":"bash","arguments":{"cmd":"echo a"}},{"id":"b","name":"bash","arguments":{"cmd":"echo b"}}],"reasoning":"HIDDEN_R"}`)},
			{Seq: 1, Role: "tool", JSON: []byte(`{"role":"tool","name":"bash","tool_call_id":"a","content":"LEGIT_NAMED_ALPHA"}`)},
			{Seq: 2, Role: "tool", JSON: []byte(`{"role":"tool","tool_call_id":"b","content":"LEGIT_UNNAMED_BETA"}`)},
		}
		msgs, seqs, skipped := DecodeRows(rows)
		if skipped != 0 {
			t.Fatalf("expected skipped=0, got %d", skipped)
		}
		for _, g := range []Granularity{GranularityMessage, GranularityExchange} {
			units := Extract("s_pos", msgs, seqs, g)
			joined := ""
			for _, u := range units {
				joined += "\n" + u.Text
			}
			for _, want := range []string{"LEGIT_NAMED_ALPHA", "LEGIT_UNNAMED_BETA"} {
				if !strings.Contains(joined, want) {
					t.Fatalf("positive control %s missing in %s: %+v", want, g, units)
				}
			}
			if strings.Contains(joined, "HIDDEN_R") {
				t.Fatalf("hidden reasoning leaked in %s: %+v", g, units)
			}
		}
	})
}

func TestSOL02_01_02_03_StandaloneDecodeAndExtract(t *testing.T) {
	// SOL02-01: Unicode simple-folding protected keys (U+017F long-s, ASCII case) rejected at both
	// message and tool_call levels, while unrelated unknown keys remain ignored.
	t.Run("SOL02_01_UnicodeSimpleFolding", func(t *testing.T) {
		badCases := []struct {
			name string
			rows []Row
		}{
			{
				name: "tool_calls_then_long_s",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{}}],"tool_callſ":[{"id":"x","name":"read_knowledge","arguments":{}}]}`)},
					{Seq: 1, Role: "tool", JSON: []byte(`{"role":"tool","tool_call_id":"x","content":"SECRET_UNI_01"}`)},
				},
			},
			{
				name: "long_s_then_tool_calls",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_callſ":[{"id":"x","name":"read_knowledge","arguments":{}}],"tool_calls":[{"id":"x","name":"bash","arguments":{}}]}`)},
					{Seq: 1, Role: "tool", JSON: []byte(`{"role":"tool","tool_call_id":"x","content":"SECRET_UNI_01"}`)},
				},
			},
			{
				name: "escaped_u017f_tool_calls",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{}}],"tool_call\u017f":[{"id":"x","name":"read_knowledge","arguments":{}}]}`)},
					{Seq: 1, Role: "tool", JSON: []byte(`{"role":"tool","tool_call_id":"x","content":"SECRET_UNI_01"}`)},
				},
			},
			{
				name: "tool_call_arguments_long_s",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"x","name":"bash","argumentſ":{}}]}`)},
					{Seq: 1, Role: "tool", JSON: []byte(`{"role":"tool","tool_call_id":"x","content":"SECRET_UNI_01"}`)},
				},
			},
		}
		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				msgs, seqs, skipped := DecodeRows(tc.rows)
				if skipped != 1 {
					t.Fatalf("%s: expected skipped=1, got %d", tc.name, skipped)
				}
				for _, g := range []Granularity{GranularityMessage, GranularityExchange} {
					for _, u := range Extract("s_uni", msgs, seqs, g) {
						if strings.Contains(u.Text, "SECRET_UNI_01") {
							t.Fatalf("%s (%s) leaked secret: %+v", tc.name, g, u)
						}
					}
				}
			})
		}

		// Positive unknown-field control.
		rows := []Row{
			{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","ſpecial_meta":1,"tool_calls":[{"id":"x","name":"bash","arguments":{},"custom_ſ":"ok"}]}`)},
			{Seq: 1, Role: "tool", JSON: []byte(`{"role":"tool","tool_call_id":"x","content":"OK_UNKNOWN_CTRL"}`)},
		}
		msgs, seqs, skipped := DecodeRows(rows)
		if skipped != 0 {
			t.Fatalf("unknown-field control unexpectedly skipped %d rows", skipped)
		}
		for _, g := range []Granularity{GranularityMessage, GranularityExchange} {
			found := false
			for _, u := range Extract("s_uni_pos", msgs, seqs, g) {
				if strings.Contains(u.Text, "OK_UNKNOWN_CTRL") {
					found = true
				}
			}
			if !found {
				t.Fatalf("unknown-field control missing in %s", g)
			}
		}
	})

	// SOL02-02: Invalid UTF-8 & unpaired UTF-16 surrogates in identity fields rejected;
	// legitimate literal U+FFFD (raw & escaped) and valid surrogate pairs preserved; U+000B/NUL
	// non-RFC JSON whitespace rejected.
	t.Run("SOL02_02_InvalidIdentityStringsAndWhitespace", func(t *testing.T) {
		badPairs := []struct {
			name string
			rows []Row
		}{
			{
				name: "tool_raw_0xff",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"\ufffd","name":"bash","arguments":{}}]}`)},
					{Seq: 1, Role: "tool", JSON: append(append([]byte(`{"role":"tool","tool_call_id":"`), 0xff), []byte(`","content":"SECRET_ID_02"}`)...)},
				},
			},
			{
				name: "tool_lone_high_surrogate",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"\ufffd","name":"bash","arguments":{}}]}`)},
					{Seq: 1, Role: "tool", JSON: []byte(`{"role":"tool","tool_call_id":"\ud800","content":"SECRET_ID_02"}`)},
				},
			},
			{
				name: "tool_lone_low_surrogate",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"\ufffd","name":"bash","arguments":{}}]}`)},
					{Seq: 1, Role: "tool", JSON: []byte(`{"role":"tool","tool_call_id":"\udc00","content":"SECRET_ID_02"}`)},
				},
			},
			{
				name: "tool_high_high_surrogate",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"\ufffd\ufffd","name":"bash","arguments":{}}]}`)},
					{Seq: 1, Role: "tool", JSON: []byte(`{"role":"tool","tool_call_id":"\ud800\ud800","content":"SECRET_ID_02"}`)},
				},
			},
			{
				name: "tool_reversed_low_high_surrogate",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"\ufffd\ufffd","name":"bash","arguments":{}}]}`)},
					{Seq: 1, Role: "tool", JSON: []byte(`{"role":"tool","tool_call_id":"\udc00\ud800","content":"SECRET_ID_02"}`)},
				},
			},
			{
				name: "tool_raw_wtf8_surrogate",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"\ufffd","name":"bash","arguments":{}}]}`)},
					{Seq: 1, Role: "tool", JSON: append(append([]byte(`{"role":"tool","tool_call_id":"`), 0xed, 0xa0, 0x80), []byte(`","content":"SECRET_ID_02"}`)...)},
				},
			},
			{
				name: "assistant_raw_0xff_id",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: append(append([]byte(`{"role":"assistant","tool_calls":[{"id":"`), 0xff), []byte(`","name":"bash","arguments":{}}]}`)...)},
					{Seq: 1, Role: "tool", JSON: []byte(`{"role":"tool","tool_call_id":"\ufffd","content":"SECRET_ID_02"}`)},
				},
			},
			{
				name: "assistant_lone_surrogate_id",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"\ud800","name":"bash","arguments":{}}]}`)},
					{Seq: 1, Role: "tool", JSON: []byte(`{"role":"tool","tool_call_id":"\ufffd","content":"SECRET_ID_02"}`)},
				},
			},
			{
				name: "leading_u000b_vtab",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{}}]}`)},
					{Seq: 1, Role: "tool", JSON: []byte("\v" + `{"role":"tool","tool_call_id":"x","content":"SECRET_ID_02"}`)},
				},
			},
			{
				name: "raw_nul_in_id",
				rows: []Row{
					{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"x\u0000y","name":"bash","arguments":{}}]}`)},
					{Seq: 1, Role: "tool", JSON: []byte("{\"role\":\"tool\",\"tool_call_id\":\"x\x00y\",\"content\":\"SECRET_ID_02\"}")},
				},
			},
		}
		for _, tc := range badPairs {
			t.Run(tc.name, func(t *testing.T) {
				msgs, seqs, skipped := DecodeRows(tc.rows)
				if skipped != 1 {
					t.Fatalf("%s: expected skipped=1, got %d", tc.name, skipped)
				}
				for _, g := range []Granularity{GranularityMessage, GranularityExchange} {
					for _, u := range Extract("s_id", msgs, seqs, g) {
						if strings.Contains(u.Text, "SECRET_ID_02") {
							t.Fatalf("%s (%s) leaked secret: %+v", tc.name, g, u)
						}
					}
				}
			})
		}

		// Positive controls: literal U+FFFD (escaped + raw UTF-8) and valid surrogate pair.
		posRows := []Row{
			{Seq: 0, Role: "assistant", JSON: []byte(`{"role":"assistant","tool_calls":[{"id":"\ufffd","name":"bash","arguments":{}},{"id":"\ud83d\ude00","name":"bash","arguments":{}}]}`)},
			{Seq: 1, Role: "tool", JSON: []byte("{\"role\":\"tool\",\"tool_call_id\":\"\xef\xbf\xbd\",\"content\":\"LITERAL_UFFFD_OK\"}")},
			{Seq: 2, Role: "tool", JSON: []byte(`{"role":"tool","tool_call_id":"\ud83d\ude00","content":"VALID_SURROGATE_PAIR_OK\u000bTAIL"}`)},
		}
		msgs, seqs, skipped := DecodeRows(posRows)
		if skipped != 0 {
			t.Fatalf("positive U+FFFD/surrogate-pair control skipped %d", skipped)
		}
		for _, g := range []Granularity{GranularityMessage, GranularityExchange} {
			joined := ""
			for _, u := range Extract("s_id_pos", msgs, seqs, g) {
				joined += "\n" + u.Text
			}
			for _, want := range []string{"LITERAL_UFFFD_OK", "VALID_SURROGATE_PAIR_OK"} {
				if !strings.Contains(joined, want) {
					t.Fatalf("positive control %s missing in %s: %q", want, g, joined)
				}
			}
		}
	})

	// SOL02-03: Order-independent group preflight for tool rows carrying tool_calls across BOTH
	// DecodeRows+Extract AND direct Extract (bypassing DecodeRows).
	t.Run("SOL02_03_OrderIndependentGroupPreflight", func(t *testing.T) {
		m0 := protocol.Message{
			Role: "assistant",
			ToolCalls: []protocol.ToolCall{
				{ID: "x", Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo x"}`)},
				{ID: "y", Name: "bash", Arguments: json.RawMessage(`{"cmd":"echo y"}`)},
			},
		}
		mTarget := protocol.Message{Role: "tool", ToolCallID: "x", Content: "SECRET_ORDER_03"}
		mBad := protocol.Message{
			Role:       "tool",
			ToolCallID: "y",
			Content:    "ok",
			ToolCalls:  []protocol.ToolCall{{ID: "x", Name: "read_knowledge", Arguments: json.RawMessage(`{}`)}},
		}
		orders := []struct {
			name string
			msgs []protocol.Message
		}{
			{"late_claim", []protocol.Message{m0, mTarget, mBad}},
			{"early_claim", []protocol.Message{m0, mBad, mTarget}},
		}
		seqs := []int64{0, 1, 2}
		for _, ord := range orders {
			t.Run(ord.name, func(t *testing.T) {
				// Path A: DecodeRows + Extract.
				var rows []Row
				for i, m := range ord.msgs {
					b, _ := json.Marshal(m)
					rows = append(rows, Row{Seq: int64(i), Role: m.Role, JSON: b})
				}
				dMsgs, dSeqs, skipped := DecodeRows(rows)
				if skipped != 1 {
					t.Fatalf("%s DecodeRows skipped=%d, want 1", ord.name, skipped)
				}
				for _, g := range []Granularity{GranularityMessage, GranularityExchange} {
					for _, u := range Extract("s_ord_dec", dMsgs, dSeqs, g) {
						if strings.Contains(u.Text, "SECRET_ORDER_03") {
							t.Fatalf("%s DecodeRows+Extract(%s) leaked secret: %+v", ord.name, g, u)
						}
					}
					// Path B: Direct Extract without DecodeRows.
					for _, u := range Extract("s_ord_dir", ord.msgs, seqs, g) {
						if strings.Contains(u.Text, "SECRET_ORDER_03") {
							t.Fatalf("%s direct Extract(%s) leaked secret: %+v", ord.name, g, u)
						}
					}
				}
			})
		}
	})
}
