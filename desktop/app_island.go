package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	"github.com/edynasty/LumenCortex/desktop/internal/update"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// islandEventName routes an explicit island action once the window is in front.
const islandEventName = "island:open"

// errNoRunConfig refuses an approval before ConfigureIsland: the run could not go on after it.
var errNoRunConfig = errors.New("the window has not sent its run settings yet")

// IslandTarget opens a thread or navigates to the composer or software update settings.
type IslandTarget struct {
	Path      string `json:"path"`
	SessionID string `json:"sessionId"`
	Action    string `json:"action,omitempty"`
}

// islandPanel is the native side. Its methods only queue work for the main thread, so they are called
// with the island's lock held, and events come back on the main thread.
type islandPanel interface {
	// show draws an islandView.
	show(view []byte)
	// look answers with a desk event.
	look()
	// close removes the panel and every observer. No event follows for long, and late ones are ignored.
	close()
}

// islandEvent is one report of the native side. Kind says which of the other fields it has.
type islandEvent struct {
	Kind    string      `json:"kind"`
	On      bool        `json:"on"`
	Desk    *islandDesk `json:"desk"`
	Path    string      `json:"path"`
	Session string      `json:"session"`
	Gate    string      `json:"gate"`
}

// island owns the island's state and, while it is enabled, its panel. It follows the listed projects in
// Go, so it goes on while macOS throttles the page of a window in the background.
type island struct {
	// start makes the native side, which reports to the function it is given. Nil where there is none.
	start func(report func(islandEvent)) islandPanel
	// open brings the window to the front and shows the thread, approve approves its gate.
	open    func(IslandTarget)
	approve func(key islandKey, gate string) (backend.GateApproval, error)

	mu         sync.Mutex
	state      islandState
	configured bool
	closed     bool
	panel      islandPanel
	drawn      []byte
	timer      *time.Timer
	updateRev  uint64
}

// startIsland connects the island to the app. It shows nothing before ConfigureIsland.
func (a *App) startIsland() {
	a.island.state = newIslandState()
	a.island.start = openIslandPanel
	a.island.open = a.openFromIsland
	a.island.approve = func(key islandKey, gate string) (backend.GateApproval, error) {
		return a.ApproveListedGate(key.path, key.session, gate)
	}
}

// ConfigureIsland says whether the island is on and where, in which words, and what a run goes on with
// after an approval (also one given in the window, ApproveListedGate). The page sends it at start and
// again when one of these changes.
func (a *App) ConfigureIsland(config IslandConfig) error {
	noProject, err := backend.NoProjectDir()
	if err != nil {
		return err
	}
	a.island.configure(config, noProject)
	return nil
}

func (a *App) openFromIsland(target IslandTarget) {
	if a.ctx == nil || a.isClosed() {
		return
	}
	wailsruntime.WindowUnminimise(a.ctx)
	wailsruntime.Show(a.ctx)
	wailsruntime.WindowShow(a.ctx)
	if target != (IslandTarget{}) { // Just bringing the app forward must not change the selection.
		wailsruntime.EventsEmit(a.ctx, islandEventName, target)
	}
}

// Progress can arrive out of order. Only transitions into or out of verified readiness redraw the panel.
func (i *island) softwareUpdate(state update.State) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || state.Revision <= i.updateRev {
		return
	}
	i.updateRev = state.Revision
	var version string
	if state.Phase == "ready" {
		version = state.Version
	}
	if i.state.readyVersion != version {
		i.state.readyVersion, i.state.announced, i.state.updateTo = version, false, time.Time{}
		i.refreshLocked(time.Now())
	}
}

func (i *island) configure(config IslandConfig, noProject string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return
	}
	i.state.config, i.state.noProject, i.configured = config, noProject, true
	switch {
	case config.Enabled && i.panel == nil && i.start != nil:
		i.panel = i.start(i.report)
	case !config.Enabled && i.panel != nil:
		i.letGoLocked()
	}
	i.refreshLocked(time.Now())
}

// runConfig is what a run goes on with after an approval; false before the window said so.
func (i *island) runConfig() (backend.AgentConfig, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.state.config.Run, i.configured
}

func (i *island) project(state backend.ProjectState) {
	i.update(func(s *islandState, now time.Time) { s.project(state, now) })
}

func (i *island) drop(path string) {
	i.update(func(s *islandState, _ time.Time) { s.drop(path) })
}

func (i *island) update(change func(*islandState, time.Time)) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.state.projects == nil {
		return
	}
	now := time.Now()
	change(&i.state, now)
	i.refreshLocked(now)
}

// report takes one event of the native side, on the main thread: what takes longer runs beside it.
func (i *island) report(event islandEvent) {
	key := islandKey{event.Path, event.Session}
	i.update(func(s *islandState, now time.Time) {
		// Time passes without an event, so what is due comes before what the event says.
		s.advance(now)
		switch event.Kind {
		case "desk":
			if event.Desk != nil {
				s.desk = *event.Desk
			}
		case "front":
			s.appFront = event.On
		case "asleep":
			s.asleep = event.On
		case "pointer":
			if event.On {
				s.enter(now)
			} else {
				s.leave(now)
			}
		case "click":
			if target, ok := s.click(now); ok {
				go i.open(IslandTarget{Path: target.path, SessionID: target.session})
			}
		case "open":
			if s.open && !now.Before(s.heldTo) && slices.Contains(s.order[:min(len(s.order), maxIslandRows)], key) {
				go i.open(IslandTarget{Path: key.path, SessionID: key.session})
			}
		case "new", "app":
			if s.open && !now.Before(s.heldTo) {
				var target IslandTarget
				if event.Kind == "new" {
					target.Action = "new"
				}
				go i.open(target)
			}
		case "update":
			if s.readyVersion != "" && (s.open || !s.updateTo.IsZero()) {
				go i.open(IslandTarget{Action: "update"})
			}
		case "approve":
			if s.approve(key, event.Gate, now) {
				go i.send(key, event.Gate)
			}
		}
	})
}

func (i *island) send(key islandKey, gate string) {
	result, err := i.approve(key, gate)
	i.update(func(s *islandState, now time.Time) { s.approved(key, gate, result, err, now) })
}

// refreshLocked draws what changed and sets the one timer for what time alone will change.
func (i *island) refreshLocked(now time.Time) {
	if i.panel == nil {
		return
	}
	i.state.advance(now)
	if i.state.look(now) {
		i.panel.look()
	}
	if view, err := json.Marshal(i.state.view(now)); err == nil && !bytes.Equal(view, i.drawn) {
		i.drawn = view
		i.panel.show(view)
	}
	if i.timer != nil {
		i.timer.Stop()
		i.timer = nil
	}
	if next := i.state.next(now); !next.IsZero() {
		i.timer = time.AfterFunc(max(next.Sub(now), time.Millisecond), func() { i.update(func(*islandState, time.Time) {}) })
	}
}

func (i *island) letGoLocked() {
	if i.timer != nil {
		i.timer.Stop()
		i.timer = nil
	}
	if i.panel != nil {
		i.panel.close()
		i.panel, i.drawn = nil, nil
	}
	// What the native side reported is not known any more; it reports again when it starts.
	i.state.appFront, i.state.desk = true, islandDesk{}
	i.state.advance(time.Now())
}

// stop ends the island for good.
func (i *island) stop() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.closed = true
	i.letGoLocked()
}

// decodeIslandEvent reads what the native side sent.
func decodeIslandEvent(raw []byte) (islandEvent, bool) {
	var event islandEvent
	err := json.Unmarshal(raw, &event)
	return event, err == nil && event.Kind != ""
}
