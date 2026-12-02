package monitor

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/protocol"
)

// Volatile parts must not split one action into several; chosen names and small numbers must not merge
// different actions (counterexamples of the design's norm, 15 §2.1).
func TestNormArgsMasksVolatilePartsOnly(t *testing.T) {
	same := [][2]string{
		{"pytest /tmp/tmpa8k2j1/test_x.py", "pytest /tmp/tmpq0zz93/test_x.py"},
		{"cat /var/folders/x1/abc_def/T/go-build123/out", "cat /private/var/folders/9z/qqq/T/go-build123/out"},
		{"kill pid 48121", "kill pid 50002"},
		{"log since 2026-12-01T10:22:01Z", "log since 2026-11-30T08:00:00Z"},
		{"git show 4f9c2e1d0a", "git show 9e7a01bc33"},
		{"rm run-6b2f0c3a-1d2e-4f5a-8b9c-0d1e2f3a4b5c.json", "rm run-00000000-1111-4222-8333-444455556666.json"},
		{"go   test\n./...", "go test ./..."},
	}
	for _, p := range same {
		if a, b := NormArgs(p[0]), NormArgs(p[1]); a != b {
			t.Errorf("NormArgs should merge\n %q -> %q\n %q -> %q", p[0], a, p[1], b)
		}
	}
	different := [][2]string{
		{"sed -n 1,40p main.go", "sed -n 41,80p main.go"},
		{"git apply /tmp/a.diff", "git apply /tmp/b.diff"},
		{"curl localhost:8080/health", "curl localhost:9090/health"},
		{"python train.py --epochs 3", "python train.py --epochs 30"},
		{"cat cafe.go", "cat face.go"},
	}
	for _, p := range different {
		if NormArgs(p[0]) == NormArgs(p[1]) {
			t.Errorf("NormArgs merged different actions %q and %q into %q", p[0], p[1], NormArgs(p[0]))
		}
	}
}

func TestClassFindsTheFirstErrorLineAndMasksNumbers(t *testing.T) {
	lc := func(obj map[string]any) string {
		raw, _ := json.Marshal(obj)
		return string(raw)
	}
	a := Call{Outcome: Failed, Result: lc(map[string]any{"exitCode": 1, "command": "pytest -x error_handling.py", "stdout": "collected 3 items\ntest_a.py:42: AssertionError: 3 != 4\n", "deadline": map[string]any{"remainingSec": 800}})}
	b := Call{Outcome: Failed, Result: lc(map[string]any{"exitCode": 1, "command": "pytest -x", "stdout": "collected 9 items\ntest_a.py:57: AssertionError: 5 != 6\n", "deadline": map[string]any{"remainingSec": 12}})}
	if Class(a) != Class(b) || Class(a) != "test_a.py:#: assertionerror: # != #" {
		t.Fatalf("classes %q and %q", Class(a), Class(b))
	}
	// The echoed command is not tool output, even when it contains an error word.
	c := Call{Outcome: Failed, Result: lc(map[string]any{"exitCode": 2, "command": "grep -r error .", "stdout": ""})}
	if got := Class(c); got != "exit=2" {
		t.Fatalf("class of a failure without an error line: %q", got)
	}
	if got := ExitClass(a); got != "exit=1" {
		t.Fatalf("exit class %q", got)
	}
	omp := Call{Outcome: Failed, Result: "[error]\nedit rejected: hash #A1B2 is not from this session"}
	if got := Class(omp); got != "edit rejected: hash #a#b# is not from this session" {
		t.Fatalf("OMP class %q", got)
	}
	if Class(Call{Outcome: OK, Result: "error everywhere"}) != "" {
		t.Fatal("a successful call has no class")
	}
	if Class(Call{Outcome: Denied}) != "denied" {
		t.Fatal("denied class")
	}
}

// LumenCortex's shell tool stores each stream as a head/tail snapshot object (streambuf.Snapshot), not
// as a string; the row below is the stored shape of a TB2 trial's failed coqc call. Reading only
// string members classed 243 of 258 failed TB2 bash calls by their exit code (MON-F1).
func TestClassReadsShellStreamSnapshots(t *testing.T) {
	stored := `{"cancelled":false,"command":"coqc plus_comm.v","durationNanos":686434792,"exitCode":1,` +
		`"stderr":{"head":"File \"./plus_comm.v\", line 11, characters 10-18:\nError: In environment\nm : nat\n","tail":"File \"./plus_comm.v\", line 11, characters 10-18:\nError: In environment\nm : nat\n","total":71,"truncated":false},` +
		`"stdout":{"head":"","tail":"","total":0,"truncated":false}}`
	c := Call{Outcome: Failed, Result: stored}
	if got := Class(c); got != "error: in environment" {
		t.Fatalf("class %q", got)
	}
	if got := FailureLine(c); got != "Error: In environment" {
		t.Fatalf("failure line %q", got)
	}
	// A long stream keeps its head and its tail; the error can be in the tail only.
	long := `{"exitCode":1,"stdout":{"head":"step 1 ok\nstep 2 ok\n","tail":"step 999 ok\nModuleNotFoundError: No module named 'numpy'\n","total":90000,"truncated":true}}`
	if got := FailureLine(Call{Outcome: Failed, Result: long}); got != "ModuleNotFoundError: No module named 'numpy'" {
		t.Fatalf("tail error line %q", got)
	}
	// Empty snapshots still leave the exit code.
	empty := `{"exitCode":2,"stderr":{"head":"","tail":"","total":0,"truncated":false},"stdout":{"head":"","tail":"","total":0,"truncated":false}}`
	if got := Class(Call{Outcome: Failed, Result: empty}); got != "exit=2" {
		t.Fatalf("empty snapshot class %q", got)
	}
}

func TestMonitorLadderCountsSignaturesNotCalls(t *testing.T) {
	fail := func(args, line string) Call {
		return Call{Tool: "bash", Args: "command: " + args, Outcome: Failed, Result: `{"exitCode":1,"stderr":"` + line + `"}`}
	}
	calls := []Call{
		fail("go test ./x", "x_test.go:10: undefined: Foo"),
		{Tool: "read_file", Args: "path: x.go", Outcome: OK},
		fail("go test ./x", "x_test.go:12: undefined: Foo"),       // same σ: line number masked
		fail("go test ./x", "x_test.go:12: undefined: Bar"),       // other class
		fail("go test ./y", "x_test.go:3: undefined: Foo"),        // other args (./y imports ./x), same class
		fail("go test ./x", "x_test.go:99: undefined: Foo"),       // third
		{Tool: "bash", Args: "command: go test ./x", Outcome: OK}, // success does not count
		{Tool: "bash", Args: "command: go test ./x", Outcome: Unknown},
	}
	m := New(Mode{})
	var got []Alert
	for i, c := range calls {
		if a, ok := m.Observe(i, c); ok {
			got = append(got, a)
		}
	}
	if len(got) != 2 || got[0].Index != 2 || got[0].Level != 2 || got[1].Index != 5 || got[1].Level != 3 || got[1].N != 3 {
		t.Fatalf("alerts %+v", got)
	}
	// Arm "error persists": by (tool, class) only, the ./y failure joins the Foo signature.
	m = New(Mode{AnyArgs: true})
	n := 0
	for i, c := range calls {
		if _, ok := m.Observe(i, c); ok {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("AnyArgs alerts = %d, want 3", n)
	}
}

func TestJaccardModeMergesNearDuplicateArguments(t *testing.T) {
	call := func(args string) Call {
		return Call{Tool: "bash", Args: "command: " + args, Outcome: Failed, Result: `{"exitCode":1,"stderr":"ModuleNotFoundError: No module named 'mujoco'"}`}
	}
	m := New(Mode{Jaccard: 0.8})
	m.Observe(0, call("cd /app && python run_sim.py --steps 100 --seed 1 --out results.json"))
	if _, ok := m.Observe(1, call("cd /app && python run_sim.py --steps 100 --seed 1 --out results.json --verbose")); !ok {
		t.Fatal("near-duplicate arguments not merged")
	}
	if _, ok := m.Observe(2, call("pip install mujoco")); ok {
		t.Fatal("unrelated arguments merged")
	}
}

func TestCallsPairsResultsWithOutcomes(t *testing.T) {
	args, _ := json.Marshal(map[string]string{"command": "make"})
	s := &corpus.Session{
		ID: "s",
		Msgs: []protocol.Message{
			{Role: "user", Content: "build it"},
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "a", Name: "bash", Arguments: args}, {ID: "b", Name: "read_file", Arguments: []byte(`{"path":"Makefile"}`)}}},
			{Role: "tool", ToolCallID: "a", Content: `{"exitCode":2}`},
			{Role: "tool", ToolCallID: "b", Content: "all: x"},
			{Role: "tool", ToolCallID: "orphan", Content: "?"},
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c", Name: "bash", Arguments: args}}},
		},
		Seqs:  []int64{1, 2, 3, 4, 5, 6},
		Calls: map[string]corpus.CallOutcome{"a": {Known: true, OK: false, At: time.Unix(1, 0)}, "b": {Known: true, OK: true}},
	}
	cs := Calls(s)
	if len(cs) != 2 {
		t.Fatalf("calls %+v", cs)
	}
	if cs[0].Seq != 3 || cs[0].Outcome != Failed || !cs[0].Mutating || cs[0].Args != "command: make" || !cs[0].At.Equal(time.Unix(1, 0)) {
		t.Fatalf("first call %+v", cs[0])
	}
	if cs[1].Outcome != OK || cs[1].Mutating {
		t.Fatalf("second call %+v", cs[1])
	}
}

// A call the runtime answered without running it is marked, in LumenCortex by the row's origin and in
// OMP by the result OMP writes; its outcome is unchanged (EXP-003's counts do not move).
func TestCallsMarkCallsThatNeverRan(t *testing.T) {
	args := []byte(`{"command":"make"}`)
	s := &corpus.Session{
		Msgs: []protocol.Message{
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "a", Name: "bash", Arguments: args}, {ID: "b", Name: "bash", Arguments: args}, {ID: "c", Name: "bash", Arguments: args}}},
			{Role: "tool", ToolCallID: "a", Origin: protocol.OriginToolNotStarted, Content: `{"error":"not executed: the reply reached the output token limit while this call was being written; send the call again"}`},
			{Role: "tool", ToolCallID: "b", Content: "[error]\nTool call was not executed because the assistant ended its turn"},
			{Role: "tool", ToolCallID: "c", Content: "[error]\nmake: *** No rule to make target 'all'.  Stop."},
		},
		Seqs:  []int64{0, 1, 2, 3},
		Calls: map[string]corpus.CallOutcome{"a": {Known: true}, "b": {Known: true}, "c": {Known: true}},
	}
	cs := Calls(s)
	if len(cs) != 3 || !cs[0].NotStarted || !cs[1].NotStarted || cs[2].NotStarted {
		t.Fatalf("calls %+v", cs)
	}
	for _, c := range cs {
		if c.Outcome != Failed {
			t.Fatalf("outcome of %s = %v, want Failed", c.ID, c.Outcome)
		}
	}
}

// OMP's narration argument is the model's sentence about the call, not the call: the same command
// under a new sentence is the same action (EXP-003 R2).
func TestCallsDropTheNarrationArgument(t *testing.T) {
	s := &corpus.Session{
		Msgs: []protocol.Message{
			{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "a", Name: "bash", Arguments: []byte(`{"command":"go test ./x","cwd":"wt/a","i":"Reproducing the rejection","timeout":120}`)},
				{ID: "b", Name: "bash", Arguments: []byte(`{"command":"go test ./x","cwd":"wt/a","i":"Reproducing the stop","timeout":120}`)},
			}},
			{Role: "tool", ToolCallID: "a", Content: "[error]\nx_test.go:9: want 1"},
			{Role: "tool", ToolCallID: "b", Content: "[error]\nx_test.go:9: want 1"},
		},
		Seqs:  []int64{0, 1, 2},
		Calls: map[string]corpus.CallOutcome{"a": {Known: true}, "b": {Known: true}},
	}
	cs := Calls(s)
	if len(cs) != 2 || cs[0].Args != cs[1].Args || cs[0].Args != "command: go test ./x\ncwd: wt/a\ntimeout: 120" {
		t.Fatalf("args %q", []string{cs[0].Args, cs[1].Args})
	}
	if n := len(Replay(cs, Mode{}).Events); n != 1 {
		t.Fatalf("events = %d, want 1", n)
	}
}
