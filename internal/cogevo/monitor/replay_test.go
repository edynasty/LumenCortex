package monitor

import (
	"testing"
	"time"
)

func bashFail(cmd, stderr string) Call {
	return Call{Tool: "bash", Args: "command: " + cmd, Outcome: Failed, Mutating: true, Result: `{"exitCode":1,"stderr":"` + stderr + `"}`}
}

func bashOK(cmd string) Call {
	return Call{Tool: "bash", Args: "command: " + cmd, Outcome: OK, Mutating: true, Result: `{"exitCode":0}`}
}

func read(path string) Call {
	return Call{Tool: "read_file", Args: "path: " + path, Outcome: OK, Result: "x"}
}

// What follows a ladder event decides whether the notice was a false alarm: an unchanged retry that
// succeeds is one; a success after an edit is not (EXP-003 §5.2).
func TestReplayClassifiesWhatFollowsEachEvent(t *testing.T) {
	refused := "curl: (7) Failed to connect to localhost port 8080: Connection refused"
	cases := []struct {
		name  string
		calls []Call
		want  []Next // for the level-2 event, then the level-3 event when there is one
	}{
		{"polling succeeds unchanged", []Call{
			bashFail("curl localhost:8080", refused),
			read("server.log"),
			bashFail("curl localhost:8080", refused),
			read("server.log"),
			bashOK("curl localhost:8080"),
		}, []Next{NextSuccessUnchanged}},
		{"success after an edit", []Call{
			bashFail("go test ./x", "undefined: Foo"),
			bashFail("go test ./x", "undefined: Foo"),
			{Tool: "edit", Args: "path: x.go", Outcome: OK, Mutating: true},
			bashOK("go test ./x"),
		}, []Next{NextSuccessAfterChange}},
		{"loop to the end", []Call{
			bashFail("make", "fatal: missing target"),
			bashFail("make", "fatal: missing target"),
			bashFail("make", "fatal: missing target"),
			bashFail("make", "error 2"),
		}, []Next{NextSameFailure, NextOtherFailure}},
		{"agent gives up the action", []Call{
			bashFail("make", "fatal: missing target"),
			bashFail("make", "fatal: missing target"),
			bashOK("make all"),
		}, []Next{NextNone}},
		{"next occurrence without outcome", []Call{
			bashFail("make", "fatal: missing target"),
			bashFail("make", "fatal: missing target"),
			{Tool: "bash", Args: "command: make", Outcome: Unknown, Mutating: true},
		}, []Next{NextUnknown}},
	}
	for _, c := range cases {
		r := Replay(c.calls, Mode{})
		if len(r.Events) != len(c.want) {
			t.Fatalf("%s: events %+v", c.name, r.Events)
		}
		for i, e := range r.Events {
			if e.Next != c.want[i] {
				t.Errorf("%s: event %d next = %s, want %s", c.name, i, e.Next, c.want[i])
			}
		}
	}
}

func TestReplayCountsRepeatsPairsAndLoopTime(t *testing.T) {
	t0 := time.Unix(1000, 0)
	at := func(c Call, sec int) Call { c.At = t0.Add(time.Duration(sec) * time.Second); return c }
	calls := []Call{
		at(bashFail("make", "fatal: missing target"), 0),
		at(bashFail("pytest", "AssertionError: 1 != 2"), 10),
		at(bashFail("make", "fatal: missing target"), 20),
		at(bashFail("make", "fatal: missing target"), 30),
		at(bashFail("pytest", "AssertionError: 1 != 2"), 40),
		at(bashFail("pytest", "AssertionError: 1 != 2"), 50),
		at(read("a"), 100),
	}
	r := Replay(calls, Mode{})
	if r.Calls != 7 || r.Failed != 6 || r.MaxN != 3 {
		t.Fatalf("counts %+v", r)
	}
	if len(r.Alerts) != 4 || r.Alerts[0] != 2 || r.Alerts[3] != 5 {
		t.Fatalf("alerts %v", r.Alerts)
	}
	if len(r.Events) != 4 {
		t.Fatalf("events %+v", r.Events)
	}
	if r.Events[0].Prev != 0 || r.Events[1].Prev != 2 || r.Events[2].Prev != 1 {
		t.Fatalf("prev %+v", r.Events)
	}
	want := [][2]int{{0, 2}, {2, 3}, {1, 4}, {4, 5}}
	for i, p := range want {
		if r.Pairs[i] != p {
			t.Fatalf("pairs %v", r.Pairs)
		}
	}
	// make loops over [0s, 30s] and pytest over [10s, 50s]: their union is 50 s of a 100 s call span.
	if r.LoopTime != 50*time.Second || r.CallSpan != 100*time.Second {
		t.Fatalf("loop time %v of %v", r.LoopTime, r.CallSpan)
	}
	if r.RepeatBytes == 0 || r.RepeatBytes >= r.AllBytes {
		t.Fatalf("bytes %d of %d", r.RepeatBytes, r.AllBytes)
	}
}

// Under raw arguments a volatile id splits one action; under the design it does not.
func TestReplayArmsDifferOnlyWhereTheyShould(t *testing.T) {
	calls := []Call{
		bashFail("rm /tmp/tmpab12cd/x", "rm: cannot remove: Permission denied"),
		bashFail("rm /tmp/tmpzz98yy/x", "rm: cannot remove: Permission denied"),
	}
	if n := len(Replay(calls, Mode{}).Events); n != 1 {
		t.Fatalf("design events = %d", n)
	}
	if n := len(Replay(calls, Mode{RawArgs: true}).Events); n != 0 {
		t.Fatalf("raw-args events = %d", n)
	}
	if got := Replay(calls, Mode{}).Events[0].Next; got != NextNone {
		t.Fatalf("next = %s", got)
	}
}
