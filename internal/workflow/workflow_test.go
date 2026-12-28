package workflow

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const verifiedCodeFix = `{
  "version": 1,
  "id": "verified-code-fix",
  "title": "Verified code repair",
  "entry": "diagnose",
  "facts": {
    "tests": { "failed": false, "passed": false },
    "implementation": { "changed": false }
  },
  "actions": {
    "diagnose": {
      "allowedTools": ["read_file", "shell"],
      "outcomes": [{
        "id": "baseline-fails",
        "when": { "all": [
          { "tool": "shell" },
          { "arg": "command", "contains": "test" },
          { "result": "exitCode", "notEquals": 0 }
        ] },
        "set": { "tests.failed": true }
      }],
      "routes": [{ "to": "repair", "when": { "fact": "tests.failed", "equals": true } }]
    },
    "repair": {
      "allowedTools": ["read_file", "apply_patch"],
      "outcomes": [{
        "when": { "tool": "apply_patch", "ok": true },
        "set": { "implementation.changed": true }
      }],
      "completeWhen": { "fact": "implementation.changed", "equals": true },
      "routes": [{ "to": "verify" }]
    },
    "verify": {
      "terminal": true,
      "allowedTools": ["read_file", "shell"],
      "outcomes": [{
        "id": "tests-pass",
        "when": { "all": [
          { "tool": "shell" },
          { "arg": "command", "contains": "test" },
          { "result": "exitCode", "equals": 0 }
        ] },
        "set": { "tests.passed": true }
      }],
      "completeWhen": { "fact": "tests.passed", "equals": true }
    }
  }
}`

// The definition names the command tool by its pre-ADR-0019 name "shell": it admits "bash" (and no
// longer "shell") and its tool conditions match bash calls, so a workflow written before the rename keeps
// working without being edited.
func TestVerifiedCodeFixParity(t *testing.T) {
	def, err := Parse([]byte(verifiedCodeFix))
	if err != nil {
		t.Fatal(err)
	}
	rt, err := New(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rt.CurrentAction != "diagnose" || !rt.IsToolAllowed("bash") || rt.IsToolAllowed("shell") || rt.IsToolAllowed("apply_patch") {
		t.Fatalf("unexpected diagnose state: %#v", rt.Summary())
	}

	_, err = rt.ObserveTool(ToolObservation{
		Tool:   "bash",
		Args:   map[string]any{"command": "go test ./..."},
		Result: map[string]any{"ok": false, "content": `{"exitCode":1}`},
		Step:   1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rt.CurrentAction != "repair" {
		t.Fatalf("action=%s", rt.CurrentAction)
	}

	_, err = rt.ObserveTool(ToolObservation{Tool: "apply_patch", Result: map[string]any{"ok": true}, Step: 2})
	if err != nil {
		t.Fatal(err)
	}
	if rt.CurrentAction != "verify" {
		t.Fatalf("action=%s", rt.CurrentAction)
	}

	_, err = rt.ObserveTool(ToolObservation{
		Tool: "bash", Args: map[string]any{"command": "go test ./..."},
		Result: map[string]any{"ok": true, "content": `{"exitCode":0}`}, Step: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rt.Status != "ready_to_finish" || !rt.CanFinish() {
		t.Fatalf("summary=%#v", rt.Summary())
	}
	passed, _ := getPath(rt.Facts, "tests.passed")
	if passed != true {
		t.Fatalf("tests.passed=%v", passed)
	}
}

func TestVerifiedCodeFixRequiresFreshEvidence(t *testing.T) {
	def, err := LoadFile("../../examples/workflows/verified-code-fix.json")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := New(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	observe := func(tool, command string, ok bool, content, want string) {
		t.Helper()
		_, err := rt.ObserveTool(ToolObservation{Tool: tool, Args: map[string]any{"command": command},
			Result: map[string]any{"ok": ok, "content": content}})
		if err != nil || rt.CurrentAction != want || rt.CanFinish() != (want == "report") {
			t.Fatalf("%s %s %s: want %s, got %+v, %v", tool, command, content, want, rt.Summary(), err)
		}
	}
	const command = "bash scripts/test.sh"
	const green = `{"exitCode":0,"cancelled":false}`
	const red = `{"exitCode":1,"cancelled":false}`
	observe("bash", command, true, `{"jobId":"running"}`, "check")
	observe("bash", command, false, `{"exitCode":1,"cancelled":true}`, "check")
	observe("bash", command, false, `{"exitCode":1,"cancelled":false,"timedOut":true}`, "check")
	observe("bash", command, false, `{"exitCode":127,"cancelled":false}`, "check")
	observe("bash", command, true, green, "unreproduced")
	if rt.Status != "waiting_gate" {
		t.Fatalf("already green: %+v", rt.Summary())
	}
	if _, err := rt.Approve("retry-baseline", "owner"); err != nil {
		t.Fatal(err)
	}
	observe("bash", command, false, red, "repair")
	observe("bash", command, true, green, "repair")
	observe("apply_patch", "", false, `{"error":"conflict"}`, "repair")
	observe("edit_go", "", true, `{"preview":true,"mutatesWorkspace":true}`, "repair")
	if _, err := rt.ObserveTool(ToolObservation{Tool: "apply_patch", Result: map[string]any{"ok": true, "mutatesWorkspace": true}}); err != nil || rt.CurrentAction != "check" {
		t.Fatalf("successful edit did not unlock the retest: %+v, %v", rt.Summary(), err)
	}
	observe("bash", "echo test", true, green, "check")
	observe("bash", command, true, `{"jobId":"pending"}`, "check")
	observe("bash", command, false, green, "check")
	observe("bash", command, true, green, "report")
	if tools := rt.Summary().AllowedTools; tools == nil || *tools == nil || len(*tools) != 0 {
		t.Fatalf("report must deny all tools, got %+v", tools)
	}
}

func TestOnlyExecutedToolsCanSupplyOutcomeEvidence(t *testing.T) {
	def, err := Parse([]byte(`{"id":"red","actions":{"check":{"terminal":true,"allowedTools":["bash"],
		"outcomes":[{"when":{"ok":false},"set":{"failed":true}}],"completeWhen":{"fact":"failed"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	rt, err := New(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, obs := range []ToolObservation{
		{Tool: "bash", Result: map[string]any{"denied": true, "ok": false}},
		{Tool: "apply_patch", Result: map[string]any{"ok": false}},
		{Tool: "bash"},
	} {
		if _, err := rt.ObserveTool(obs); err != nil || rt.CanFinish() || rt.FactSources["failed"] != nil {
			t.Fatalf("refusal supplied failure evidence: %+v, %v", rt.Summary(), err)
		}
	}
	if _, err := rt.ObserveTool(ToolObservation{Tool: "bash", Result: map[string]any{"ok": false}}); err != nil || !rt.CanFinish() {
		t.Fatalf("real failure not observed: %+v, %v", rt.Summary(), err)
	}
}

func TestEffectiveAllowlistPreservesDenyAll(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action string
		base   []string
		want   []string
	}{
		{name: "unrestricted", action: "null"},
		{name: "base_deny_all", action: "null", base: []string{}, want: []string{}},
		{name: "action_deny_all", action: "[]", want: []string{}},
		{name: "base_only", action: "null", base: []string{"read_file"}, want: []string{"read_file"}},
		{name: "action_only", action: `["read_file"]`, want: []string{"read_file"}},
		{name: "disjoint", action: `["write_file"]`, base: []string{"read_file"}, want: []string{}},
		{name: "intersection", action: `["read_file","write_file"]`, base: []string{"read_file", "recall"}, want: []string{"read_file"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			def, err := Parse([]byte(`{"id":"allowlist","entry":"act","actions":{"act":{"terminal":true,"allowedTools":` + tc.action + `}}}`))
			if err != nil {
				t.Fatal(err)
			}
			rt, err := New(def, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := rt.EffectiveAllowlist(tc.base); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("permission set = %#v, want %#v (nil is unrestricted; empty denies all)", got, tc.want)
			}
		})
	}
}

func TestHumanGateWithFalseEqualsAndSnapshotRestore(t *testing.T) {
	raw := []byte(`{
      "id":"approval",
      "facts":{"ready":true},
      "actions":{"done":{"terminal":true,"completeWhen":{"fact":"ready","equals":true},
        "gates":[{"id":"deny","type":"human","fact":"approved","equals":false}]}}
    }`)
	def, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !def.Actions["done"].Gates[0].HasEquals {
		t.Fatal("equals presence lost")
	}
	rt, err := New(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Status != "waiting_gate" {
		t.Fatalf("status=%s", rt.Status)
	}
	if _, err := rt.Approve("deny", "tester"); err != nil {
		t.Fatal(err)
	}
	if !rt.CanFinish() {
		t.Fatalf("summary=%#v", rt.Summary())
	}

	snap := rt.Snapshot()
	restored, err := New(snap.Definition, &State{CurrentAction: snap.CurrentAction, Facts: snap.Facts, FactSources: snap.FactSources, History: snap.History, Status: snap.Status})
	if err != nil {
		t.Fatal(err)
	}
	if !restored.CanFinish() {
		t.Fatal("restored runtime lost completion state")
	}
}

// A human gate that does not state "equals" waits for true (the gate's fact set by an approval). It must
// still wait after Validate's clone, after a Snapshot is persisted as JSON and restored, and after the
// runtime is restored from that snapshot; only Approve opens it.
func TestHumanGateWithoutEqualsWaitsThroughCloneAndRestore(t *testing.T) {
	def, err := Parse([]byte(`{
      "id":"approval",
      "facts":{"ready":true},
      "actions":{"done":{"terminal":true,"completeWhen":{"fact":"ready","equals":true},
        "gates":[{"id":"apply","type":"human","fact":"approved"}]}}
    }`))
	if err != nil {
		t.Fatal(err)
	}
	if def.Actions["done"].Gates[0].HasEquals {
		t.Fatal("a gate without equals reads back as one that states it")
	}
	rt, err := New(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Status != "waiting_gate" || len(rt.WaitingHumanGates()) != 1 || rt.CanFinish() {
		t.Fatalf("fresh runtime does not wait at the gate: %#v", rt.Summary())
	}

	stored, err := json.Marshal(rt.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	var snap Snapshot
	if err := json.Unmarshal(stored, &snap); err != nil {
		t.Fatal(err)
	}
	restored, err := New(snap.Definition, &State{CurrentAction: snap.CurrentAction, Facts: snap.Facts, FactSources: snap.FactSources, History: snap.History, Status: snap.Status})
	if err != nil {
		t.Fatal(err)
	}
	if restored.Status != "waiting_gate" || len(restored.WaitingHumanGates()) != 1 {
		t.Fatalf("restored runtime does not wait at the gate: %#v (stored %s)", restored.Summary(), stored)
	}
	if _, err := restored.Approve("apply", "tester"); err != nil {
		t.Fatal(err)
	}
	if approved, _ := getPath(restored.Facts, "approved"); approved != true || !restored.CanFinish() {
		t.Fatalf("approved=%v summary=%#v", approved, restored.Summary())
	}
}

func TestHumanGateRequiresItsOwnApproval(t *testing.T) {
	def, err := Parse([]byte(`{"id":"review","facts":{"ok":true},"entry":"a","actions":{
		"a":{"gates":[{"id":"ship","type":"human","fact":"ok"}],"routes":[{"to":"b"}]},
		"b":{"gates":[{"id":"ship","type":"human","fact":"ok"}],"routes":[{"to":"c"}]},
		"c":{"gates":[{"id":"review","type":"human","fact":"other"}],"routes":[{"to":"b"}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	rt, err := New(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"a", "b", "c", "b"} {
		waiting := rt.WaitingHumanGates()
		if rt.CurrentAction != want || rt.Status != "waiting_gate" || len(waiting) != 1 {
			t.Fatalf("seed or previous visit opened %s: %+v", want, rt.Summary())
		}
		if _, err := rt.Approve(waiting[0].ID, "owner"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHumanGateNullAndOverlappingFactWrites(t *testing.T) {
	def, err := Parse([]byte(`{"id":"review","actions":{"a":{"terminal":true,
		"completeWhen":{"fact":"ready"},"gates":[{"id":"ship","type":"human","fact":"sign.off","equals":null}],
		"outcomes":[{"when":{"tool":"read_file"},"set":{"ready":true,"sign":{"off":null}}}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	rt, err := New(def, nil)
	if err != nil || len(rt.PendingGates()) != 1 {
		t.Fatalf("missing fact matched null: %+v %v", rt, err)
	}
	if _, err := rt.Approve("ship", "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.ObserveTool(ToolObservation{Tool: "read_file", Result: map[string]any{"ok": true}}); err != nil || rt.Status != "waiting_gate" || rt.CanFinish() {
		t.Fatalf("replacement kept the old authority: %+v, %v", rt.Summary(), err)
	}
	if _, err := rt.Approve("ship", "owner"); err != nil || !rt.CanFinish() {
		t.Fatalf("explicit null approval did not open gate: %+v, %v", rt.Summary(), err)
	}
}

func TestAmbiguousGateApprovalRejected(t *testing.T) {
	for _, gates := range []string{
		`{"id":"x","type":"human"},{"id":"x","type":"human","fact":"other"}`,
		`{"id":"x","type":"human"},{"id":"y","type":"human","fact":"gates.x"}`,
		`{"id":"x","type":"human"},{"id":"y","type":"human","fact":"gates"}`,
	} {
		if _, err := Parse([]byte(`{"id":"approval","actions":{"done":{"terminal":true,"gates":[` + gates + `]}}}`)); err == nil {
			t.Fatalf("accepted overlapping gate identities: %s", gates)
		}
	}
}

func TestWorkflowRejectsAmbiguousEvidence(t *testing.T) {
	for _, action := range []string{
		`"completeWhen":{"fact":"score","exists":true,"gte":90}`,
		`"completeWhen":{"all":[true],"fact":"approved"}`,
		`"completeWhen":{"any":[null]}`,
		`"completeWhen":{"all":[]}`,
		`"completeWhen":{"not":{"fact":"id","matches":"["}}`,
		`"completeWhen":{"fact":"id","in":"x"}`,
		`"completeWhen":{"fact":"id","exists":"false"}`,
		`"completeWhen":{"fact":"score","gte":"unknown"}`,
		`"completeWhen":{"fact":null}`,
		`"completeWhen":{"result":"exitCode","exists":false}`,
		`"gates":[{"condition":{"not":{"ok":false}}}]`,
		`"routes":[{"to":"a","when":{"arg":"command","exists":false}}]`,
		`"requires":{"not":{"tool":"bash"}}`,
		`"outcomes":[{"when":{"ok":"false"},"set":{"ok":true}}]`,
		`"outcomes":[{"when":{"tool":["bash",null]},"set":{"ok":true}}]`,
		`"outcomes":[{"when":{"tool":"bash","equals":true},"set":{"ok":true}}]`,
		`"outcomes":[{"set":{"tests":{},"tests.unit.pass":true}}]`,
	} {
		if _, err := Parse([]byte(`{"id":"evidence","actions":{"a":{"terminal":true,` + action + `}}}`)); err == nil {
			t.Errorf("accepted ambiguous workflow: %s", action)
		}
	}
}

func TestWorkflowEvidenceReachability(t *testing.T) {
	for _, tc := range []struct {
		name, action string
		blocked      bool
	}{
		{"unrelated write", `"terminal":true,"completeWhen":{"fact":"tests.pass"},
			"outcomes":[{"set":{"tests.read":true}},{"when":{"tool":"bash"},"set":{"tests.pass":true}}]`, true},
		{"wrong score", `"terminal":true,"completeWhen":{"all":[{"fact":"score","gte":90},{"fact":"score","lte":100}]},
			"outcomes":[{"set":{"score":89}}]`, true},
		{"condition gate", `"terminal":true,"gates":[{"id":"quality","condition":{"not":{"fact":"red"}}}],
			"outcomes":[{"set":{"red":true}}]`, true},
		{"circular prerequisite", `"terminal":true,"completeWhen":{"fact":"a"},
			"outcomes":[{"when":{"fact":"a"},"set":{"b":true}},{"when":{"fact":"b"},"set":{"a":true}}]`, true},
		{"blocked first match", `"outcomes":[{"set":{"seen":true}}],"routes":[{"to":"locked"},{"to":"done"}]`, true},
		{"no matching route", `"outcomes":[{"set":{"seen":true}}],"routes":[{"to":"done","when":{"fact":"ready"}}]`, true},
		{"route can change", `"outcomes":[{"set":{"red":false}}],"routes":[{"to":"locked","when":{"fact":"red"}},{"to":"done"}]`, false},
		{"explicit null", `"terminal":true,"outcomes":[{"set":{"value":null}}],"completeWhen":{"fact":"value","equals":null}`, false},
		{"parent write", `"terminal":true,"outcomes":[{"set":{"tests":{"pass":true}}}],"completeWhen":{"fact":"tests.pass"}`, false},
		{"child write", `"terminal":true,"outcomes":[{"set":{"tests.pass":true}}],"completeWhen":{"fact":"tests","exists":true}`, false},
		{"approval supplies route", `"completeWhen":{"fact":"ready"},"outcomes":[{"set":{"ready":true}}],
			"gates":[{"type":"human","fact":"sign"}],"routes":[{"to":"done","when":{"fact":"sign"}}]`, false},
		{"negated observation", `"terminal":true,"outcomes":[{"when":{"not":{"fact":"red","ok":true}},"set":{"failed":true}}],
			"completeWhen":{"any":[false,{"fact":"failed"}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			def, err := Parse([]byte(`{"id":"proof","entry":"check","facts":{"red":true},"actions":{"check":{` + tc.action + `},
				"locked":{"terminal":true,"requires":{"fact":"approved"}},"done":{"terminal":true}}}`))
			if err != nil {
				t.Fatal(err)
			}
			rt, err := New(def, nil)
			if err != nil {
				t.Fatal(err)
			}
			err = rt.CheckProgress(func(name string) bool { return name == "read_file" })
			if (err != nil) != tc.blocked || rt.CanFinish() || rt.CurrentAction != "check" {
				t.Fatalf("blocked=%t: %v, workflow=%+v", tc.blocked, err, rt.Summary())
			}
		})
	}
}

func TestWorkflowProgressAfterApproval(t *testing.T) {
	for _, tc := range []struct {
		name, write, status string
	}{
		{"unrelated", `"inspected":true`, "blocked"},
		{"sibling", `"approval.notes":true`, "blocked"},
		{"exact", `"approval.ship":true`, "waiting_gate"},
		{"parent", `"approval":{}`, "waiting_gate"},
		{"child", `"approval.ship.stale":true`, "waiting_gate"},
		{"requirement", `"passed":true`, "ready_to_finish"},
	} {
		for _, completion := range []string{"", `"completeWhen":true,`} {
			t.Run(tc.name+"/"+completion, func(t *testing.T) {
				def, err := Parse([]byte(`{"id":"review","entry":"check","actions":{
					"check":{` + completion + `"gates":[{"id":"ship","type":"human","fact":"approval.ship"}],
					"outcomes":[{"set":{` + tc.write + `}}],"routes":[{"to":"release"}]},
					"release":{"terminal":true,"requires":{"fact":"passed"}}}}`))
				if err != nil {
					t.Fatal(err)
				}
				rt, err := New(def, nil)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := rt.Approve("ship", "owner"); err != nil || rt.Status != "blocked" {
					t.Fatalf("approval should leave the requirement pending: %+v, %v", rt.Summary(), err)
				}
				err = rt.CheckProgress(func(string) bool { return true })
				if (err != nil) != (tc.status == "blocked") {
					t.Fatalf("preflight before %s: %v", tc.status, err)
				}
				if _, err := rt.ObserveTool(ToolObservation{Tool: "read_file"}); err != nil || rt.Status != tc.status {
					t.Fatalf("expected %s after observation: %+v, %v", tc.status, rt.Summary(), err)
				}
			})
		}
	}
}

func TestWorkflowReverseEvidenceChain(t *testing.T) {
	const stages = 8
	for _, goal := range []int{stages, stages + 1} {
		a := &Action{Terminal: true, CompleteWhen: map[string]any{"fact": "passed"}}
		a.Outcomes = append(a.Outcomes, Outcome{When: map[string]any{"all": []any{
			map[string]any{"not": map[string]any{"fact": "stage", "equals": 0}},
			map[string]any{"any": []any{false, map[string]any{"fact": "stage", "equals": goal}}},
		}}, Set: map[string]any{"passed": true}})
		for i := stages - 1; i >= 0; i-- {
			a.Outcomes = append(a.Outcomes, Outcome{When: map[string]any{"fact": "stage", "equals": i}, Set: map[string]any{"stage": i + 1}})
		}
		rt, err := New(&Definition{ID: "reverse", Facts: map[string]any{"stage": 0}, Actions: map[string]*Action{"check": a}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		for step := range stages + 1 {
			err := rt.CheckProgress(func(string) bool { return true })
			if (err == nil) != (goal == stages) {
				t.Fatalf("goal %d, step %d: unexpected preflight result %v", goal, step, err)
			}
			if _, err := rt.ObserveTool(ToolObservation{Tool: "read_file"}); err != nil {
				t.Fatal(err)
			}
		}
		if rt.CanFinish() != (goal == stages) {
			t.Fatalf("goal %d: unexpected execution result %+v", goal, rt.Summary())
		}
	}
}

func TestWorkflowCanAcquireEvidenceAcrossCalls(t *testing.T) {
	def, err := Parse([]byte(`{"id":"chain","entry":"check","actions":{
		"check":{"outcomes":[
			{"when":{"all":[{"tool":"shell","ok":true},{"fact":"seen"}]},"set":{"tests.pass":true}},
			{"when":{"tool":"read_file"},"set":{"seen":true}}],
			"routes":[{"to":"done","when":{"fact":"tests.pass"}}]},
		"done":{"terminal":true,"requires":{"fact":"seen"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	rt, err := New(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"read_file", "bash"} {
		if err := rt.CheckProgress(func(string) bool { return true }); err != nil || rt.CanFinish() || rt.Facts["tests"] != nil {
			t.Fatalf("before %s: %v, %+v", tool, err, rt.Summary())
		}
		if _, err := rt.ObserveTool(ToolObservation{Tool: tool, Result: map[string]any{"ok": true}}); err != nil {
			t.Fatal(err)
		}
	}
	if !rt.CanFinish() || rt.CurrentAction != "done" {
		t.Fatalf("missing execution evidence: %+v", rt.Summary())
	}
}

func TestWorkflowRequiresAllMeasurementBounds(t *testing.T) {
	def, err := Parse([]byte(`{"id":"quality","actions":{"verify":{"terminal":true,
		"outcomes":[{"when":{"all":[{"tool":"bash","ok":true},{"result":"score","gte":90},{"result":"score","lte":100}]},
		"set":{"tests.passed":true,"tests.measured":true}}],
		"completeWhen":{"all":[{"fact":"tests.measured"},{"fact":"tests.passed"}]}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	rt, err := New(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, score := range []int{89, 101, 90} {
		_, err := rt.ObserveTool(ToolObservation{Tool: "bash", Result: map[string]any{"ok": true, "content": map[string]any{"score": score}}})
		if err != nil || rt.CanFinish() != (score == 90) {
			t.Fatalf("score %d: %+v, %v", score, rt.Summary(), err)
		}
	}
}

func TestUnsafePathRejected(t *testing.T) {
	_, err := Parse([]byte(`{"id":"unsafe","actions":{"a":{"terminal":true,"completeWhen":{"fact":"__proto__.x","exists":true}}}}`))
	if err == nil || !strings.Contains(err.Error(), "unsafe path") {
		t.Fatalf("err=%v", err)
	}
}

func TestAutomaticCycleFailsClosed(t *testing.T) {
	def, err := Parse([]byte(`{"id":"cycle","actions":{"a":{"routes":[{"to":"b"}]},"b":{"routes":[{"to":"a"}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = New(def, nil)
	if err == nil || !strings.Contains(err.Error(), "transition limit") {
		t.Fatalf("err=%v", err)
	}
}

func TestMissingEvidenceDoesNotMatchAComparison(t *testing.T) {
	ctx := EvalContext{ResultData: map[string]any{"exitCode": nil}, Result: map[string]any{"exitCode": 1, "permission": "exec"}}
	for _, tc := range []struct {
		condition string
		want      bool
	}{
		{`{"result":"exitCode","notEquals":0}`, false},
		{`{"result":"exitCode","equals":null}`, true},
		{`{"result":"exitCode","equals":{}}`, false},
		{`{"result":"permission","equals":"exec"}`, true},
		{`{"result":"missing","notEquals":0}`, false},
		{`{"arg":"missing","matches":".*"}`, false},
		{`{"fact":"missing","equals":null}`, false},
		{`{"fact":"missing","exists":false}`, true},
	} {
		var cond any
		if err := json.Unmarshal([]byte(tc.condition), &cond); err != nil {
			t.Fatal(err)
		}
		if got, err := Evaluate(cond, ctx); err != nil || got != tc.want {
			t.Fatalf("%s => %v, %v; want %v", tc.condition, got, err, tc.want)
		}
	}
}

func TestConditionComparators(t *testing.T) {
	ctx := EvalContext{Facts: map[string]any{"n": 5.0, "tags": []any{"a", "b"}}}
	cases := []string{
		`{"fact":"n","gte":5}`,
		`{"fact":"tags","contains":"b"}`,
		`{"fact":"n","in":[4,5,6]}`,
		`{"fact":"n","notEquals":4}`,
	}
	for _, raw := range cases {
		var cond any
		if err := json.Unmarshal([]byte(raw), &cond); err != nil {
			t.Fatal(err)
		}
		ok, err := Evaluate(cond, ctx)
		if err != nil || !ok {
			t.Fatalf("%s => %v %v", raw, ok, err)
		}
	}
}
