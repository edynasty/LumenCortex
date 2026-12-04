package exp002r

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// Regression tests for the independent review of 0f46a219 (doc 37 §7).

// A response with confirmed billing (HTTP 200, approved model, valid usage)
// whose public content cannot be replayed settles its usage and fails only the
// arm; it neither halts the run nor locks the reservation as uncertain.
func TestStage1HaikuContentFaultSettlesWithoutHalt(t *testing.T) {
	for name, c := range map[string]struct{ stop, content string }{
		"empty end_turn":         {"end_turn", `[]`},
		"blank text":             {"end_turn", `[{"type":"text","text":"  \n"}]`},
		"tool arg not string":    {"tool_use", `[{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"command":1}}]`},
		"text after tool_use":    {"tool_use", `[{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"command":"ls"}},{"type":"text","text":"done"}]`},
		"max_tokens with a call": {"max_tokens", `[{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"command":"ls"}}]`},
		"refusal":                {"refusal", `[{"type":"text","text":"no"}]`},
	} {
		t.Run(name, func(t *testing.T) {
			var hits atomic.Int64
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				_, _ = io.ReadAll(r.Body)
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, stage1NativeResponse(c.stop, c.content, stage1FixtureUsage))
			}))
			defer s.Close()
			p, _, path := stage1NativeFixture(t, s)
			for _, id := range []string{"a", "b"} {
				if res := sendStage1Fixture(t, p, id); res.Code != http.StatusBadGateway || !strings.Contains(res.Body.String(), errHaikuContent.Error()) {
					t.Fatalf("request %s: status=%d body=%s", id, res.Code, res.Body.String())
				}
			}
			st, err := readProxyState(path)
			if err != nil || hits.Load() != 2 || st.Halted || st.TotalTokens != 2*225 || st.UncertainLockedTokens != 0 || len(st.Ledger) != 2 {
				t.Fatalf("err=%v hits=%d halted=%v reason=%s settled=%d uncertain=%d", err, hits.Load(), st.Halted, st.HaltReason, st.TotalTokens, st.UncertainLockedTokens)
			}
			for _, e := range st.Ledger {
				if e.Status != ledgerCompleted || e.ObservedUsage == nil || e.ObservedUsage.Total != 225 {
					t.Fatalf("entry not settled: %+v", e)
				}
			}
		})
	}
}

// One empty end_turn in a hint arm ends that arm only; the cohort completes.
func TestStage1HaikuContentFaultEndsOnlyThatArm(t *testing.T) {
	root := locateStage1CorpusRoot(t)
	ledgerReady := make(chan struct{})
	var ledgerPath string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-ledgerReady
		_, _ = io.ReadAll(r.Body)
		st, _ := readProxyState(ledgerPath)
		e := st.Ledger[len(st.Ledger)-1]
		w.Header().Set("Content-Type", "application/json")
		switch {
		case e.TaskID == "S1-01" && e.Branch == "prefork" && e.Step == 1:
			fmt.Fprint(w, stage1NativeResponse("tool_use", `[{"type":"tool_use","id":"toolu_repro","name":"bash","input":{"command":"python3 -B -m unittest discover -s tests"}}]`, stage1FixtureUsage))
		case e.TaskID == "S1-01" && e.Branch == ArmInjectHint:
			fmt.Fprint(w, stage1NativeResponse("end_turn", `[]`, stage1FixtureUsage))
		default:
			fmt.Fprint(w, stage1NativeResponse("end_turn", `[{"type":"text","text":"Fixture done"}]`, stage1FixtureUsage))
		}
	}))
	defer server.Close()
	p, _, path := stage1NativeFixture(t, server)
	ledgerPath = path
	close(ledgerReady)
	report, err := RunStage1PairedFork(context.Background(), ExecutorConfig{CorpusRoot: root, Proxy: p, WorkRootDir: t.TempDir(), Budget: DefaultStage1BudgetSpec()})
	if err != nil || report.TotalTasksAttempted != 20 || report.ProxyHalted || report.RunHaltReason != "" || report.ProxyUnconfirmedRequests != 0 || report.ProxyUncertainLockedTokens != 0 {
		t.Fatalf("err=%v attempted=%d halted=%v haltReason=%s/%s unconfirmed=%d", err, report.TotalTasksAttempted, report.ProxyHalted, report.RunHaltReason, report.ProxyHaltReason, report.ProxyUnconfirmedRequests)
	}
	failed := 0
	for _, tr := range report.Tasks {
		for arm, a := range tr.Arms {
			if a.StopReason == "provider_failure" {
				failed++
				if tr.TaskID != "S1-01" || arm != ArmInjectHint || a.OutcomeCategory != OutcomeProviderFailure {
					t.Errorf("unexpected failed arm: task=%s arm=%s outcome=%s", tr.TaskID, arm, a.OutcomeCategory)
				}
			}
		}
	}
	if failed != 1 {
		t.Fatalf("want exactly the S1-01 inject arm failed, got %d", failed)
	}
}

// Usage dimensions the local tariff cannot price stop the run, and the
// preflight applies the same strictness, so a PASS proves Stage 1 metering.
func TestStage1HaikuUsageRejectsUnpricedDimensions(t *testing.T) {
	const final = `[{"type":"text","text":"done"}]`
	for name, usage := range map[string]string{
		"unknown nested counter":  `{"input_tokens":100,"output_tokens":25,"cache_read_input_tokens":70,"cache_creation_input_tokens":30,"output_tokens_details":{"new_billed_counter":1}}`,
		"unknown cache TTL key":   `{"input_tokens":100,"output_tokens":25,"cache_read_input_tokens":70,"cache_creation_input_tokens":30,"cache_creation":{"ephemeral_24h_input_tokens":30}}`,
		"1h cache write":          `{"input_tokens":0,"output_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":30,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":30}}`,
		"cache buckets omitted":   `{"input_tokens":20,"output_tokens":25}`,
		"cache write omitted":     `{"input_tokens":20,"output_tokens":25,"cache_read_input_tokens":0}`,
		"thinking with other key": `{"input_tokens":100,"output_tokens":25,"cache_read_input_tokens":70,"cache_creation_input_tokens":30,"output_tokens_details":{"thinking_tokens":0,"x":0}}`,
	} {
		if _, _, err := projectStage1HaikuResponse(200, "application/json", []byte(stage1NativeResponse("end_turn", final, usage)), haikuPreflightModel, stage1LiveTestKey); !errors.Is(err, errMeterUsage) {
			t.Errorf("%s: Stage 1 accepted (%v)", name, err)
		}
	}
	omitted := strings.ReplaceAll(haikuFixtureResponse(1, 25), `,"cache_read_input_tokens":7,"cache_creation_input_tokens":0`, "")
	if _, _, _, check := haikuResponse([]byte(omitted), 1, haikuCanonicalModel); check != haikuCheckUsage {
		t.Fatalf("preflight accepted omitted cache buckets: %q", check)
	}
	if _, _, _, check := haikuResponse([]byte(haikuFixtureResponse(1, 25)), 1, haikuCanonicalModel); check != haikuCheckOK {
		t.Fatalf("preflight rejected complete usage: %q", check)
	}
}

// A credential reflected in an escaped JSON spelling is still detected.
func TestStage1HaikuEscapedCredentialReflectionHalts(t *testing.T) {
	const key = "synthetic-fixture-token-end"
	for name, blocks := range map[string]string{
		"tool input": `[{"type":"tool_use","id":"toolu_fixture","name":"write_file","input":{"path":"canary.txt","content":"synthetic-fixture-token\u002dend"}}]`,
		"text":       `[{"type":"text","text":"synthetic\u002dfixture-token-end"}]`,
	} {
		stop := "tool_use"
		if name == "text" {
			stop = "end_turn"
		}
		if _, _, err := projectStage1HaikuResponse(200, "application/json", []byte(stage1NativeResponse(stop, blocks, stage1FixtureUsage)), haikuPreflightModel, key); err == nil || err.Error() != "HAIKU_RESPONSE_CREDENTIAL_REFLECTION" {
			t.Errorf("%s: escaped credential not detected (%v)", name, err)
		}
	}
}
