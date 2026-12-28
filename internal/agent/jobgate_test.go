package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

// scriptedJobs reports active jobs from a list of answers, one per lookup; past the end it repeats the
// last one.
type scriptedJobs struct {
	answers [][]ActiveJob
	err     error
	calls   int
	runIDs  []string
}

func (j *scriptedJobs) ActiveJobs(_ context.Context, runID string) ([]ActiveJob, error) {
	j.runIDs = append(j.runIDs, runID)
	defer func() { j.calls++ }()
	if j.err != nil {
		return nil, j.err
	}
	if j.calls < len(j.answers) {
		return j.answers[j.calls], nil
	}
	return j.answers[len(j.answers)-1], nil
}

// specTools offers the named tools and runs them through scriptTools, so a test chooses the job controls a
// step offers.
type specTools struct {
	*scriptTools
	names []string
}

func (t specTools) Specs([]string) []protocol.ToolSpec {
	out := make([]protocol.ToolSpec, 0, len(t.names))
	for _, name := range t.names {
		out = append(out, protocol.ToolSpec{Name: name})
	}
	return out
}

type reportJobs struct {
	active      []ActiveJob
	stallLookup bool
	wait        func(context.Context, string) error
}

func (j *reportJobs) ActiveJobs(ctx context.Context, runID string) ([]ActiveJob, error) {
	if j.stallLookup {
		j.stallLookup = false
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return j.active, nil
}

func (j *reportJobs) WaitForReportJob(ctx context.Context, id string) error {
	return j.wait(ctx, id)
}

func TestJobGateReportOnlyWait(t *testing.T) {
	const workflow = `{"id":"build","entry":"start","actions":{
		"start":{"allowedTools":["bash"],"outcomes":[{"when":{"tool":"bash","ok":true},"set":{"started":true}}],
		"completeWhen":{"fact":"started"},"routes":[{"to":"report"}]},
		"report":{"terminal":true,"allowedTools":[]}}}`
	for _, tc := range []struct {
		name, status, kind string
		limit, requests    int
		waitLimit          time.Duration
	}{
		{"finished", StatusCompleted, "", 2, 2, 0},
		{"still active at cutoff", StatusInterrupted, KindMaxSteps, 2, 2, 10 * time.Second},
		{"blocked lookup", StatusInterrupted, KindMaxSteps, 2, 2, 10 * time.Second},
		{"no deadline", StatusInterrupted, KindMaxSteps, 2, 2, time.Minute},
		{"cancelled", StatusInterrupted, KindCancelled, 2, 1, 0},
		{"read failed", StatusFailed, KindStorage, 2, 1, 0},
		{"request limit", StatusInterrupted, KindBudgetModelRequests, 1, 1, 0},
		{"exact token limit", StatusInterrupted, KindBudgetTokens, 2, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				store := newState("report")
				store.seed(t, []byte(workflow), nil)
				active := []ActiveJob{{ID: "one", State: "queued"}, {ID: "two", State: "running"}}
				jobs := &reportJobs{active: active, stallLookup: tc.name == "blocked lookup"}
				start := time.Now()
				jobs.wait = func(ctx context.Context, id string) error {
					switch tc.name {
					case "cancelled":
						cancel()
						return ctx.Err()
					case "read failed":
						<-ctx.Done()
						return errors.New("unavailable job state")
					case "request limit", "exact token limit":
						t.Fatal("waited for a report the budget cannot admit")
					}
					if id == "two" && tc.waitLimit > 0 {
						<-ctx.Done()
						return ctx.Err()
					}
					time.Sleep(3 * time.Second)
					jobs.active = jobs.active[1:]
					return nil
				}
				opts := Options{Session: testRef, RunID: "run", MaxSteps: 2, Budget: config.Budget{MaxModelRequests: tc.limit}}
				first := shellCall("start")
				if tc.kind == KindBudgetTokens {
					first.Usage = completePricedUsage(8000, 0, 192)
					opts.Budget.TokenBudget = first.Usage.TotalTokens
				}
				p := &scriptedProvider{responses: []protocol.ProviderResponse{first, answer("report")}}
				loop := Loop{Models: testModels(p), Store: store, Tools: fakeTools{}, Jobs: jobs}
				if tc.name != "no deadline" {
					opts.Deadline = start.Add(20 * time.Second)
				}
				result, err := loop.Run(ctx, "report", opts)
				assertExit(t, store, result, tc.status, tc.kind)
				if (err == nil) != (tc.kind == "") || len(p.seen) != tc.requests || result.Spend.ToolCalls != 1 {
					t.Fatalf("requests=%d result=%+v err=%v", len(p.seen), result, err)
				}
				if tc.name == "finished" && (result.Final != "report" || time.Since(start) != 6*time.Second || len(blockedRows(store)) != 0) {
					t.Fatalf("report not held until both jobs settled: %+v elapsed=%s", result, time.Since(start))
				}
				if tc.waitLimit > 0 && (time.Since(start) != tc.waitLimit || len(blockedRows(store)) != 1) {
					t.Fatalf("wait bypassed reply margin or final gate: elapsed=%s rows=%v", time.Since(start), blockedRows(store))
				}
			})
		})
	}
}

// A final answer while the run's job is running is refused with a correction naming the job; once the
// job has ended the next answer completes the run.
func TestJobGateRefusesFinalWhileARunJobIsActive(t *testing.T) {
	for _, c := range []struct {
		name        string
		interactive bool
	}{
		{"task", false},
		{"interactive", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := newState("jg")
			jobs := &scriptedJobs{answers: [][]ActiveJob{
				{{ID: "job_1", State: "running", Command: "make test"}},
				nil,
			}}
			provider := &funcProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				return answer("done"), nil
			}}
			tools := specTools{scriptTools: okTools(), names: []string{"bash", "job_wait"}}
			result, err := (&Loop{Models: testModels(provider), Store: store, Tools: tools, Jobs: jobs}).Run(context.Background(), "jg",
				Options{Session: testRef, MaxSteps: 5, RunID: "run-j", Interactive: c.interactive})
			if err != nil {
				t.Fatal(err)
			}
			assertExit(t, store, result, StatusCompleted, "")
			blocked := blockedRows(store)
			// A plain conversation Turn ends with its answer (ADR-0006 D3, ADR-0019 §3): its job is kept, not refused.
			if c.interactive {
				if len(blocked) != 0 || provider.n != 1 || jobs.calls != 0 {
					t.Fatalf("ordinary turn: corrections=%q requests=%d jobChecks=%d", blocked, provider.n, jobs.calls)
				}
				return
			}
			if len(blocked) != 1 || !strings.Contains(blocked[0], "job_1 running: make test") || !strings.Contains(blocked[0], "job_wait") {
				t.Fatalf("corrections = %q, want one naming job_1 and job_wait", blocked)
			}
			if provider.n != 2 || jobs.runIDs[0] != "run-j" {
				t.Fatalf("requests=%d runIDs=%v, want 2 requests asked for run-j", provider.n, jobs.runIDs)
			}
		})
	}
}

// A step whose job controls are partly or wholly denied names only the controls it offers, the final answer
// stays refused while the scripted job runs, and the run completes once the job leaves the active state.
func TestJobGateNamesOnlyOfferedJobControls(t *testing.T) {
	cases := []struct {
		name     string
		denied   []string
		want     string
		unwanted []string
	}{
		{"wait denied", []string{"job_wait"}, "Use job_status to check for a state change.", []string{"Use job_wait"}},
		{"wait and status denied", []string{"job_wait", "job_status"}, "Use job_cancel only for a job no longer needed.", []string{"Use job_wait", "Use job_status"}},
		{"no control denied", []string{"job_wait", "job_status", "job_cancel"}, "No wait, status, or cancel action is offered in this step. The job may still finish independently.", []string{"Use job_wait", "Use job_status", "Use job_cancel"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := newState("jn")
			running := []ActiveJob{{ID: "job_1", State: "running", Command: "make test"}}
			jobs := &scriptedJobs{answers: [][]ActiveJob{running, running, nil}}
			provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				return answer("done"), nil
			}}
			tools := specTools{scriptTools: okTools(), names: []string{"bash", "job_wait", "job_status", "job_cancel"}}
			result, err := (&Loop{Models: testModels(provider), Store: store, Tools: tools, Jobs: jobs}).Run(context.Background(), "jn",
				Options{Session: testRef, MaxSteps: 6, RunID: "run-n", ToolDenylist: c.denied})
			if err != nil {
				t.Fatal(err)
			}
			assertExit(t, store, result, StatusCompleted, "")
			blocked := blockedRows(store)
			if provider.n != 3 || len(blocked) != 2 {
				t.Fatalf("requests=%d corrections=%d, want 3 requests and 2 refusals", provider.n, len(blocked))
			}
			for _, correction := range blocked {
				if !strings.Contains(correction, c.want) || !strings.Contains(correction, "job_1 running: make test") {
					t.Fatalf("correction = %q, want %q naming job_1", correction, c.want)
				}
				for _, phrase := range c.unwanted {
					if strings.Contains(correction, phrase) {
						t.Fatalf("correction offers a denied control: %q", correction)
					}
				}
			}
		})
	}
}

// A repeated final answer cannot abandon live resources; the explicit host step limit ends the run.
func TestJobGateObeysExplicitStepLimit(t *testing.T) {
	store := newState("jb")
	jobs := &scriptedJobs{answers: [][]ActiveJob{{{ID: "job_1", State: "queued", Command: "sleep 999"}}}}
	provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		return answer("done"), nil
	}}
	result, err := (&Loop{Models: testModels(provider), Store: store, Tools: okTools(), Jobs: jobs}).Run(context.Background(), "jb",
		Options{Session: testRef, MaxSteps: 10, RunID: "run-b"})
	if err == nil {
		t.Fatal("expected the explicit step limit")
	}
	assertExit(t, store, result, StatusInterrupted, KindMaxSteps)
	if provider.n != 10 {
		t.Fatalf("requests=%d, want 10", provider.n)
	}
}

// An unreadable job state cannot certify completion: the run fails with the lookup error, sends no second
// request and writes no correction, because the run owns no proof that its jobs are finished.
func TestJobGateUnreadableStateCannotCertifyCompletion(t *testing.T) {
	store := newState("je")
	injected := errors.New("database is locked")
	jobs := &scriptedJobs{err: injected}
	provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		return answer("done"), nil
	}}
	result, err := (&Loop{Models: testModels(provider), Store: store, Tools: okTools(), Jobs: jobs}).Run(context.Background(), "je",
		Options{Session: testRef, MaxSteps: 3, RunID: "run-e"})
	if !errors.Is(err, injected) {
		t.Fatalf("err = %v, want the injected lookup error", err)
	}
	assertExit(t, store, result, StatusFailed, KindStorage)
	if provider.n != 1 || len(blockedRows(store)) != 0 {
		t.Fatalf("requests=%d corrections=%d, want 1 and 0", provider.n, len(blockedRows(store)))
	}
}
