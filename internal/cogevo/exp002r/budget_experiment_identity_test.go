package exp002r

// OPUS-FINAL-BUDGET-01 / BUDGET-03: experiment identity anchors and the
// fail-closed matrix for create/resume. Every refusal must happen before any
// upstream dial.

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type identityFixture struct {
	t        *testing.T
	url      string
	hits     *atomic.Int64
	registry string
	ledger   string
	runID    string
}

func newIdentityFixture(t *testing.T, upstreamBody string) *identityFixture {
	t.Helper()
	up, hits := opusBUpstream(t, 200, upstreamBody)
	root := t.TempDir()
	return &identityFixture{t: t, url: up.URL, hits: hits, registry: filepath.Join(root, "registry"),
		ledger: filepath.Join(root, "run-a", "ledger.json"), runID: "exp002r-identity-run"}
}

func (f *identityFixture) cfg(mode OpenMode, ref string) ProxyConfig {
	cfg := opusBCfg()
	cfg.RunID, cfg.Open, cfg.RegistryDir, cfg.AuthorizationRef = f.runID, mode, f.registry, ref
	return cfg
}

func (f *identityFixture) create() *AdmissionProxy {
	f.t.Helper()
	p, err := NewLoopbackMockAdmissionProxy(f.url, f.ledger, f.cfg(OpenCreate, "auth-"+f.runID))
	if err != nil {
		f.t.Fatalf("create: %v", err)
	}
	return p
}

// refused asserts the open fails with want and that no request ever dialed.
func (f *identityFixture) refused(name string, want error, path string, cfg ProxyConfig, open func(string, string, ProxyConfig) (*AdmissionProxy, error)) {
	f.t.Helper()
	before := f.hits.Load()
	if open == nil {
		open = NewLoopbackMockAdmissionProxy
	}
	p, err := open(f.url, path, cfg)
	if p != nil || !errors.Is(err, want) {
		f.t.Fatalf("%s: got proxy=%v err=%v, want %v", name, p != nil, err, want)
	}
	if f.hits.Load() != before {
		f.t.Fatalf("%s: refusal dialed upstream", name)
	}
}

func TestBudgetIdentity_ResumeKeepsCumulativeBudget(t *testing.T) {
	f := newIdentityFixture(t, opusBUsage(100, 50))
	p := f.create()
	if c := opusBPost(p, context.Background(), "r1", opusBTag, opusBBody).Code; c != 200 {
		t.Fatalf("first request %d", c)
	}
	re, err := NewLoopbackMockAdmissionProxy(f.url, f.ledger, f.cfg(OpenResume, ""))
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if s := re.StateSnapshot(); s.TotalForwarded != 1 || s.TotalTokens != 150 || !s.SeenRequestIDs["r1"] {
		t.Fatalf("resume lost cumulative state: fwd=%d tok=%d", s.TotalForwarded, s.TotalTokens)
	}
	if c := opusBPost(re, context.Background(), "r1", opusBTag, opusBBody).Code; c != http.StatusConflict || f.hits.Load() != 1 {
		t.Fatalf("resumed proxy forgot request IDs: code=%d hits=%d", c, f.hits.Load())
	}
}

func TestBudgetIdentity_FailClosedMatrix(t *testing.T) {
	uncertain := ErrBudgetStateUncertain
	cases := []struct {
		name string
		run  func(t *testing.T, f *identityFixture)
	}{
		{"ledger_deleted", func(t *testing.T, f *identityFixture) {
			f.create()
			_ = os.Remove(f.ledger)
			f.refused("resume", uncertain, f.ledger, f.cfg(OpenResume, ""), nil)
			f.refused("hermetic", uncertain, f.ledger, opusBCfg(), nil)
		}},
		{"ledger_truncated", func(t *testing.T, f *identityFixture) {
			f.create()
			raw, _ := os.ReadFile(f.ledger)
			_ = os.WriteFile(f.ledger, raw[:len(raw)/2], 0o600)
			f.refused("resume", uncertain, f.ledger, f.cfg(OpenResume, ""), nil)
		}},
		{"ledger_checksum_bad", func(t *testing.T, f *identityFixture) {
			f.create()
			raw, _ := os.ReadFile(f.ledger)
			raw[len(raw)-4] ^= 1
			_ = os.WriteFile(f.ledger, raw, 0o600)
			f.refused("resume", uncertain, f.ledger, f.cfg(OpenResume, ""), nil)
		}},
		{"crash_between_creation_phases", func(t *testing.T, f *identityFixture) {
			cfg := f.cfg(OpenCreate, "auth-crash")
			cfg.SyncHook = func(*os.File) error { return errors.New("injected crash before first ledger") }
			f.refused("create", uncertain, f.ledger, cfg, nil)
			f.refused("resume", uncertain, f.ledger, f.cfg(OpenResume, ""), nil)
			f.refused("create again", ErrExperimentExists, f.ledger, f.cfg(OpenCreate, "auth-other"), nil)
			f.refused("hermetic", uncertain, f.ledger, opusBCfg(), nil)
		}},
		{"completion_record_lost", func(t *testing.T, f *identityFixture) {
			f.create()
			_ = os.Remove(registryAnchor(f.registry, f.runID).complete)
			f.refused("resume", uncertain, f.ledger, f.cfg(OpenResume, ""), nil)
		}},
		{"registry_anchor_deleted_ledger_present", func(t *testing.T, f *identityFixture) {
			f.create()
			_ = os.Remove(registryAnchor(f.registry, f.runID).created)
			f.refused("resume", uncertain, f.ledger, f.cfg(OpenResume, ""), nil)
		}},
		{"ledger_side_anchor_deleted", func(t *testing.T, f *identityFixture) {
			f.create()
			_ = os.Remove(hermeticAnchor(f.ledger).created)
			f.refused("resume", uncertain, f.ledger, f.cfg(OpenResume, ""), nil)
		}},
		{"creation_record_edited", func(t *testing.T, f *identityFixture) {
			f.create()
			path := registryAnchor(f.registry, f.runID).created
			raw, _ := os.ReadFile(path)
			_ = os.WriteFile(path, append(raw, ' '), 0o600)
			f.refused("resume", uncertain, f.ledger, f.cfg(OpenResume, ""), nil)
		}},
		{"runid_mismatch", func(t *testing.T, f *identityFixture) {
			f.create()
			cfg := f.cfg(OpenResume, "")
			cfg.RunID = "exp002r-other-run"
			f.refused("resume other RunID on this ledger", uncertain, f.ledger, cfg, nil)
		}},
		{"stage_changed", func(t *testing.T, f *identityFixture) {
			f.create()
			cfg := f.cfg(OpenResume, "")
			cfg.Stage = "paired_fork_formal"
			f.refused("resume", uncertain, f.ledger, cfg, nil)
		}},
		{"budget_lowered", func(t *testing.T, f *identityFixture) {
			f.create()
			cfg := f.cfg(OpenResume, "")
			cfg.MaxTokens = 999
			f.refused("resume", uncertain, f.ledger, cfg, nil)
		}},
		{"budget_raised", func(t *testing.T, f *identityFixture) {
			f.create()
			cfg := f.cfg(OpenResume, "")
			cfg.MaxRequests = 9
			f.refused("resume", uncertain, f.ledger, cfg, nil)
		}},
		{"meter_version_changed", func(t *testing.T, f *identityFixture) {
			f.create()
			f.refused("resume", uncertain, f.ledger, f.cfg(OpenResume, ""), NewLoopbackResearchMockAdmissionProxy)
		}},
		{"overrun_halted_resume", func(t *testing.T, f *identityFixture) {
			p := f.create()
			if c := opusBPost(p, context.Background(), "halt", opusBTag, opusBBody).Code; c != http.StatusBadGateway || !p.IsStopped() {
				t.Fatalf("setup: overrun did not halt (%d)", c)
			}
			f.refused("resume", ErrExperimentHalted, f.ledger, f.cfg(OpenResume, ""), nil)
		}},
		{"owner_stopped_resume", func(t *testing.T, f *identityFixture) {
			if err := f.create().Stop("OWNER_STOP"); err != nil {
				t.Fatal(err)
			}
			f.refused("resume", ErrExperimentHalted, f.ledger, f.cfg(OpenResume, ""), nil)
		}},
		{"create_existing_runid", func(t *testing.T, f *identityFixture) {
			f.create()
			f.refused("same path", ErrExperimentExists, f.ledger, f.cfg(OpenCreate, "auth-2"), nil)
			f.refused("new run dir", ErrExperimentExists, filepath.Join(t.TempDir(), "ledger.json"), f.cfg(OpenCreate, "auth-3"), nil)
		}},
		{"create_after_ledger_and_run_dir_deleted", func(t *testing.T, f *identityFixture) {
			f.create()
			_ = os.RemoveAll(filepath.Dir(f.ledger))
			f.refused("create", ErrExperimentExists, f.ledger, f.cfg(OpenCreate, "auth-2"), nil)
			f.refused("resume", uncertain, f.ledger, f.cfg(OpenResume, ""), nil)
		}},
		{"resume_unknown_runid", func(t *testing.T, f *identityFixture) {
			f.refused("resume", uncertain, f.ledger, f.cfg(OpenResume, ""), nil)
		}},
		{"resume_new_run_dir_same_runid", func(t *testing.T, f *identityFixture) {
			f.create()
			moved := filepath.Join(t.TempDir(), "ledger.json")
			raw, _ := os.ReadFile(f.ledger)
			_ = os.WriteFile(moved, raw, 0o600)
			f.refused("resume", uncertain, moved, f.cfg(OpenResume, ""), nil)
		}},
		{"authorization_reused_for_new_runid", func(t *testing.T, f *identityFixture) {
			f.create()
			cfg := f.cfg(OpenCreate, "auth-"+f.runID)
			cfg.RunID = "exp002r-second-run"
			f.refused("create", ErrAuthorizationUsed, filepath.Join(t.TempDir(), "ledger.json"), cfg, nil)
		}},
		{"authorization_mismatch_on_resume", func(t *testing.T, f *identityFixture) {
			f.create()
			f.refused("resume", uncertain, f.ledger, f.cfg(OpenResume, "auth-forged"), nil)
		}},
		{"registry_unreadable", func(t *testing.T, f *identityFixture) {
			if os.Geteuid() == 0 {
				t.Skip("root bypasses directory permissions")
			}
			f.create()
			runs := filepath.Join(f.registry, "runs")
			if err := os.Chmod(runs, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(runs, 0o700) })
			f.refused("resume", uncertain, f.ledger, f.cfg(OpenResume, ""), nil)
			cfg := f.cfg(OpenCreate, "auth-new")
			cfg.RunID = "exp002r-fresh-run"
			f.refused("create", uncertain, filepath.Join(t.TempDir(), "ledger.json"), cfg, nil)
		}},
		{"hermetic_open_of_registry_experiment", func(t *testing.T, f *identityFixture) {
			f.create()
			cfg := opusBCfg()
			cfg.RunID = f.runID
			f.refused("hermetic", uncertain, f.ledger, cfg, nil)
		}},
		{"implicit_run_id_or_relative_registry", func(t *testing.T, f *identityFixture) {
			cfg := f.cfg(OpenCreate, "auth")
			cfg.RunID = ""
			f.refused("no RunID", uncertain, f.ledger, cfg, nil)
			cfg = f.cfg(OpenResume, "")
			cfg.RegistryDir = "registry"
			f.refused("relative registry", uncertain, f.ledger, cfg, nil)
			f.refused("create without authorization", uncertain, f.ledger, f.cfg(OpenCreate, ""), nil)
		}},
		{"hermetic_creation_never_completed", func(t *testing.T, f *identityFixture) {
			path := filepath.Join(t.TempDir(), "ledger.json")
			cfg := opusBCfg()
			cfg.SyncHook = func(*os.File) error { return errors.New("injected crash before first ledger") }
			f.refused("hermetic create", uncertain, path, cfg, nil)
			f.refused("hermetic reopen", uncertain, path, opusBCfg(), nil)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newIdentityFixture(t, opusBUsage(500, 100))
			f.t = t
			tc.run(t, f)
			if f.hits.Load() > 1 {
				t.Fatalf("upstream dialed %d times; only a setup request may dial", f.hits.Load())
			}
		})
	}
}

// BUDGET-03: the report prices observed overrun at the local tariff (not a
// bill) and counts requests whose usage was never confirmed.
func TestBudgetReport_OverrunLocalTariffCostAndUnconfirmedCount(t *testing.T) {
	report := func(t *testing.T, p *AdmissionProxy) PairedForkRunReport {
		t.Helper()
		srv := httptest.NewServer(p)
		defer srv.Close()
		r, err := RunStage1PairedFork(context.Background(), ExecutorConfig{
			CorpusRoot: locateStage1CorpusRoot(t), ProxyBaseURL: srv.URL, Proxy: p,
			WorkRootDir: filepath.Join(t.TempDir(), "tasks"), Budget: DefaultStage1BudgetSpec(),
			RandomSeed: 20261203, FixedTimestamp: "2026-12-03T00:00:00Z",
		})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	t.Run("rv02_two_concurrent_overruns", func(t *testing.T) {
		entered, release := make(chan struct{}, 2), make(chan struct{})
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			entered <- struct{}{}
			<-release
			_, _ = io.WriteString(w, opusBUsage(500, 100))
		}))
		defer up.Close()
		p := opusBOpen(t, up.URL, filepath.Join(t.TempDir(), "ledger.json"), opusBCfg())
		var wg sync.WaitGroup
		for _, id := range []string{"o1", "o2"} {
			wg.Add(1)
			go func() { defer wg.Done(); opusBPost(p, context.Background(), id, opusBTag, opusBBody) }()
		}
		<-entered
		<-entered
		close(release)
		wg.Wait()
		r := report(t, p)
		// 2 x (500 x $0.56/1M + 100 x $0.84/1M) = $0.000728 at the local tariff.
		if !r.ProxyHalted || math.Abs(r.ProxyObservedOverrunCostUSD-0.000728) > 1e-15 || r.ProxyUnconfirmedRequests != 0 || r.ProxyObservedOverrunTokens != 1200 {
			t.Fatalf("halted=%v overrunUSD=%.12f unconfirmed=%d overrunTok=%d", r.ProxyHalted, r.ProxyObservedOverrunCostUSD, r.ProxyUnconfirmedRequests, r.ProxyObservedOverrunTokens)
		}
	})
	t.Run("timeout_is_unconfirmed_not_zero_anomaly", func(t *testing.T) {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		}))
		defer up.Close()
		cfg := opusBCfg()
		cfg.RequestTimeout = 100 * time.Millisecond
		p := opusBOpen(t, up.URL, filepath.Join(t.TempDir(), "ledger.json"), cfg)
		if c := opusBPost(p, context.Background(), "t1", opusBTag, opusBBody).Code; c != http.StatusGatewayTimeout {
			t.Fatalf("timeout code %d", c)
		}
		r := report(t, p)
		if !r.ProxyHalted || r.ProxyUnconfirmedRequests != 1 || r.ProxyObservedOverrunTokens != 0 || r.ProxyObservedOverrunCostUSD != 0 {
			t.Fatalf("halted=%v unconfirmed=%d overrunTok=%d overrunUSD=%v", r.ProxyHalted, r.ProxyUnconfirmedRequests, r.ProxyObservedOverrunTokens, r.ProxyObservedOverrunCostUSD)
		}
	})
}
