package exp002r

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSolGateBudgetClaim(t *testing.T) {
	for _, name := range []string{"missing", "truncated", "changed_schema", "other_run", "other_authorization", "other_ledger", "partial_publish", "lost_consumption", "stopped", "valid"} {
		t.Run(name, func(t *testing.T) {
			f := newIdentityFixture(t, opusBUsage(100, 50))
			auth := "auth-" + f.runID
			claim := authorizationPath(f.registry, auth)
			resume := f.cfg(OpenResume, "")
			require := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			if name == "partial_publish" {
				c := f.cfg(OpenCreate, auth)
				c.SyncHook = func(*os.File) error { return errors.New("first ledger sync failed") }
				f.refused("create", ErrBudgetStateUncertain, f.ledger, c, nil)
				f.refused("resume", ErrBudgetStateUncertain, f.ledger, resume, nil)
				c.RunID += "-different"
				c.SyncHook = nil
				f.refused("create another run", ErrAuthorizationUsed, filepath.Join(t.TempDir(), "ledger.json"), c, nil)
				return
			}
			p := f.create()
			if code := opusBPost(p, context.Background(), "historical-request", opusBTag, opusBBody).Code; code != 200 {
				t.Fatalf("setup returned %d", code)
			}
			var c authorizationClaim
			raw, err := readRecord(claim, &c)
			require(err)
			want := ErrBudgetStateUncertain
			switch name {
			case "missing":
				require(os.Remove(claim))
			case "truncated":
				require(os.WriteFile(claim, raw[:len(raw)/2], 0o600))
			case "changed_schema", "other_run":
				if name == "other_run" {
					c.RunID += "-different"
				} else {
					c.Schema = "unexpected"
				}
				b, err := canonicalRecord(c)
				require(err)
				require(os.WriteFile(claim, b, 0o600))
			case "other_authorization":
				resume.AuthorizationRef = "other-authorization"
			case "other_ledger":
				// A canonical, checksummed ledger carrying the wrong authorization.
				s, err := readProxyState(f.ledger)
				require(err)
				s.AuthorizationRefSHA256 = strings.Repeat("a", 64)
				s.StateChecksumSHA256, err = computeStateChecksum(s)
				require(err)
				b, err := canonicalRecord(s)
				require(err)
				require(os.WriteFile(f.ledger, b, 0o600))
			case "lost_consumption":
				require(os.Remove(claim + ".used"))
			case "stopped":
				require(p.Stop("OWNER_STOP"))
				want = ErrExperimentHalted
			case "valid":
				re, err := NewLoopbackMockAdmissionProxy(f.url, f.ledger, resume)
				require(err)
				if s := re.StateSnapshot(); s.TotalForwarded != 1 || s.TotalTokens != 150 || !s.SeenRequestIDs["historical-request"] {
					t.Fatal("lost historical ledger")
				}
				return
			}
			before, err := os.ReadFile(f.ledger)
			require(err)
			beforeClaim, _ := os.ReadFile(claim)
			f.refused("resume", want, f.ledger, resume, nil)
			if name == "missing" {
				create := f.cfg(OpenCreate, auth)
				create.RunID += "-replacement"
				f.refused("reuse after single claim loss", ErrAuthorizationUsed, filepath.Join(t.TempDir(), "ledger.json"), create, nil)
			}
			after, err := os.ReadFile(f.ledger)
			require(err)
			afterClaim, _ := os.ReadFile(claim)
			if !bytes.Equal(before, after) || !bytes.Equal(beforeClaim, afterClaim) || f.hits.Load() != 1 {
				t.Fatal("refusal mutated evidence or contacted upstream")
			}
		})
	}
}

func TestSolGatePreflightAccountingAndFinal(t *testing.T) {
	usage := func(body string, n int) string {
		return strings.Replace(body, `"completion_tokens":12,"total_tokens":132`, fmt.Sprintf(`"completion_tokens":%d,"total_tokens":%d`, n, 120+n), 1)
	}
	for _, tc := range []struct {
		name                    string
		first                   pfReply
		second, reason, account string
		hits                    int64
		observed                int64
	}{
		{"255", pfReply{body: usage(pfToolCallResponse, 255)}, pfFinalResponse, "", "usage_observed", 2, 255},
		{"256", pfReply{body: usage(pfToolCallResponse, 256)}, pfFinalResponse, "", "usage_observed", 2, 256},
		{"257", pfReply{body: usage(pfToolCallResponse, 257)}, pfFinalResponse, "USAGE_EXCEEDS_RESERVATION", "contract_violation", 1, 257},
		{"missing", pfReply{body: strings.Replace(pfToolCallResponse, `,"usage":{"prompt_tokens":120,"completion_tokens":12,"total_tokens":132}`, "", 1)}, pfFinalResponse, "USAGE_MISSING_OR_INVALID", "unconfirmed", 1, -1},
		{"invalid", pfReply{body: usage(pfToolCallResponse, -1)}, pfFinalResponse, "USAGE_MISSING_OR_INVALID", "unconfirmed", 1, -1},
		{"429_usage", pfReply{status: 429, body: `{"error":{"message":"not persisted"},"usage":{"prompt_tokens":120,"completion_tokens":12}}`}, pfFinalResponse, "HTTP_STATUS_NOT_200", "usage_observed", 1, 12},
		{"503_overrun", pfReply{status: 503, body: usage(pfToolCallResponse, 257)}, pfFinalResponse, "USAGE_EXCEEDS_RESERVATION", "contract_violation", 1, 257},
		{"lost", pfReply{drop: true}, pfFinalResponse, "TRANSPORT_ERROR", "unconfirmed", 1, -1},
		{"again", pfReply{body: pfToolCallResponse}, pfToolCallResponse, "FINAL_COMPLETION_NOT_TERMINAL_TEXT", "usage_observed", 2, 12},
		{"abnormal_stop", pfReply{body: pfToolCallResponse}, strings.Replace(pfFinalResponse, `"stop"`, `"length"`, 1), "FINAL_COMPLETION_NOT_TERMINAL_TEXT", "usage_observed", 2, 12},
		{"blank", pfReply{body: pfToolCallResponse}, strings.Replace(pfFinalResponse, `"DONE"`, `"  "`, 1), "RESPONSE_PROTOCOL_INVALID", "usage_observed", 2, 12},
		{"wrong_model", pfReply{body: pfToolCallResponse}, strings.Replace(pfFinalResponse, FixedModelID, "other", 1), "MODEL_MISMATCH", "usage_observed", 2, 12},
		{"final_bad_usage", pfReply{body: pfToolCallResponse}, strings.Replace(pfFinalResponse, `"completion_tokens":2`, `"completion_tokens":null`, 1), "USAGE_MISSING_OR_INVALID", "usage_observed", 2, 12},
		{"invalid_protocol", pfReply{body: pfToolCallResponse}, `{"choices":`, "RESPONSE_PROTOCOL_INVALID", "usage_observed", 2, 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPFProvider(t, true, func(n int64, _ *http.Request) pfReply {
				if n == 1 {
					return tc.first
				}
				return pfReply{body: tc.second}
			})
			cfg := pfConfig(t, p.srv.URL)
			a := pfAuth(t, cfg)
			env := pfEnv(t, p, cfg, a)
			ev, err := runProviderPreflight(context.Background(), cfg, a, env)
			b, marshalErr := json.Marshal(ev)
			if marshalErr != nil {
				t.Fatal(marshalErr)
			}
			if _, verifyErr := VerifyProviderPreflightEvidence(cfg, b); verifyErr != nil {
				t.Fatal(verifyErr)
			}
			t.Logf("hits=%d verdict=%s reason=%s", p.hits.Load(), ev.Verdict, ev.StopReason)
			if p.hits.Load() != tc.hits || ev.StopReason != tc.reason || (err == nil) != (tc.reason == "") {
				t.Fatalf("wrong verdict: %v", err)
			}
			r := ev.Requests[0]
			if r.AccountingStatus != tc.account || (r.LockedCostPicos > 0) != (tc.account != "usage_observed") {
				t.Fatalf("wrong accounting: %s lock=%d", r.AccountingStatus, r.LockedCostPicos)
			}
			if tc.observed < 0 && r.Usage != nil || tc.observed >= 0 && (r.Usage == nil || r.Usage.Completion != tc.observed) {
				t.Fatal("lost or invented Usage")
			}
			dir := filepath.Join(env.admission.root, sha256Hex([]byte(a.AuthorizationID)))
			var persisted preflightSettlement
			if _, err := readRecord(filepath.Join(dir, "1-result"), &persisted); err != nil || persisted.Status != r.AccountingStatus || persisted.LockedCostPicos != r.LockedCostPicos || (persisted.ObservedUsage == nil) != (r.Usage == nil) || (r.Usage != nil && *persisted.ObservedUsage != *r.Usage) {
				t.Fatalf("durable first result does not match observation: %+v %v", persisted, err)
			}
			if tc.hits == 1 {
				if _, err := os.Lstat(filepath.Join(dir, "2-reserved")); !os.IsNotExist(err) {
					t.Fatalf("unexpected request 2 reservation: %v", err)
				}
			}
		})
	}
}

func TestSolGatePreflightConsumption(t *testing.T) {
	for _, name := range []string{"concurrent", "settlement_failure", "claim_failure", "reservation_failure", "lost_claim", "identity_changed", "tls_changed", "no_cost"} {
		t.Run(name, func(t *testing.T) {
			p := newPFProvider(t, true, pfHappy)
			cfg := pfConfig(t, p.srv.URL)
			a := pfAuth(t, cfg)
			env := pfEnv(t, p, cfg, a)
			d := env.admission
			ctx := context.Background()
			dir := filepath.Join(d.root, sha256Hex([]byte(a.AuthorizationID)))
			switch name {
			case "concurrent":
				var wg sync.WaitGroup
				for range 4 {
					wg.Add(1)
					go func() {
						defer wg.Done()
						if _, err := runProviderPreflight(ctx, cfg, a, env); err != nil && !errors.Is(err, ErrPreflightAuthorizationConsumed) {
							t.Error(err)
						}
					}()
				}
				wg.Wait()
				if p.hits.Load() != 2 {
					t.Fatalf("want one execution, hits=%d", p.hits.Load())
				}
				return
			case "identity_changed":
				a.Binding.CandidateTree = strings.Repeat("e", 40)
			case "no_cost":
				a.Binding.CostEvidenceSHA256 = ""
			case "tls_changed":
				a.Binding.TLSSPKISHA256 = strings.Repeat("e", 64)
				d.binding = a.Binding
				raw, _ := canonicalRecord(a)
				d.authorizationSHA256 = sha256Hex(raw)
			case "settlement_failure", "claim_failure", "reservation_failure":
				target := map[string]string{"settlement_failure": "1-result", "claim_failure": "claim", "reservation_failure": "1-reserved"}[name]
				d.write = func(path string, raw []byte) error {
					if filepath.Base(path) == target {
						return errors.New("injected durable write failure")
					}
					return writeExclusiveRecord(path, raw)
				}
			}
			ev, err := runProviderPreflight(ctx, cfg, a, env)
			wantHits := int64(0)
			if name == "lost_claim" {
				wantHits = 2
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(filepath.Join(dir, "claim")); err != nil {
					t.Fatal(err)
				}
			} else if err == nil {
				t.Fatal("expected refusal")
			}
			if name == "settlement_failure" {
				wantHits = 1
				var reserve preflightReservation
				if _, err := readRecord(filepath.Join(dir, "1-reserved"), &reserve); err != nil || reserve.ReservedCostPicos != 10 {
					t.Fatalf("missing durable lock: %+v %v", reserve, err)
				}
				if ev.StopReason != "ACCOUNTING_PERSISTENCE_FAILED" || ev.Requests[0].Usage == nil || ev.Requests[0].LockedCostPicos != 10 {
					t.Fatal("persistence failure lost observation or budget")
				}
				b, _ := json.Marshal(ev)
				if _, err := VerifyProviderPreflightEvidence(cfg, b); err != nil {
					t.Fatal(err)
				}
			}
			switch name {
			case "identity_changed", "no_cost":
				if !errors.Is(err, ErrPreflightAuthorizationMismatch) || p.conns.Load() != 0 {
					t.Fatalf("not refused before dial: %v", err)
				}
			default:
				// Reopen against the same registry with the normal writer; the previous
				// run's claims cannot be retried or redirected to another output file.
				next := *d
				next.write = nil
				env.admission = &next
				if _, err := runProviderPreflight(ctx, cfg, a, env); !errors.Is(err, ErrPreflightAuthorizationConsumed) {
					t.Fatalf("second call: %v", err)
				}
			}
			t.Logf("hits=%d stop=%s error=%v", p.hits.Load(), ev.StopReason, err)
			if p.hits.Load() != wantHits {
				t.Fatalf("expected %d hits, got %d", wantHits, p.hits.Load())
			}
		})
	}
}
