package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/jobs"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestLeaseIdleProofExcludesRunBeforeBeginRun(t *testing.T) {
	workspace := t.TempDir()
	owner := openEngineAt(t, workspace)
	other := openEngineAt(t, workspace)
	h := newTestSession(t, owner, "lease owner")
	ctx := t.Context()
	pending, err := other.acquireRun(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer pending.Release()
	if release := owner.lockIdleLeaseOwner(ctx, h.ID); release != nil {
		release()
		t.Fatal("session was considered idle between lock acquisition and BeginRun")
	}
	if err := pending.Release(); err != nil {
		t.Fatal(err)
	}
	release := owner.lockIdleLeaseOwner(ctx, h.ID)
	if release == nil {
		t.Fatal("free session did not permit reclamation")
	}
	lock, err := other.acquireRun(ctx, h.ID)
	release()
	if !errors.Is(err, ErrRunHeld) {
		_ = lock.Release()
		t.Fatalf("run was not excluded during reclamation: %v", err)
	}
	lock, err = other.acquireRun(ctx, h.ID)
	if err != nil {
		t.Fatalf("reclamation retained ownership: %v", err)
	}
	_ = lock.Release()
}

func TestLeaseIdleProofFailsClosedOnLockError(t *testing.T) {
	e := openTestEngine(t)
	h := newTestSession(t, e, "lease owner")
	if err := os.MkdirAll(filepath.Join(e.runDir(), h.ID+".lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	if release := e.lockIdleLeaseOwner(t.Context(), h.ID); release != nil {
		release()
		t.Fatal("inaccessible lock was treated as proof of idleness")
	}
}

func TestWatchdogVerdictHasNoToolOrTranscriptAuthority(t *testing.T) {
	useGlobalConfig(t, `{"roles":{"default":"test/main","smol":"test/judge"},"providers":{"test":{"settings":{"baseURL":"http://localhost:9"},"models":{"main":{},"judge":{}}}}}`)
	e := openTestEngine(t)
	h := newTestSession(t, e, "job owner")
	ctx := t.Context()
	judge := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		t.Fatal("watchdog contacted a provider")
		return protocol.ProviderResponse{}, nil
	}}
	bindRef(e, "judge", judge)
	s := jobs.LeaseSnapshot{SessionID: h.ID, RunID: "run-lease", Alive: true, RecentBytes: 120, Elapsed: time.Hour, StdoutTail: "untrusted-output", StderrTail: "untrusted-output"}
	if result := e.judgeLease(ctx, s); result != "escalate" || judge.n != 0 {
		t.Fatalf("unauthorized request %q", result)
	}
	s.WatchdogAllowed = true
	for _, tc := range []struct {
		alive, interactive bool
		bytes              int64
		renewals           int
		want               string
	}{
		{true, false, 120, 0, "renew"},
		{true, false, 0, 0, "escalate"},
		{true, true, 0, 0, "escalate"},
		{true, true, 120, 0, "escalate"},
		{false, false, 120, 0, "escalate"},
		{true, false, 120, config.DefaultMaxRenewals, "escalate"},
	} {
		s.Alive, s.Interactive, s.RecentBytes, s.Renewals = tc.alive, tc.interactive, tc.bytes, tc.renewals
		if got := e.judgeLease(ctx, s); got != tc.want {
			t.Errorf("%+v: verdict %q", tc, got)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	s.Renewals = 0
	if got := e.judgeLease(cancelled, s); got != "escalate" {
		t.Fatalf("cancelled assessment: %s", got)
	}
	if judge.n != 0 || countRows(t, e, `select count(*) from request_envelopes where session_id=? and purpose='watchdog'`, h.ID) != 0 || countRows(t, e, `select count(*) from session_messages where session_id=? and role='assistant'`, h.ID) != 0 {
		t.Errorf("local assessment left a request or a transcript entry: calls=%d", judge.n)
	}
	cfg, err := config.Load(e.workspace)
	if err != nil {
		t.Fatal(err)
	}
	for _, budget := range []config.Budget{{}, {CostLimitUSD: 1}} {
		_, err = e.auxiliaryCompletion(ctx, cfg, auxiliaryRequest{SessionID: h.ID, Purpose: session.PurposeWatchdog, Candidates: cfg.AuxiliaryCandidates("@smol"), Budget: budget, MaxTokens: 256})
		if err == nil || judge.n != 0 {
			t.Fatal("watchdog reached the auxiliary provider path")
		}
	}
}

// The title outlives its turn while manual summary owns the run lock. A peer
// can reconcile only after the summary settles and must spare the live title.
func TestLeaseAssessmentPreservesAuxiliaryCostAcrossTurns(t *testing.T) {
	ctx := t.Context()
	started, release, updated := make(chan struct{}), make(chan struct{}), make(chan struct{})
	priced := func(text string) protocol.ProviderResponse {
		r := finalResponse(text)
		r.Usage = protocol.Usage{PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12, InputUsage: &protocol.InputUsage{
			Ordinary: protocol.TokenBucket{Known: 1, Tokens: 10}, Read: protocol.TokenBucket{Known: 1}, WriteNotApplicable: 1, CompleteInputs: 1, CompleteOutputs: 1,
		}}
		return r
	}
	e := titleEngine(t, `{"roles":{"default":"test/a","smol":"test/b"},"compaction":{"model":"test/c","keepRecentTokens":2000},"providers":{"test":{"settings":{"baseURL":"http://localhost:9"},"models":{"a":{"limit":{"context":64000,"output":2048}},"b":{"cost":{"input":1,"output":2}},"c":{"cost":{"input":1,"output":2}}}}}}`, &exitProvider{fn: func(ctx context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		close(started)
		select {
		case <-release:
			return priced("Check progress"), nil
		case <-ctx.Done():
			return protocol.ProviderResponse{}, ctx.Err()
		}
	}})
	h, err := e.NewSession(ctx, SessionOptions{Goal: "lease", Input: "Check progress."})
	if err != nil {
		t.Fatal(err)
	}
	peer := openEngineAt(t, e.workspace)
	if r := run(t, e, h.ID, AgentOptions{Interactive: true, OnTitle: func(context.Context) { close(updated) }}); r.Status != "completed" {
		t.Fatal(r.Status)
	}
	waitTitle(t, started)
	compactHistory(t, e, h.ID, 28)
	bindRef(e, "c", &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if _, err := peer.ResetContext(ctx, h.ID); !errors.Is(err, ErrRunHeld) {
			t.Fatalf("reconciliation crossed summary lock: %v", err)
		}
		if got := e.judgeLease(ctx, jobs.LeaseSnapshot{SessionID: h.ID, WatchdogAllowed: true, Alive: true, Elapsed: time.Hour, RecentBytes: 64}); got != "renew" {
			t.Fatalf("active job: %s", got)
		}
		return priced(`{"goal":"check progress","decisions":"","changes":"","pending":""}`), nil
	}})
	if report, err := e.CompactContextWith(ctx, h.ID, "test/a", "summary", ""); err != nil || report.Method != "summary" {
		t.Fatalf("summary: %+v, %v", report, err)
	}
	bindRef(peer, "a", completingProvider("done"))
	if r, err := peer.RunAgent(ctx, h.ID, AgentOptions{Interactive: true, Input: "continue"}); err != nil || r.Status != "completed" {
		t.Fatalf("peer turn: %s %v", r.Status, err)
	}
	if countRows(t, peer, `SELECT count(*) FROM request_envelopes WHERE session_id=? AND purpose='title' AND state='admitted'`, h.ID) != 1 {
		t.Fatal("peer reconciliation lost the live title")
	}
	close(release)
	waitTitle(t, updated)
	if usd, complete, err := peer.AuxiliaryCost(ctx, h.ID); err != nil || !complete || usd != 28e-6 {
		t.Fatalf("title + summary cost after peer turn: %v %t %v", usd, complete, err)
	}
}

// The binding's ownership check and Manager.Output initially see a running
// row. Only the retained-output refresh sees the real terminal record.
type retiringJobStore struct {
	jobs.Store
	reads int
}

func (s *retiringJobStore) GetJob(ctx context.Context, id string) (session.Job, error) {
	row, err := s.Store.GetJob(ctx, id)
	s.reads++
	if s.reads <= 2 {
		row.State, row.ExitCode, row.Error, row.FinishedAt = session.JobRunning, nil, "", time.Time{}
		row.StdoutBytes, row.StderrBytes = 0, 0
	}
	return row, err
}

func TestJobStatusRetirementMatchesDisposition(t *testing.T) {
	skipWithoutSh(t)
	e := openTestEngine(t)
	ctx := t.Context()
	for _, name := range []string{"job_status", "job_output"} {
		t.Run(name, func(t *testing.T) {
			h := newTestSession(t, e, name)
			job, err := e.SubmitJob(ctx, JobRequest{SessionID: h.ID, Command: "printf result; printf diagnostic >&2; exit 7"})
			if err != nil {
				t.Fatal(err)
			}
			done := waitJobState(t, e, job.ID, session.JobFailed, 5*time.Second)
			reader, err := jobs.New(jobs.Options{Store: &retiringJobStore{Store: e.store}, StateDir: e.repoDir})
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			binding := runJobs{engine: e, manager: reader, sessionID: h.ID}
			tools, err := toolset.New(toolset.Options{Workspace: e.workspace, Policy: toolset.PolicyFull, Jobs: binding})
			if err != nil {
				t.Fatal(err)
			}
			res, err := tools.Execute(ctx, name, map[string]any{"job_id": job.ID}, nil)
			var receipt struct {
				JobID, State, Error string
				ExitCode            int
				Stdout, Stderr      toolset.JobStream
			}
			if err != nil || !res.OK || !res.MutatesWorkspace || json.Unmarshal([]byte(res.Content), &receipt) != nil || receipt.JobID != job.ID || receipt.State != session.JobFailed || receipt.ExitCode != 7 || receipt.Error == "" || receipt.Error != done.Error || receipt.Stdout.Head != "result" || receipt.Stderr.Head != "diagnostic" {
				t.Fatalf("inconsistent terminal output: %+v %v", res, err)
			}
			state, err := e.TaskState(ctx, h.ID)
			if err != nil || len(state.Notifications) != 1 || state.Notifications[0].SourceID != job.ID || state.Notifications[0].Disposition != "read" {
				t.Fatalf("receipt did not acknowledge the same job: %+v %v", state.Notifications, err)
			}
		})
	}
}

func TestLeasePublicationDropsExtensionWhileWriterBlocked(t *testing.T) {
	skipWithoutSh(t)
	e := openTestEngine(t)
	h := newTestSession(t, e, "delayed lease hint")
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	entered, returned := make(chan struct{}), make(chan struct{})
	m, err := jobs.New(jobs.Options{
		Store: e.store, StateDir: t.TempDir(),
		Limits: func() config.Execution { return (&config.Execution{LeaseSeconds: 1}).Limits() },
		LeaseExpiring: func(s jobs.LeaseSnapshot, current func() bool) {
			close(entered)
			e.publishLeaseExpiring(s, current)
			close(returned)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	events, unsubscribe := e.Events(8)
	defer unsubscribe()
	func() {
		e.events.writeMu.Lock()
		defer e.events.writeMu.Unlock()
		// A deadline on the submission itself would replace the renewable lease.
		job, err := m.Submit(t.Context(), jobs.Spec{SessionID: h.ID, RunID: "owner", Workspace: e.workspace, Command: "exec sleep 30", Source: session.JobSourceAgent})
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("lease did not enter publication")
		}
		if s, err := m.Extend(ctx, h.ID, job.ID, time.Minute); err != nil || s.Escalated {
			t.Fatalf("extension blocked by publication: %+v, %v", s, err)
		}
	}()
	select {
	case <-returned:
	case <-ctx.Done():
		t.Fatal("lease publication did not finish")
	}
	for {
		select {
		case ev := <-events:
			if ev.Type == "job.lease_expiring" {
				t.Fatalf("published stale hint: %s", ev.Data)
			}
		default:
			return
		}
	}
}

func TestLeaseEscalationWakesJobWaitAndPublishesLiveMetadata(t *testing.T) {
	skipWithoutSh(t)
	useGlobalConfig(t, `{"execution":{"leaseSeconds":1,"watchdog":{"enabled":false}}}`)
	e := openTestEngine(t)
	h := newTestSession(t, e, "lease decision")
	ctx := t.Context()
	events, unsubscribe := e.Events(32)
	defer unsubscribe()
	binding := e.runJobs(h.ID, "lease-owner", e.workspace)
	tools, err := toolset.New(toolset.Options{Workspace: e.workspace, Policy: toolset.PolicyFull, Jobs: binding})
	if err != nil {
		t.Fatal(err)
	}
	job, err := binding.Submit(ctx, "printf private-output; exec sleep 30", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer e.CancelJob(ctx, job.ID)
	wait, cancel := context.WithTimeout(toolset.WithJobOutput(ctx), 6*time.Second)
	defer cancel()
	res, err := tools.Execute(wait, "job_wait", map[string]any{"timeout_sec": 20}, nil)
	var receipt struct {
		TimedOut                 *bool
		LeaseDecisionJobID       string
		Finished, Stdout, Stderr json.RawMessage
		Jobs                     []struct {
			JobID, State   string
			LeaseEscalated bool
			LeaseExpiresAt time.Time
		}
	}
	if err != nil || !res.OK || res.MutatesWorkspace || json.Unmarshal([]byte(res.Content), &receipt) != nil || receipt.TimedOut == nil || *receipt.TimedOut || receipt.LeaseDecisionJobID != job.ID || receipt.Finished != nil || receipt.Stdout != nil || receipt.Stderr != nil || strings.Contains(res.Content, "private-output") || len(receipt.Jobs) != 1 {
		t.Fatalf("lease wait consumed output or reported a terminal/timeout: %+v %v", res, err)
	}
	entry := receipt.Jobs[0]
	if entry.JobID != job.ID || entry.State != session.JobRunning || !entry.LeaseEscalated || time.Until(entry.LeaseExpiresAt) < time.Minute {
		t.Fatalf("no live grace period: %+v", entry)
	}
	for {
		select {
		case <-wait.Done():
			t.Fatal("missing live lease alert")
		case ev := <-events:
			if ev.Type != "job.lease_expiring" {
				continue
			}
			var data map[string]any
			if ev.SessionID != h.ID || ev.RunID != "lease-owner" || ev.Cursor != 0 || ev.Reliability != "live" || json.Unmarshal(ev.Data, &data) != nil || len(data) != 4 || data["jobId"] != job.ID || data["sessionId"] != h.ID || data["runId"] != ev.RunID || data["decisionBy"] != float64(entry.LeaseExpiresAt.Unix()) {
				t.Fatalf("invalid alert: %+v %s", ev, ev.Data)
			}
			return
		}
	}
}
