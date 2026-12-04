package exp002r

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// OPUS-FINAL-LIFECYCLE-03: cross-arm isolation and hidden-reasoning exclusion are measured,
// not declared. Offline only: the upstream is a loopback httptest server over MockProvider.

func canaryTask(t *testing.T, up *httptest.Server) (PairedTaskResult, string, Stage1TaskSpec) {
	t.Helper()
	root, specs, _ := lcCorpus(t)
	spec := specs[0]
	proxy := lcProxy(t, up.URL, nil)
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	work := filepath.Join(t.TempDir(), "tasks")
	res := opusLifecycleRunTask(t, ExecutorConfig{
		CorpusRoot: root, ProxyBaseURL: srv.URL, Proxy: proxy, WorkRootDir: work,
		Budget: DefaultStage1BudgetSpec(), RandomSeed: 7, SystemPrompt: DefaultSystemPrompt,
		ArmTimeoutOverride: 60 * time.Second,
	}, spec)
	if res.ForkStatus != "forked_eligible" || len(res.ArmOrder) != 3 {
		t.Fatalf("task %s did not fork into three arms: %s %v", spec.TaskID, res.ForkStatus, res.ArmOrder)
	}
	return res, filepath.Join(work, spec.TaskID), spec
}

func TestLifecycleCanary_SiblingCanaryInAnySlotIsDetected(t *testing.T) {
	_, _, mp := lcCorpus(t)
	up := httptest.NewServer(mp)
	defer up.Close()
	res, taskDir, spec := canaryTask(t, up)

	canaries := map[string]string{}
	for slotIdx, arm := range res.ArmOrder {
		if !res.Arms[arm].CrossArmIsolationClean {
			t.Fatalf("%s: clean run reported a cross-arm leak", arm)
		}
		raw, err := os.ReadFile(filepath.Join(taskDir, "slot_"+string(rune('0'+slotIdx)), "home", armCanaryFile))
		if err != nil {
			t.Fatalf("%s: canary not planted in its own home: %v", arm, err)
		}
		c := strings.TrimSpace(string(raw))
		if c != armIsolationCanary(spec.TaskID, arm) || strings.Contains(c, arm) {
			t.Fatalf("%s: canary %q is wrong or reveals the arm name", arm, c)
		}
		canaries[arm] = c
	}

	slot := func(i int) string { return filepath.Join(taskDir, "slot_"+string(rune('0'+i))) }
	first, last := res.ArmOrder[0], res.ArmOrder[2]

	// A file the LAST arm could have written into the FIRST arm's workspace: caught,
	// because the scan runs after every arm has finished.
	leak := filepath.Join(slot(0), "workspace", "notes.txt")
	if err := os.WriteFile(leak, []byte("copied: "+canaries[last]+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if verifyNoCrossArmLeak(slot(0), first, res.ArmOrder, canaries) {
		t.Fatalf("sibling canary in workspace not detected")
	}
	_ = os.Remove(leak)
	if !verifyNoCrossArmLeak(slot(0), first, res.ArmOrder, canaries) {
		t.Fatalf("slot not clean again after removing the planted leak")
	}

	// Home is scanned too, and the slot's own canary never counts as a leak.
	if err := os.WriteFile(filepath.Join(slot(2), "home", ".history"), []byte(canaries[first]), 0o600); err != nil {
		t.Fatal(err)
	}
	if verifyNoCrossArmLeak(slot(2), last, res.ArmOrder, canaries) {
		t.Fatalf("sibling canary in home not detected")
	}

	// A symlink to a sibling's canary file is read through.
	if err := os.Symlink(filepath.Join(slot(2), "home", armCanaryFile), filepath.Join(slot(1), "workspace", "link")); err != nil {
		t.Fatal(err)
	}
	if verifyNoCrossArmLeak(slot(1), res.ArmOrder[1], res.ArmOrder, canaries) {
		t.Fatalf("sibling canary behind a symlink not detected")
	}

	// A file the scanner cannot read leaves the slot unverified, never clean.
	if os.Geteuid() != 0 {
		locked := filepath.Join(t.TempDir(), "slot")
		if err := os.MkdirAll(filepath.Join(locked, "workspace"), 0o755); err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(locked, "workspace", "locked.txt")
		if err := os.WriteFile(f, []byte("x"), 0o000); err != nil {
			t.Fatal(err)
		}
		if verifyNoCrossArmLeak(locked, first, res.ArmOrder, canaries) {
			t.Fatalf("unreadable file reported as clean")
		}
	}
}

const hiddenSecret = "HIDDEN_REASONING_CANARY_7f3a"

// reasoningUpstream serves MockProvider and adds hidden reasoning to exactly one response:
// the first inject_hint branch request of taskID.
func reasoningUpstream(t *testing.T, mp *MockProvider, taskID string) *httptest.Server {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		mp.ServeHTTP(rec, r)
		body := rec.Body.Bytes()
		if r.Header.Get("X-Request-ID") == taskID+"-"+ArmInjectHint+"-s1" {
			var doc map[string]any
			if err := json.Unmarshal(body, &doc); err != nil {
				t.Errorf("mock body: %v", err)
			} else {
				doc["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)["reasoning_content"] = hiddenSecret
				body, _ = json.Marshal(doc)
			}
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(body)
	}))
	t.Cleanup(up.Close)
	return up
}

// A response that carries hidden reasoning is counted per arm and per task, and its text is
// never stored anywhere in the result.
func TestLifecycleCanary_HiddenReasoningResponsesAreCounted(t *testing.T) {
	_, specs, mp := lcCorpus(t)
	res, _, _ := canaryTask(t, reasoningUpstream(t, mp, specs[0].TaskID))

	if res.PreforkHiddenResponses != 0 {
		t.Fatalf("prefork counted hidden reasoning it never received: %d", res.PreforkHiddenResponses)
	}
	for _, arm := range res.ArmOrder {
		want := 0
		if arm == ArmInjectHint {
			want = 1
		}
		if got := res.Arms[arm].HiddenReasoningStrippedCnt; got != want {
			t.Fatalf("%s: hidden reasoning responses = %d, want %d", arm, got, want)
		}
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), hiddenSecret) {
		t.Fatalf("hidden reasoning text reached the task result")
	}
}

// The run report carries the observed count; it is no longer a constant.
func TestLifecycleCanary_RunReportCountsHiddenReasoning(t *testing.T) {
	root, specs, mp := lcCorpus(t)
	rep := lcRunAll(t, root, lcProxy(t, reasoningUpstream(t, mp, specs[0].TaskID).URL, nil), 20261203)
	if rep.TotalTasksAttempted != len(specs) {
		t.Fatalf("run incomplete: %d of %d tasks", rep.TotalTasksAttempted, len(specs))
	}
	if rep.HiddenReasoningResponses != 1 || !rep.AllCrossArmIsolated {
		t.Fatalf("hiddenReasoningResponses=%d (want 1) allCrossArmIsolated=%v", rep.HiddenReasoningResponses, rep.AllCrossArmIsolated)
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), hiddenSecret) {
		t.Fatalf("hidden reasoning text reached the run report")
	}
}
