package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
)

var (
	islandStart = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	notchScreen = islandScreen{ID: 1, W: 1800, H: 1169, Safe: 38, Left: 790, Right: 790}
	plainScreen = islandScreen{ID: 2, X: 1800, W: 1920, H: 1080}
)

func testIslandConfig() IslandConfig {
	return IslandConfig{
		Enabled: true, Display: "front",
		Labels: IslandLabels{
			Running: "running", Waiting: "needs you", Needs: "needs approval", Done: "done", Failed: "failed", Stopped: "stopped",
			Writing: "writing", Approve: "Approve", Approving: "Approving", View: "View", ApproveFailed: "approve failed", ContinueFailed: "not continued",
			NoProject: "no project", RunningCount: "{n} running", WaitingCount: "{n} waiting", EndedCount: "{n} ended", More: "{n} more",
			Now: "now", Minutes: "{n} min", Hours: "{n} h",
			Idle: "No active sessions", Empty: "No sessions yet", EmptyHint: "Start a chat", NewChat: "New chat", OpenApp: "Open LumenCortex",
			UpdateBadge: "Update available", UpdateTitle: "LumenCortex {version} is ready", UpdateHint: "Install and restart",
		},
		Verbs:  map[string]string{"edit_file": "Edit", "": "Call"},
		Causes: map[string]string{"provider:auth": "key refused"},
	}
}

// islandClock plays a sequence: every step advances the state the way island.update does.
type islandClock struct {
	t   *testing.T
	s   islandState
	p   backend.ProjectState
	now time.Time
}

func playIsland(t *testing.T) *islandClock {
	c := &islandClock{t: t, s: newIslandState(), now: islandStart, p: backend.ProjectState{Path: "/w/shop", Doing: map[string]backend.RunStep{}, Gates: map[string]backend.PendingGate{}}}
	c.s.config, c.s.noProject = testIslandConfig(), "/none"
	c.s.listed = 1
	c.s.desk = islandDesk{Screens: []islandScreen{notchScreen}}
	c.read()
	c.s.appFront = false
	return c
}

func (c *islandClock) read() {
	state := c.p
	state.State.Sessions, state.State.ActiveRuns, state.Unseen = slices.Clone(c.p.State.Sessions), slices.Clone(c.p.State.ActiveRuns), slices.Clone(c.p.Unseen)
	state.Gates, state.Doing = map[string]backend.PendingGate{}, map[string]backend.RunStep{}
	for id, gate := range c.p.Gates {
		state.Gates[id] = gate
	}
	for id, step := range c.p.Doing {
		state.Doing[id] = step
	}
	c.s.project(state, c.now)
	c.s.advance(c.now)
}

func (c *islandClock) row(id, status string) *backend.Session {
	i := slices.IndexFunc(c.p.State.Sessions, func(s backend.Session) bool { return s.ID == id })
	if i < 0 {
		c.p.State.Sessions = append(c.p.State.Sessions, backend.Session{ID: id, Title: "thread " + id})
		i = len(c.p.State.Sessions) - 1
	}
	row := &c.p.State.Sessions[i]
	row.Status, row.UpdatedAt = status, c.now
	return row
}

func (c *islandClock) settle(id string) {
	c.p.State.ActiveRuns = slices.DeleteFunc(c.p.State.ActiveRuns, func(run backend.ActiveRun) bool { return run.SessionID == id })
	c.p.Unseen = slices.DeleteFunc(c.p.Unseen, func(u string) bool { return u == id })
	delete(c.p.Gates, id)
}

func (c *islandClock) runs(id string) {
	c.settle(id)
	c.row(id, "running")
	c.p.State.ActiveRuns = append(c.p.State.ActiveRuns, backend.ActiveRun{SessionID: id, RunID: "run-" + id + c.now.String()})
}

func (c *islandClock) ends(id, status string) *backend.Session {
	c.settle(id)
	c.p.Unseen = append(c.p.Unseen, id)
	return c.row(id, status)
}

func (c *islandClock) waits(id string) {
	c.ends(id, "waiting_gate")
	c.p.Gates[id] = backend.PendingGate{ID: "gate-" + id, Title: "Approve " + id}
}

// pass lets time go by, waking only when next asks to, and counts the wakes.
func (c *islandClock) pass(d time.Duration) int {
	c.t.Helper()
	end, wakes := c.now.Add(d), 0
	for {
		next := c.s.next(c.now)
		if next.IsZero() || next.After(end) {
			c.now = end
			return wakes
		}
		if !next.After(c.now) {
			c.t.Fatalf("next asks for %v, which is not after %v", next, c.now)
		}
		c.now = next
		c.s.advance(c.now)
		c.s.look(c.now)
		if wakes++; wakes > 5000 {
			c.t.Fatal("the island never rests")
		}
	}
}

func (c *islandClock) view() islandView { return c.s.view(c.now) }

func (c *islandClock) mode(want string) islandView {
	c.t.Helper()
	view := c.view()
	if view.Mode != want {
		c.t.Fatalf("mode %q, want %q: %+v", view.Mode, want, view)
	}
	return view
}

func (c *islandClock) hover() {
	c.s.enter(c.now)
	c.pass(islandDwell)
}

func (c *islandClock) unhover() {
	c.s.leave(c.now)
	c.pass(islandLinger)
}

func sessions(rows []islandRow) string {
	var ids []string
	for _, row := range rows {
		ids = append(ids, row.Session)
	}
	return strings.Join(ids, " ")
}

func TestIslandIsThereOnlyForWorkBehindAnotherApp(t *testing.T) {
	c := playIsland(t)
	c.mode("")
	c.runs("a")
	c.read()
	c.mode("compact")
	for name, set := range map[string]func(bool){
		"in front": func(on bool) { c.s.appFront = on },
		"asleep":   func(on bool) { c.s.asleep = on },
		"off":      func(on bool) { c.s.config.Enabled = !on },
	} {
		set(true)
		c.s.advance(c.now)
		if view := c.view(); view.Mode != "" || !c.s.next(c.now).IsZero() {
			t.Fatalf("%s: %+v, next %v", name, view, c.s.next(c.now))
		}
		set(false)
		c.s.advance(c.now)
		c.mode("compact")
	}
	// A project that cannot be read says nothing, and no run of it ended.
	c.s.project(backend.ProjectState{Path: "/w/shop", Error: "gone"}, c.now)
	c.s.advance(c.now)
	c.mode("")
	c.read()
	c.mode("compact")
	c.s.drop("/w/shop")
	c.s.advance(c.now)
	c.mode("")
}

func TestIslandCompactSaysTheNewestRunAndWhatWaits(t *testing.T) {
	c := playIsland(t)
	c.runs("a")
	c.read()
	if got := *c.view().Compact; got != (islandCompact{Mark: markRunning, Text: "writing"}) {
		t.Fatalf("%+v", got)
	}
	if n := c.pass(3 * time.Minute); n != 3 {
		t.Fatalf("%d wakes in three quiet minutes, want one a minute", n)
	}
	if got := c.view().Compact.Text; got != "3 min" {
		t.Fatalf("a run that writes for three minutes: %q", got)
	}
	c.runs("b")
	c.p.Doing["b"] = backend.RunStep{Tool: "edit_file", Target: "a.go"}
	c.read()
	if got := *c.view().Compact; got != (islandCompact{Mark: markRunning, Count: "2", Text: "Edit"}) {
		t.Fatalf("%+v", got)
	}
	c.waits("a")
	c.read()
	c.pass(islandGather + islandTroubleNotice)
	if got := *c.view().Compact; got != (islandCompact{Mark: markRunning, Alert: "1"}) {
		t.Fatalf("%+v", got)
	}
	c.settle("b")
	c.row("b", "completed")
	c.read()
	if got := *c.view().Compact; got != (islandCompact{Mark: markWaiting, Text: "needs you"}) {
		t.Fatalf("%+v", got)
	}
}

// What was there before the window listed the project is no news.
func TestIslandDoesNotAnnounceWhatItFinds(t *testing.T) {
	c := playIsland(t)
	c.s.drop("/w/shop")
	c.waits("a")
	c.ends("b", "completed")
	c.read()
	c.pass(islandGather)
	c.mode("compact")
	// Nor is a run the user stopped.
	c.runs("b")
	c.read()
	c.ends("b", "interrupted").Cause = &backend.SessionCause{Kind: "cancelled"}
	c.read()
	c.pass(islandGather)
	c.mode("compact")
}

func TestIslandGathersWhatEndsTogether(t *testing.T) {
	c := playIsland(t)
	for _, id := range []string{"a", "b", "c"} {
		c.runs(id)
	}
	c.read()
	final := "## Done\n\nAll 18 cases pass."
	c.ends("a", "completed").Final = &final
	c.read()
	c.mode("compact")
	c.pass(100 * time.Millisecond)
	c.ends("b", "failed").Cause = &backend.SessionCause{Kind: "provider:auth"}
	c.read()
	c.pass(150 * time.Millisecond)
	if row := c.mode("notice").Notice; row.Session != "b" || row.Word != "failed +1" || row.Line != "key refused" {
		t.Fatalf("the failure comes first: %+v", row)
	}
	// A third one joins the notice; the first line of its answer is text, not Markdown.
	c.pass(5 * time.Second)
	c.s.project(backend.ProjectState{Path: "/w/shop", State: c.p.State, Unseen: []string{"a"}}, c.now) // b was looked at
	c.s.advance(c.now)
	if row := c.mode("notice").Notice; row.Session != "a" || row.Word != "done" || row.Line != "Done" {
		t.Fatalf("what is left of the notice: %+v", row)
	}
	c.pass(time.Second)
	c.mode("compact")

	// A run that left no answer has nothing to add to the word above its title.
	c.settle("b")
	c.runs("a")
	c.read()
	c.ends("a", "completed").Final = nil
	c.read()
	c.pass(islandGather)
	if row := c.mode("notice").Notice; row.Word != "done" || row.Line != "" {
		t.Fatalf("the state is said twice: %+v", row)
	}
	c.pass(islandDoneNotice)
	c.mode("compact")

	// However much keeps happening, a notice ends.
	c.waits("c")
	c.read()
	c.pass(islandGather)
	from := c.now
	for i := 0; c.view().Mode == "notice"; i++ {
		c.waits(fmt.Sprintf("n%d", i))
		c.read()
		c.pass(time.Second)
		if c.now.Sub(from) > islandNoticeCap {
			t.Fatal("the notice never ends")
		}
	}
}

func TestIslandOpensAfterADwellAndStaysWhileUsed(t *testing.T) {
	c := playIsland(t)
	c.runs("a")
	c.read()
	c.s.enter(c.now)
	c.pass(islandDwell - time.Millisecond)
	c.s.leave(c.now)
	c.pass(time.Second)
	c.mode("compact") // the pointer only passed
	c.hover()
	c.mode("open")
	c.s.leave(c.now)
	c.pass(islandLinger / 2)
	c.s.enter(c.now)
	c.pass(time.Hour)
	c.mode("open")
	c.unhover()
	c.mode("compact")

	// A click opens at once what the notice names; one meant for the notice does not hit the rows it became.
	c.waits("b")
	c.read()
	c.pass(islandGather)
	if key, ok := c.s.click(c.now); !ok || key.session != "b" {
		t.Fatalf("a click on the notice opens %+v, %v", key, ok)
	}
	c.hover()
	c.mode("open")
	if c.s.approve(islandKey{"/w/shop", "b"}, "gate-b", c.now) {
		t.Fatal("a click aimed at the notice approved")
	}
	c.pass(islandHold)
	if !c.s.approve(islandKey{"/w/shop", "b"}, "gate-b", c.now) {
		t.Fatal("the approval was not taken")
	}
	// Opened without a pointer, by assistive technology, it closes by itself.
	c.unhover()
	c.s.click(c.now)
	c.s.advance(c.now)
	c.mode("open")
	c.pass(islandNoticeCap)
	c.mode("compact")
}

func TestIslandRows(t *testing.T) {
	c := playIsland(t)
	c.waits("old")
	c.pass(time.Minute)
	c.waits("new")
	c.ends("done", "completed")
	c.runs("run")
	c.p.Doing["run"] = backend.RunStep{Tool: "mcp__crm__sync"}
	c.runs("kid")
	c.row("kid", "running").ParentSessionID = "run"
	c.read()
	c.hover()
	c.pass(65 * time.Second)
	open := c.mode("open").Open
	if got := sessions(open.Rows); got != "old new run done" {
		t.Fatalf("rows %q", got)
	}
	if open.Left != "1 running" || open.Right != "2 waiting" || open.More != "" {
		t.Fatalf("header %+v", open)
	}
	if row := open.Rows[2]; row.Line != "Call mcp__crm__sync" || row.Time != "1:05" || row.Project != "shop" || row.Gate != "" || row.View != "" {
		t.Fatalf("the running row: %+v", row)
	}
	if row := open.Rows[0]; row.Gate != "gate-old" || row.Approve != "Approve" || row.View != "View" || row.Line != "Approve old" || row.Time != "2 min" {
		t.Fatalf("the waiting row: %+v", row)
	}

	// While it is open no row moves under the pointer; opened again they are in order.
	c.settle("old")
	c.runs("old")
	for i := range 4 {
		c.waits(fmt.Sprintf("w%d", i))
	}
	c.read()
	open = c.mode("open").Open
	if got := sessions(open.Rows); !strings.HasPrefix(got, "old new run done ") || len(open.Rows) != maxIslandRows || open.More != "2 more" {
		t.Fatalf("rows moved: %q, %q", got, open.More)
	}
	c.unhover()
	c.hover()
	if got := sessions(c.mode("open").Open.Rows); !strings.HasPrefix(got, "new w") {
		t.Fatalf("rows %q", got)
	}
}

func TestIslandForgets(t *testing.T) {
	c := playIsland(t)
	c.waits("wait")
	c.ends("done", "completed")
	c.read()
	c.pass(islandEndedFor)
	if rows := c.s.threads(c.now); len(rows) != 1 || rows[0].session != "wait" {
		t.Fatalf("after %v: %+v", islandEndedFor, rows)
	}
	c.pass(islandWaitingFor)
	c.mode("")
	if next := c.s.next(c.now); !next.IsZero() {
		t.Fatalf("an empty island wakes at %v", next)
	}
	// A thread that was looked at leaves at once.
	c.ends("again", "completed")
	c.read()
	c.mode("compact")
	c.settle("again")
	c.read()
	c.mode("")
}

func TestIslandShowsHowAnApprovalEnded(t *testing.T) {
	key := islandKey{"/w/shop", "a"}
	approval := func(t *testing.T) *islandClock {
		c := playIsland(t)
		c.waits("a")
		c.read()
		c.hover()
		if !c.s.approve(key, "gate-a", c.now) || c.s.approve(key, "gate-a", c.now) {
			t.Fatal("an approval is sent once")
		}
		return c
	}
	t.Run("another gate waits", func(t *testing.T) {
		c := approval(t)
		c.s.approved(key, "gate-a", backend.GateApproval{}, nil, c.now)
		c.p.Gates["a"] = backend.PendingGate{ID: "next", Title: "Second"}
		c.read()
		if row := c.view().Open.Rows[0]; row.Gate != "next" || row.Busy || row.Line != "Second" {
			t.Fatalf("%+v", row)
		}
	})
	t.Run("the run goes on", func(t *testing.T) {
		c := approval(t)
		c.runs("a")
		c.read()
		if row := c.view().Open.Rows[0]; row.Mark != markRunning || row.Busy {
			t.Fatalf("%+v", row)
		}
	})
	t.Run("the run does not start", func(t *testing.T) {
		c := approval(t)
		c.unhover()
		delete(c.p.Gates, "a") // the approval stands, the thread is still where it stopped
		c.p.Unseen = nil
		c.read()
		c.s.approved(key, "gate-a", backend.GateApproval{StartError: "no key"}, nil, c.now)
		c.pass(islandGather)
		if row := c.mode("notice").Notice; row.Line != "not continued" || row.Detail != "no key" || !row.Bad || row.Gate != "" {
			t.Fatalf("%+v", row)
		}
	})
}

func TestIslandIdleDwellPinsDisplayUntilLeave(t *testing.T) {
	c := playIsland(t)
	c.s.desk = islandDesk{Screens: []islandScreen{notchScreen, plainScreen}, Front: 1, Pointer: 1}
	c.read()
	c.mode("")
	c.s.enter(c.now)
	c.pass(islandDwell / 2)
	c.s.desk.Front = 2
	c.s.advance(c.now)
	if got := c.mode("").Place.Screen; got != 1 {
		t.Fatalf("changed display during idle dwell: %d", got)
	}
	c.pass(islandDwell / 2)
	if v := c.mode("open"); v.Place.Screen != 1 || v.Open.Idle != "No sessions yet" {
		t.Fatalf("idle display %d, summary %q", v.Place.Screen, v.Open.Idle)
	}
	c.unhover()
	if c.mode("").Place != nil {
		t.Fatal("left a hover target on the unnotched display")
	}
	c.s.desk.Front = 1
	c.s.advance(c.now)
	// Losing the idle zone before the deadline must cancel the pending open.
	c.s.enter(c.now)
	c.pass(islandDwell / 2)
	c.s.leave(c.now)
	c.s.desk.Front = 1
	c.s.advance(c.now)
	c.pass(islandDwell)
	if got := c.mode("").Place.Screen; got != 1 {
		t.Fatalf("cancelled hover kept display %d", got)
	}
}

func TestIslandEmptyListAndIdleHistory(t *testing.T) {
	c := playIsland(t)
	c.s.drop(c.p.Path)
	c.s.advance(c.now)
	if c.view().Place != nil {
		t.Fatal("missing project snapshot advertised an empty inbox")
	}
	c.s.listed = 0
	c.s.advance(c.now)
	if c.mode("").Place == nil {
		t.Fatal("the first conversation has no hover target")
	}
	c.hover()
	if o := c.mode("open").Open; o.Idle != "No sessions yet" || o.Hint != "Start a chat" || o.NewChat != "New chat" || o.OpenApp != "Open LumenCortex" {
		t.Fatalf("empty panel: %+v", o)
	}
	c.s.listed = 1
	c.row("history", "completed")
	c.read()
	if o := c.mode("open").Open; o.Idle != "No active sessions" || len(o.Rows) != 0 {
		t.Fatalf("idle with history: %+v", o)
	}
	c.s.project(backend.ProjectState{Path: c.p.Path, Error: "offline"}, c.now)
	c.s.advance(c.now)
	if c.view().Place != nil {
		t.Fatal("lost access while open but still advertising idle")
	}
}

func TestIslandUpdateNeverObscuresAThread(t *testing.T) {
	c := playIsland(t)
	c.s.readyVersion = "1.2.3"
	c.runs("a")
	c.read()
	c.mode("compact")
	c.hover()
	if v := c.mode("open"); v.Update == nil || v.Update.Title != "LumenCortex 1.2.3 is ready" || sessions(v.Open.Rows) != "a" {
		t.Fatalf("update replaced active thread: %+v", v)
	}
	c.unhover()
	c.settle("a")
	c.read()
	c.mode("") // already shown beside thread; do not announce twice

	c = playIsland(t)
	c.s.readyVersion = "1.2.4"
	c.read()
	c.mode("update")
	if wakes := c.pass(time.Minute); wakes != 1 {
		t.Fatalf("announcement re-armed %d times", wakes)
	}
	c.mode("")
	c.hover()
	if v := c.mode("open"); v.Update == nil || v.Open.Idle != "" {
		t.Fatal("a verified update should remain accessible on hover")
	}
}

func TestIslandDisplay(t *testing.T) {
	c := playIsland(t)
	c.s.desk = islandDesk{Screens: []islandScreen{plainScreen, notchScreen}, Front: 2, Pointer: 1}
	c.runs("a")
	c.read()
	if c.mode("").Place != nil || c.pass(islandFollow) != 1 {
		t.Fatal("follow the front window without drawing on its unnotched display")
	}
	c.s.config.Display = "main"
	c.s.advance(c.now)
	if c.mode("").Place != nil || !c.s.next(c.now).IsZero() {
		t.Fatal("main display has no notch; do not redirect or poll")
	}
	c.s.config.Display = "pointer"
	c.s.advance(c.now)
	if c.mode("compact").Place.Screen != 1 {
		t.Fatal("not following pointer to the notch")
	}
	c.hover()
	c.s.desk.Pointer = 2
	c.s.advance(c.now)
	if c.mode("open").Place.Screen != 1 {
		t.Fatal("an open island jumped displays")
	}
	c.s.desk.Screens = []islandScreen{plainScreen}
	c.s.advance(c.now)
	if c.mode("").Place != nil || c.s.inside || c.s.open || !c.s.next(c.now).IsZero() {
		t.Fatal("unplugging the notched display left a panel, stale pointer or timer")
	}
	c.s.readyVersion = "1.2.3"
	c.settle("a")
	c.read()
	if c.mode("").Place != nil || c.s.announced {
		t.Fatal("update leaked onto a plain display")
	}
	c.s.desk = islandDesk{Screens: []islandScreen{notchScreen}, Pointer: 1}
	c.s.advance(c.now)
	c.mode("update")
}

func TestPlaceIsland(t *testing.T) {
	for _, screen := range []islandScreen{
		plainScreen, {W: 2500, Safe: 30}, {W: 1800, Left: 790, Right: 790},
		{W: 1800, Safe: 38, Left: 900, Right: 900}, {W: 1800, Safe: 38, Left: 790},
	} {
		if screen.hasNotch() {
			t.Fatalf("not a camera cutout: %+v", screen)
		}
	}
	s := notchScreen
	want := islandPlace{Screen: 1, X: 900, Top: 1169, Band: 38, Notch: 220}
	if !s.hasNotch() || placeIsland(s) != want {
		t.Fatalf("bad notch placement: %+v", placeIsland(s))
	}
	s.Status, want.Tight = 1060, true
	if placeIsland(s) != want {
		t.Fatalf("did not avoid status items: %+v", placeIsland(s))
	}
}

func TestFirstLineIsText(t *testing.T) {
	for in, want := range map[string]string{
		"\n\n## **Done**: see [the plan](docs/plan.md)\nmore": "Done: see the plan",
		"1. `go test` passes":            "go test passes",
		"> - 已写入 24 条":                   "已写入 24 条",
		"***\n\n```\n":                   "",
		"rename snake_case in a-b *now*": "rename snake_case in a-b now",
	} {
		if got := firstLine(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
