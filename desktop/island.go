package main

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
)

// The Dynamic Island: what the listed projects' threads are doing, at the top of the screen while the
// window is not in front. islandState decides what is shown, where and until when; island_darwin.m only
// draws the islandView it is sent and reports the pointer back. Every method takes the time, so a test
// plays any sequence without waiting, and next says when time alone changes something: nothing else runs.

const (
	// maxIslandRows bounds the open island; the rest is counted below the rows.
	maxIslandRows = 6
	// The pointer opens the island after resting on it for islandDwell and closes it islandLinger after
	// leaving. A pointer that passes on its way to the menu bar opens nothing.
	islandDwell  = 120 * time.Millisecond
	islandLinger = 350 * time.Millisecond
	// islandHold is how long an island that grew under the pointer takes no click: it was aimed at what was
	// there before.
	islandHold = 300 * time.Millisecond
	// islandGather collects what happens at once, so runs that end together are one notice.
	islandGather = 250 * time.Millisecond
	// A notice stays by what it says, and new ones extend it no further than islandNoticeCap.
	islandDoneNotice    = 4 * time.Second
	islandTroubleNotice = 6 * time.Second
	islandNoticeCap     = 12 * time.Second
	// A finished thread nobody looks at leaves after islandEndedFor. An approval nobody gives does not hold
	// the top of the screen for longer than islandWaitingFor; the window goes on listing it.
	islandEndedFor   = 10 * time.Minute
	islandWaitingFor = 24 * time.Hour
	// islandFollow is how often a visible island asks which display it belongs on, when there are several
	// and it follows something. macOS reports no window that is dragged to another display.
	islandFollow = time.Second
)

// IslandConfig is the island as the window's settings and language have it (ConfigureIsland).
type IslandConfig struct {
	Enabled bool `json:"enabled"`
	// Display is the display that carries it: "front" (the front window's), "main" or "pointer".
	Display string       `json:"display"`
	Labels  IslandLabels `json:"labels"`
	// Verbs name what a tool does, by tool, in the window's language; "" is any other tool.
	Verbs map[string]string `json:"verbs"`
	// Causes name why a run ended, by Core's kind.
	Causes map[string]string `json:"causes"`
	// Run is the policy and limits a run goes on with after its approval, as the composer has them.
	Run backend.AgentConfig `json:"run"`
}

// IslandLabels are the island's words. "{n}" stands for a number.
type IslandLabels struct {
	Running        string `json:"running"`
	Waiting        string `json:"waiting"`
	Needs          string `json:"needs"`
	Done           string `json:"done"`
	Failed         string `json:"failed"`
	Stopped        string `json:"stopped"`
	Writing        string `json:"writing"`
	Approve        string `json:"approve"`
	Approving      string `json:"approving"`
	View           string `json:"view"`
	ApproveFailed  string `json:"approveFailed"`
	ContinueFailed string `json:"continueFailed"`
	NoProject      string `json:"noProject"`
	RunningCount   string `json:"runningCount"`
	WaitingCount   string `json:"waitingCount"`
	EndedCount     string `json:"endedCount"`
	More           string `json:"more"`
	Now            string `json:"now"`
	Minutes        string `json:"minutes"`
	Hours          string `json:"hours"`
	Empty          string `json:"empty"`
	EmptyHint      string `json:"emptyHint"`
	NewChat        string `json:"newChat"`
	OpenApp        string `json:"openApp"`
	UpdateBadge    string `json:"updateBadge"`
	UpdateTitle    string `json:"updateTitle"`
	UpdateHint     string `json:"updateHint"`
	Idle           string `json:"idle"`
}

// islandMark is the state a thread is shown in. The panel draws one glyph for each.
type islandMark string

const (
	markWaiting islandMark = "waiting"
	markRunning islandMark = "running"
	markFailed  islandMark = "failed"
	markStopped islandMark = "stopped"
	markDone    islandMark = "done"
)

func (m islandMark) ended() bool { return m == markFailed || m == markStopped || m == markDone }

// islandKey names a thread: two projects may hold sessions of one id.
type islandKey struct{ path, session string }

// islandThread is one row, derived from what was last read of its project.
type islandThread struct {
	islandKey
	mark    islandMark
	title   string
	project string
	line    string
	verb    string // what a run does, without its target; "" while it writes
	since   time.Time
	gate    string // the approval it waits for; "" when it cannot be given here
	busy    bool   // the approval is on its way
	trouble string // the whole error behind line, when line reports one
}

// islandProject is a project as last read, with the times Core does not report.
type islandProject struct {
	state      backend.ProjectState
	read       bool // false until its first read: what it holds then is not news
	unreadable bool
	runs       map[string]islandRun
	ended      map[string]time.Time
}

// islandRun is when a run was first seen. at is zero for one that ran before the island looked: nobody
// knows since when.
type islandRun struct {
	id string
	at time.Time
}

// islandAttempt is an approval given from the island: on its way, or failed.
type islandAttempt struct {
	gate   string
	failed string
	reason string
}

type islandState struct {
	config    IslandConfig
	noProject string // the folder of conversations that belong to no project
	projects  map[string]*islandProject
	listed    int // -1 before the first ListProjects; zero is a confirmed empty list
	attempts  map[islandKey]islandAttempt

	desk     islandDesk
	place    *islandPlace
	appFront bool
	asleep   bool // locked, the displays off, or another user's session in front

	inside  bool
	open    bool
	openAt  time.Time   // the dwell ends
	closeAt time.Time   // the linger ends
	heldTo  time.Time   // clicks before it are ignored
	order   []islandKey // the rows of the open island, in the order they first had

	notices  []islandKey // the newest first
	gatherTo time.Time   // set while a burst is collected
	noticeAt time.Time   // set while the notice is shown
	noticeTo time.Time

	// A staged update gets one short announcement, never ahead of a thread.
	readyVersion string
	announced    bool
	updateTo     time.Time

	lookAt time.Time // when to ask for the displays again
}

func newIslandState() islandState {
	return islandState{projects: map[string]*islandProject{}, attempts: map[islandKey]islandAttempt{}, listed: -1, appFront: true}
}

// project takes over what was read of a project and says what is news in it.
func (s *islandState) project(state backend.ProjectState, now time.Time) {
	p := s.projects[state.Path]
	if p == nil {
		p = &islandProject{}
		s.projects[state.Path] = p
	}
	// Nothing is known about a project that cannot be read. What was known is kept to compare with once it can.
	if p.unreadable = state.Error != ""; p.unreadable {
		return
	}
	before := p.state
	runs, ended := make(map[string]islandRun), make(map[string]time.Time)
	rows := make(map[string]backend.Session, len(state.State.Sessions))
	for _, row := range state.State.Sessions {
		rows[row.ID] = row
	}
	for _, run := range state.State.ActiveRuns {
		seen, known := p.runs[run.SessionID]
		if !known || seen.id != run.RunID {
			seen = islandRun{id: run.RunID}
			if p.read {
				// Core wrote the row when the run began; a read may come seconds later.
				seen.at = now
				if at := rows[run.SessionID].UpdatedAt; !at.IsZero() && at.Before(now) {
					seen.at = at
				}
			}
		}
		runs[run.SessionID] = seen
	}
	var news []islandKey
	for _, id := range state.Unseen {
		at, known := p.ended[id]
		if !known {
			at = now
			// The user who stopped a run knows that it ended.
			row := rows[id]
			if mark := endedMark(row.Status); mark != "" && !(mark == markStopped && row.Cause != nil && row.Cause.Kind == "cancelled") {
				news = append(news, islandKey{state.Path, id})
			}
		}
		ended[id] = at
	}
	for id, gate := range state.Gates {
		if before.Gates[id].ID != gate.ID {
			news = append(news, islandKey{state.Path, id})
		}
	}
	for key, attempt := range s.attempts {
		if key.path != state.Path {
			continue
		}
		_, active := runs[key.session]
		row, listed := rows[key.session]
		gate, waits := state.Gates[key.session]
		if active || !listed || row.Status != "waiting_gate" || waits && gate.ID != attempt.gate {
			delete(s.attempts, key)
		}
	}
	first := !p.read
	p.state, p.read, p.runs, p.ended = state, true, runs, ended
	if !first {
		for _, key := range news {
			s.notice(key, now)
		}
	}
}

// drop forgets a project the window no longer lists.
func (s *islandState) drop(path string) {
	delete(s.projects, path)
	maps.DeleteFunc(s.attempts, func(key islandKey, _ islandAttempt) bool { return key.path == path })
}

// notice makes the thread news. It says nothing where the user already looks: the window, or the open
// island, whose rows change by themselves.
func (s *islandState) notice(key islandKey, now time.Time) {
	if !s.config.Enabled || s.appFront || s.asleep || s.open {
		return
	}
	s.notices = slices.DeleteFunc(s.notices, func(k islandKey) bool { return k == key })
	s.notices = slices.Insert(s.notices, 0, key)
	switch {
	case !s.noticeAt.IsZero():
		s.noticeTo = later(s.noticeTo, earliest(now.Add(s.noticeFor(now)), s.noticeAt.Add(islandNoticeCap)))
	case s.gatherTo.IsZero():
		s.gatherTo = now.Add(islandGather)
	}
}

func (s *islandState) noticeFor(now time.Time) time.Duration {
	if t := s.noticed(s.threads(now)); len(t) > 0 && t[0].mark == markDone {
		return islandDoneNotice
	}
	return islandTroubleNotice
}

// noticed are the threads of the current notice, the one it names first. One that is gone, or that went
// on, is news no more.
func (s *islandState) noticed(threads []islandThread) []islandThread {
	var out []islandThread
	for _, key := range s.notices {
		if i := slices.IndexFunc(threads, func(t islandThread) bool { return t.islandKey == key && t.mark != markRunning }); i >= 0 {
			out = append(out, threads[i])
		}
	}
	slices.SortStableFunc(out, func(a, b islandThread) int { return cmp.Compare(noticeRank(a.mark), noticeRank(b.mark)) })
	return out
}

func noticeRank(mark islandMark) int {
	return slices.Index([]islandMark{markWaiting, markFailed, markStopped, markDone}, mark)
}

func (s *islandState) enter(now time.Time) {
	s.inside, s.closeAt = true, time.Time{}
	if !s.open {
		s.openAt = now.Add(islandDwell)
	}
}

func (s *islandState) leave(now time.Time) {
	s.inside, s.openAt = false, time.Time{}
	if s.open {
		s.closeAt = now.Add(islandLinger)
	}
	if !s.noticeAt.IsZero() {
		s.noticeTo = later(s.noticeTo, now.Add(time.Second))
	}
}

// click is a click on the island outside its rows. It opens what the notice names, or the island.
func (s *islandState) click(now time.Time) (islandKey, bool) {
	if s.open || now.Before(s.heldTo) {
		return islandKey{}, false
	}
	if !s.noticeAt.IsZero() {
		if t := s.noticed(s.threads(now)); len(t) > 0 {
			return t[0].islandKey, true
		}
	}
	s.expand()
	if !s.inside {
		s.closeAt = now.Add(islandNoticeCap) // opened by assistive technology: no pointer will leave it
	}
	return islandKey{}, false
}

func (s *islandState) expand() {
	s.open, s.openAt, s.closeAt = true, time.Time{}, time.Time{}
	s.silence()
}

func (s *islandState) silence() {
	s.notices, s.gatherTo, s.noticeAt, s.noticeTo = nil, time.Time{}, time.Time{}, time.Time{}
}

// approve marks the approval as on its way and reports whether it is to be sent.
func (s *islandState) approve(key islandKey, gate string, now time.Time) bool {
	if !s.open || now.Before(s.heldTo) || !slices.Contains(s.order[:min(len(s.order), maxIslandRows)], key) {
		return false
	}
	for _, t := range s.threads(now) {
		if t.islandKey == key && t.gate != "" && t.gate == gate && !t.busy {
			s.attempts[key] = islandAttempt{gate: gate}
			return true
		}
	}
	return false
}

// approved takes over how an approval ended. A failure stays on the thread's row until the thread moves
// on, and is a notice when the island has closed meanwhile. What a success changed is read next.
func (s *islandState) approved(key islandKey, gate string, result backend.GateApproval, err error, now time.Time) {
	switch {
	case err != nil:
		s.attempts[key] = islandAttempt{gate: gate, failed: s.config.Labels.ApproveFailed, reason: err.Error()}
	case result.StartError != "":
		s.attempts[key] = islandAttempt{gate: gate, failed: s.config.Labels.ContinueFailed, reason: result.StartError}
	default:
		return
	}
	s.notice(key, now)
}

// A missing project snapshot is not evidence that nothing is running.
func (s *islandState) canShowIdle() bool {
	if len(s.projects) != s.listed {
		return false
	}
	for _, p := range s.projects {
		if !p.read || p.unreadable || len(p.runs) > 0 || len(p.state.Gates) > 0 {
			return false
		}
	}
	return true
}

// advance applies what time alone changed since the last call.
func (s *islandState) advance(now time.Time) {
	threads := s.threads(now)
	if !s.config.Enabled || s.appFront || s.asleep || len(s.desk.Screens) == 0 || len(threads) == 0 && s.readyVersion == "" && !s.canShowIdle() {
		s.lookAt = time.Time{}
		s.hide()
		return
	}
	if due(s.openAt, now) {
		if !s.noticeAt.IsZero() || !s.updateTo.IsZero() {
			s.heldTo = now.Add(islandHold)
		}
		s.expand()
	}
	if due(s.closeAt, now) {
		s.open, s.closeAt = false, time.Time{}
	}
	if s.open || len(threads) > 0 || due(s.updateTo, now) {
		s.updateTo = time.Time{}
	}
	if due(s.gatherTo, now) {
		s.gatherTo, s.noticeAt = time.Time{}, now
		s.noticeTo = now.Add(s.noticeFor(now))
	}
	if !s.noticeAt.IsZero() && (len(s.noticed(threads)) == 0 || !s.inside && due(s.noticeTo, now)) {
		s.silence()
	}
	if len(s.desk.Screens) < 2 || s.config.Display == "main" || !slices.ContainsFunc(s.desk.Screens, islandScreen.hasNotch) {
		s.lookAt = time.Time{}
	} else if s.lookAt.IsZero() {
		s.lookAt = now.Add(islandFollow)
	}
	// Pin from pointer entry, not just after dwell. Never transfer an open
	// approval or a pending hover when the pinned screen is disconnected.
	screen := s.desk.choose(s.config.Display)
	if s.place != nil && (s.open || !s.openAt.IsZero() || !s.noticeAt.IsZero() || !s.updateTo.IsZero()) {
		if current, ok := s.desk.screen(s.place.Screen); ok && current.hasNotch() {
			screen = current
		} else {
			s.hide()
		}
	}
	if !screen.hasNotch() {
		s.hide()
		return
	}
	place := placeIsland(screen)
	s.place = &place
	if s.readyVersion != "" && !s.announced && (s.open || len(threads) == 0) {
		s.announced = true
		if !s.open {
			s.updateTo = now.Add(islandTroubleNotice)
		}
	}
	if s.open {
		s.arrange(threads)
		s.order = s.order[:0]
		for _, t := range threads {
			s.order = append(s.order, t.islandKey)
		}
	} else {
		s.order = nil
	}
}

func (s *islandState) hide() {
	s.place, s.order = nil, nil
	s.open, s.inside = false, false
	s.openAt, s.closeAt, s.updateTo, s.heldTo = time.Time{}, time.Time{}, time.Time{}, time.Time{}
	s.silence()
}

// look reports whether the displays are to be read again.
func (s *islandState) look(now time.Time) bool {
	if !due(s.lookAt, now) {
		return false
	}
	s.lookAt = now.Add(islandFollow)
	return true
}

// next is when advance or the view changes without anything happening, zero when it does not. The
// island must have advanced to now.
func (s *islandState) next(now time.Time) time.Time {
	if s.place == nil {
		return s.lookAt
	}
	next := earliest(s.openAt, s.closeAt, s.gatherTo, s.lookAt, s.updateTo)
	if !s.inside {
		next = earliest(next, s.noticeTo)
	}
	threads := s.threads(now)
	for _, t := range threads {
		switch {
		case t.mark.ended():
			next = earliest(next, t.since.Add(islandEndedFor))
		case t.mark == markWaiting && !t.busy && t.trouble == "":
			next = earliest(next, t.since.Add(islandWaitingFor))
		}
	}
	if s.open && len(threads) > 0 {
		// Rows count seconds while something runs, else minutes.
		step := time.Minute
		for _, t := range threads {
			if t.mark == markRunning && !t.since.IsZero() {
				step = time.Second
			}
		}
		next = earliest(next, now.Truncate(step).Add(step))
	} else if t, ok := newestRun(threads); ok && t.verb == "" && !t.since.IsZero() {
		next = earliest(next, t.since.Add((now.Sub(t.since)/time.Minute+1)*time.Minute))
	}
	return next
}

// threads are the island's rows: waiting first and the longest wait on top, then runs and then ended
// ones, each the newest first.
func (s *islandState) threads(now time.Time) []islandThread {
	var out []islandThread
	for path, p := range s.projects {
		if p.unreadable {
			continue
		}
		name := filepath.Base(path)
		if path == s.noProject {
			name = s.config.Labels.NoProject
		}
		for _, row := range p.state.State.Sessions {
			t := islandThread{islandKey: islandKey{path, row.ID}, project: name}
			if !row.Archived && s.describe(&t, p, row, now) {
				t.title = firstLine(row.Title)
				if t.title == "" {
					t.title = firstLine(row.Goal)
				}
				out = append(out, t)
			}
		}
	}
	slices.SortFunc(out, func(a, b islandThread) int {
		if order := cmp.Compare(rowRank(a.mark), rowRank(b.mark)); order != 0 {
			return order
		}
		order := b.since.Compare(a.since)
		if a.mark == markWaiting {
			order = -order
		}
		return cmp.Or(order, cmp.Compare(a.path, b.path), cmp.Compare(a.session, b.session))
	})
	return out
}

// arrange keeps the rows of an open island where they are, the new ones below them: a click aimed at one
// thread must not land on another.
func (s *islandState) arrange(threads []islandThread) {
	at := func(t islandThread) int {
		if i := slices.Index(s.order, t.islandKey); i >= 0 {
			return i
		}
		return len(s.order)
	}
	slices.SortStableFunc(threads, func(a, b islandThread) int { return cmp.Compare(at(a), at(b)) })
}

func rowRank(mark islandMark) int {
	switch mark {
	case markWaiting:
		return 0
	case markRunning:
		return 1
	}
	return 2
}

// describe fills in how the thread stands and reports whether it has a row.
func (s *islandState) describe(t *islandThread, p *islandProject, row backend.Session, now time.Time) bool {
	labels := &s.config.Labels
	if run, active := p.runs[row.ID]; active {
		if _, parent := p.runs[row.ParentSessionID]; parent {
			return false // part of its parent's run
		}
		t.mark, t.since, t.line = markRunning, run.at, labels.Writing
		if step, ok := p.state.Doing[row.ID]; ok {
			t.verb = s.config.Verbs[step.Tool]
			target := step.Target
			if t.verb == "" {
				t.verb, target = s.config.Verbs[""], cmp.Or(step.Target, step.Tool)
			}
			t.line = strings.TrimSpace(t.verb + " " + target)
		}
		return true
	}
	at, unseen := p.ended[row.ID]
	attempt, tried := s.attempts[t.islandKey]
	gate, waits := p.state.Gates[row.ID]
	if waits || row.Status == "waiting_gate" && (unseen || tried) {
		t.mark, t.since, t.gate, t.line = markWaiting, row.UpdatedAt, gate.ID, cmp.Or(firstLine(gate.Title), labels.Needs)
		if tried {
			t.busy, t.trouble = attempt.failed == "", attempt.reason
			t.line = cmp.Or(attempt.failed, t.line)
		}
		return tried || now.Sub(t.since) < islandWaitingFor
	}
	if !unseen || now.Sub(at) >= islandEndedFor {
		return false
	}
	t.mark, t.since = endedMark(row.Status), at
	switch t.mark {
	case markDone:
		t.line = labels.Done
		if row.Final != nil {
			t.line = cmp.Or(firstLine(*row.Final), t.line)
		}
	case markFailed, markStopped:
		t.line = s.endedWord(t.mark)
		if row.Cause != nil {
			t.line = cmp.Or(s.config.Causes[row.Cause.Kind], t.line)
		}
	}
	return t.mark != ""
}

func endedMark(status string) islandMark {
	switch status {
	case "completed":
		return markDone
	case "failed":
		return markFailed
	case "interrupted":
		return markStopped
	}
	return ""
}

func (s *islandState) endedWord(mark islandMark) string {
	switch mark {
	case markWaiting:
		return s.config.Labels.Waiting
	case markFailed:
		return s.config.Labels.Failed
	case markStopped:
		return s.config.Labels.Stopped
	}
	return s.config.Labels.Done
}

func newestRun(threads []islandThread) (islandThread, bool) {
	i := slices.IndexFunc(threads, func(t islandThread) bool { return t.mark == markRunning })
	if i < 0 {
		return islandThread{}, false
	}
	return threads[i], true
}

var (
	islandMarkup = regexp.MustCompile(`^\s*(?:#{1,6}\s+|>\s*|[-*+]\s+|\d+[.)]\s+)+`)
	islandLink   = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	islandMarks  = regexp.MustCompile("[*`]+|~~|__")
)

// firstLine is the first line of Markdown that says something, as text, and no longer than a row shows.
func firstLine(text string) string {
	for line := range strings.Lines(text) {
		line = islandMarkup.ReplaceAllString(line, "")
		line = islandLink.ReplaceAllString(line, "$1")
		if line = strings.TrimSpace(islandMarks.ReplaceAllString(line, "")); line != "" {
			if r := []rune(line); len(r) > 160 {
				line = string(r[:160])
			}
			return line
		}
	}
	return ""
}

// islandView is all the panel draws. An empty Mode hides it; with a Place it still responds to a hover.
type islandView struct {
	Mode    string         `json:"mode"`
	Still   bool           `json:"still,omitempty"` // hide at once: nobody sees it leave
	Place   *islandPlace   `json:"place,omitempty"`
	Compact *islandCompact `json:"compact,omitempty"`
	Notice  *islandRow     `json:"notice,omitempty"`
	Open    *islandOpen    `json:"open,omitempty"`
	Update  *islandUpdate  `json:"update,omitempty"`
}

// islandCompact is the closed island: a mark with a count on one side, a word or what waits on the other.
type islandCompact struct {
	Mark  islandMark `json:"mark"`
	Count string     `json:"count,omitempty"`
	Text  string     `json:"text,omitempty"`
	Alert string     `json:"alert,omitempty"` // how many threads wait beside the runs
}

type islandUpdate struct {
	Badge string `json:"badge"`
	Title string `json:"title"`
	Hint  string `json:"hint"`
}

type islandOpen struct {
	Left    string      `json:"left,omitempty"`
	Right   string      `json:"right,omitempty"`
	Rows    []islandRow `json:"rows,omitempty"`
	Idle    string      `json:"idle,omitempty"`
	Hint    string      `json:"hint,omitempty"`
	More    string      `json:"more,omitempty"`
	NewChat string      `json:"newChat"`
	OpenApp string      `json:"openApp"`
}

type islandRow struct {
	Path    string     `json:"path"`
	Session string     `json:"session"`
	Mark    islandMark `json:"mark"`
	Title   string     `json:"title"`
	Project string     `json:"project"`
	Line    string     `json:"line"`
	Word    string     `json:"word,omitempty"` // the state in words, for the notice and assistive technology
	Time    string     `json:"time,omitempty"`
	Gate    string     `json:"gate,omitempty"`
	Approve string     `json:"approve,omitempty"`
	View    string     `json:"view,omitempty"`
	Busy    bool       `json:"busy,omitempty"`
	Bad     bool       `json:"bad,omitempty"`
	Detail  string     `json:"detail,omitempty"` // the row's tooltip
}

func (s *islandState) view(now time.Time) islandView {
	if s.place == nil {
		return islandView{Still: s.asleep}
	}
	threads := s.threads(now)
	switch {
	case s.open || !s.updateTo.IsZero():
		view := islandView{Mode: "update", Place: s.place}
		if s.readyVersion != "" {
			labels := s.config.Labels
			view.Update = &islandUpdate{Badge: labels.UpdateBadge, Title: strings.ReplaceAll(labels.UpdateTitle, "{version}", s.readyVersion), Hint: labels.UpdateHint}
		}
		if s.open {
			s.arrange(threads)
			view.Mode, view.Open = "open", s.openView(threads, now)
		}
		return view
	case len(threads) == 0:
		return islandView{Place: s.place}
	case !s.noticeAt.IsZero():
		noticed := s.noticed(threads)
		row := s.row(noticed[0], now)
		row.Time = ""
		// The notice has the state in words above the title; a line that only repeats it says nothing.
		if row.Line == s.endedWord(row.Mark) || row.Line == s.config.Labels.Needs {
			row.Line = ""
		}
		if more := len(noticed) - 1; more > 0 {
			row.Word += " +" + strconv.Itoa(more)
		}
		return islandView{Mode: "notice", Place: s.place, Notice: &row}
	}
	return islandView{Mode: "compact", Place: s.place, Compact: s.compactView(threads, now)}
}

func (s *islandState) compactView(threads []islandThread, now time.Time) *islandCompact {
	count := func(n int) string {
		if n < 2 {
			return ""
		}
		return strconv.Itoa(n)
	}
	waiting, running, ended := tally(threads)
	run, runs := newestRun(threads)
	switch {
	case runs && waiting > 0:
		return &islandCompact{Mark: markRunning, Count: count(running), Alert: strconv.Itoa(waiting)}
	case runs:
		text := cmp.Or(run.verb, s.config.Labels.Writing)
		if passed := now.Sub(run.since); run.verb == "" && !run.since.IsZero() && passed >= time.Minute {
			text = s.ago(passed)
		}
		return &islandCompact{Mark: markRunning, Count: count(running), Text: text}
	case waiting > 0:
		return &islandCompact{Mark: markWaiting, Count: count(waiting), Text: s.config.Labels.Waiting}
	}
	// Of the ended ones the worst speaks: a failure is not to be missed behind a success.
	worst := slices.MinFunc(threads, func(a, b islandThread) int { return cmp.Compare(noticeRank(a.mark), noticeRank(b.mark)) })
	return &islandCompact{Mark: worst.mark, Count: count(ended), Text: s.endedWord(worst.mark)}
}

func tally(threads []islandThread) (waiting, running, ended int) {
	for _, t := range threads {
		switch {
		case t.mark == markWaiting:
			waiting++
		case t.mark == markRunning:
			running++
		default:
			ended++
		}
	}
	return waiting, running, ended
}

func (s *islandState) openView(threads []islandThread, now time.Time) *islandOpen {
	labels := &s.config.Labels
	out := &islandOpen{NewChat: labels.NewChat, OpenApp: labels.OpenApp}
	if len(threads) == 0 {
		if s.readyVersion == "" {
			out.Left, out.Idle, out.Hint = "LumenCortex", labels.Empty, labels.EmptyHint
			for _, p := range s.projects {
				if slices.ContainsFunc(p.state.State.Sessions, func(row backend.Session) bool { return !row.Archived }) {
					out.Idle = labels.Idle
					break
				}
			}
		}
		return out
	}
	waiting, running, ended := tally(threads)
	var sums []string
	for _, sum := range []struct {
		n    int
		text string
	}{{running, labels.RunningCount}, {waiting, labels.WaitingCount}, {ended, labels.EndedCount}} {
		if sum.n > 0 {
			sums = append(sums, number(sum.text, sum.n))
		}
	}
	out.Left = sums[0]
	if len(sums) > 1 {
		out.Right = sums[1]
	}
	if over := len(threads) - maxIslandRows; over > 0 {
		out.More = number(labels.More, over)
		threads = threads[:maxIslandRows]
	}
	for _, t := range threads {
		out.Rows = append(out.Rows, s.row(t, now))
	}
	return out
}

func (s *islandState) row(t islandThread, now time.Time) islandRow {
	labels := &s.config.Labels
	row := islandRow{
		Path: t.path, Session: t.session, Mark: t.mark, Title: t.title, Project: t.project, Line: t.line,
		Word: s.endedWord(t.mark), Bad: t.trouble != "", Detail: t.trouble,
	}
	switch t.mark {
	case markRunning:
		row.Word = labels.Running
		if !t.since.IsZero() {
			row.Time = clock(now.Sub(t.since))
		}
	case markWaiting:
		row.View, row.Gate, row.Busy = labels.View, t.gate, t.busy
		if t.busy {
			row.Approve = labels.Approving
		} else if t.gate != "" {
			row.Approve = labels.Approve
		}
		if !t.busy {
			row.Time = s.ago(now.Sub(t.since))
		}
	default:
		row.Time = s.ago(now.Sub(t.since))
	}
	row.Title = cmp.Or(row.Title, row.Word)
	return row
}

func number(label string, n int) string { return strings.ReplaceAll(label, "{n}", strconv.Itoa(n)) }

// clock is how long a run has been going, as a stopwatch shows it.
func clock(d time.Duration) string {
	sec := max(0, int(d/time.Second))
	if sec < 3600 {
		return fmt.Sprintf("%d:%02d", sec/60, sec%60)
	}
	return fmt.Sprintf("%d:%02d:%02d", sec/3600, sec/60%60, sec%60)
}

func (s *islandState) ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return s.config.Labels.Now
	case d < time.Hour:
		return number(s.config.Labels.Minutes, int(d/time.Minute))
	}
	return number(s.config.Labels.Hours, int(d/time.Hour))
}

// islandScreen is a display in AppKit's global coordinates, whose origin is at the bottom left.
type islandScreen struct {
	ID uint32  `json:"id"`
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
	W  float64 `json:"w"`
	H  float64 `json:"h"`
	// A display with a notch has a top safe area, with menu-bar space left and right of the cutout.
	Safe  float64 `json:"safe"`
	Left  float64 `json:"left"`
	Right float64 `json:"right"`
	// Status is where the menu bar's status items begin, 0 when macOS does not tell: from macOS 27 on, the
	// whole menu bar is one window.
	Status float64 `json:"status"`
}

// islandDesk is the displays, the one with the menu bar first, and the two the island may follow.
type islandDesk struct {
	Screens []islandScreen `json:"screens"`
	Front   uint32         `json:"front"`
	Pointer uint32         `json:"pointer"`
}

func (d islandDesk) screen(id uint32) (islandScreen, bool) {
	if i := slices.IndexFunc(d.Screens, func(s islandScreen) bool { return s.ID == id }); i >= 0 {
		return d.Screens[i], true
	}
	return islandScreen{}, false
}

func (d islandDesk) choose(display string) islandScreen {
	var id uint32
	switch display {
	case "front":
		id = d.Front
	case "pointer":
		id = d.Pointer
	}
	if screen, ok := d.screen(id); ok {
		return screen
	}
	return d.Screens[0]
}

// islandPlace is where the island hangs: X is its middle, Top its upper edge. Band is the height of the
// closed island. Tight asks for its narrowest form, so it stays off the status items.
type islandPlace struct {
	Screen uint32  `json:"screen"`
	X      float64 `json:"x"`
	Top    float64 `json:"top"`
	Band   float64 `json:"band"`
	Notch  float64 `json:"notch"`
	Tight  bool    `json:"tight,omitempty"`
}

func (s islandScreen) hasNotch() bool {
	return s.Safe > 0 && s.Left > 0 && s.Right > 0 && s.W > s.Left+s.Right
}

// Only called for a confirmed cutout, never for a free stretch of menu bar.
func placeIsland(s islandScreen) islandPlace {
	const islandWing = 100
	cutout := s.W - s.Left - s.Right
	return islandPlace{
		Screen: s.ID, X: s.X + s.Left + cutout/2, Top: s.Y + s.H, Band: s.Safe, Notch: cutout,
		Tight: s.Status != 0 && s.Status-(s.X+s.Left+cutout) < islandWing,
	}
}

func due(at, now time.Time) bool { return !at.IsZero() && !now.Before(at) }

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// earliest is the first of the times that are set.
func earliest(times ...time.Time) time.Time {
	var first time.Time
	for _, at := range times {
		if !at.IsZero() && (first.IsZero() || at.Before(first)) {
			first = at
		}
	}
	return first
}
