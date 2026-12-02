package backend

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// V12-01 (Core OPUS-HBS08-OBS-01) through Desktop's own writers. A delegation change still goes to the
// Engine's whole-object UpdateSessionUI (the Embedded pre-dispatch); title, pin and archive go through the
// Host's session.presentation.patch. Core's legacy write reads the whole ui object and writes it back, so
// a presentation patch landing between its read and its write would be overwritten, and a cleared
// delegation could come back. These tests hold the delegation write inside its critical section and
// prove that, in this process, no presentation patch lands inside it; that the stored preference is the
// one the user chose last; and that the next Start, built from the row as the page builds it, offers
// start_task exactly when that preference allows it (Core enforces the grant, the provider sees it).
//
// What they do not prove: a writer in another process (another Desktop or Engine on the same workspace)
// does not take presentationMu, and Core's legacy write is still a read-modify-write. That residual is
// Core's V12-01 (required P2 correction), not closed here.

// heldDelegationWrite starts a delegation write and returns once it holds presentationMu, before Core
// reads the ui object. release lets it continue; done reports its result.
func heldDelegationWrite(t *testing.T, r *Runtime, sessionID, delegation string) (release func(), done <-chan error) {
	t.Helper()
	entered := make(chan struct{})
	gate := make(chan struct{})
	r.presentationWriteHook = func(patch SessionUIPatch) {
		if patch.Delegation != nil {
			close(entered)
			<-gate
		}
	}
	result := make(chan error, 1)
	go func() {
		_, err := r.UpdateSessionUI(context.Background(), sessionID, SessionUIPatch{Delegation: &delegation})
		result <- err
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the delegation write never started")
	}
	var once sync.Once
	return func() { once.Do(func() { close(gate) }) }, result
}

func waitErr(t *testing.T, ch <-chan error, what string) {
	t.Helper()
	select {
	case err := <-ch:
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("%s did not finish", what)
	}
}

func rowOf(t *testing.T, r *Runtime, id string) Session {
	t.Helper()
	row, err := r.GetSession(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

// pageDelegation is what the page sends at Start: the row's preference (Core reports a cleared one as
// "none"), "none" when the row carries none (frontend sessionUI(session).delegation).
func pageDelegation(row Session) string {
	if row.Delegation == "" {
		return "none"
	}
	return row.Delegation
}

func TestV12PresentationPatchesNeverLandInsideADelegationWrite(t *testing.T) {
	workspace := setupGitWorkspace(t)
	provider := &taskProvider{}
	r := openChecksWorkspace(t, workspace, provider.serve)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "v12 interleavings")
	if err != nil {
		t.Fatal(err)
	}
	propose, title0 := "propose", "first title"
	if _, err := r.UpdateSessionUI(ctx, session.ID, SessionUIPatch{Delegation: &propose}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.UpdateSessionUI(ctx, session.ID, SessionUIPatch{Title: &title0}); err != nil {
		t.Fatal(err)
	}
	if row := rowOf(t, r, session.ID); row.Delegation != "propose" || row.Title != title0 {
		t.Fatalf("setup row = %+v", row)
	}

	title1, pinned, archived, unarchived := "second title", true, true, false
	cases := []struct {
		name  string
		patch SessionUIPatch
		check func(Session) bool
	}{
		{"title", SessionUIPatch{Title: &title1}, func(s Session) bool { return s.Title == title1 && s.Pinned == false }},
		{"pin", SessionUIPatch{Pinned: &pinned}, func(s Session) bool { return s.Title == title1 && s.Pinned }},
		{"archive", SessionUIPatch{Archived: &archived}, func(s Session) bool { return s.Title == title1 && s.Pinned && s.Archived }},
		{"unarchive", SessionUIPatch{Archived: &unarchived}, func(s Session) bool { return s.Title == title1 && s.Pinned && !s.Archived }},
	}
	for _, tc := range cases {
		t.Run("clear delegation against "+tc.name, func(t *testing.T) {
			// The delegation is set again first, so each case clears a stored preference.
			if _, err := r.UpdateSessionUI(ctx, session.ID, SessionUIPatch{Delegation: &propose}); err != nil {
				t.Fatal(err)
			}
			release, cleared := heldDelegationWrite(t, r, session.ID, "none")
			patched := make(chan error, 1)
			go func() {
				_, err := r.UpdateSessionUI(ctx, session.ID, tc.patch)
				patched <- err
			}()
			// The patch is issued while the delegation write holds its critical section: it must wait.
			select {
			case err := <-patched:
				release()
				t.Fatalf("a %s patch landed inside the delegation write (err=%v)", tc.name, err)
			case <-time.After(300 * time.Millisecond):
			}
			release()
			waitErr(t, cleared, "delegation clear")
			waitErr(t, patched, tc.name+" patch")
			r.presentationWriteHook = nil

			row := rowOf(t, r, session.ID)
			if pageDelegation(row) != "none" {
				t.Fatalf("the cleared delegation came back: %+v", row)
			}
			if !tc.check(row) {
				t.Fatalf("the %s patch was lost or another field changed: %+v", tc.name, row)
			}
		})
	}

	// The opposite order: a presentation patch is in flight (held at the same seam) while the user
	// sets a delegation; the delegation write reads the patched object and keeps it.
	t.Run("set delegation against an in-flight title patch", func(t *testing.T) {
		entered, gate := make(chan struct{}), make(chan struct{})
		r.presentationWriteHook = func(patch SessionUIPatch) {
			if patch.Title != nil {
				close(entered)
				<-gate
			}
		}
		defer func() { r.presentationWriteHook = nil }()
		title2 := "third title"
		patched := make(chan error, 1)
		go func() {
			_, err := r.UpdateSessionUI(ctx, session.ID, SessionUIPatch{Title: &title2})
			patched <- err
		}()
		<-entered
		set := make(chan error, 1)
		go func() {
			_, err := r.UpdateSessionUI(ctx, session.ID, SessionUIPatch{Delegation: &propose})
			set <- err
		}()
		select {
		case err := <-set:
			close(gate)
			t.Fatalf("the delegation write ran inside the title patch (err=%v)", err)
		case <-time.After(300 * time.Millisecond):
		}
		close(gate)
		waitErr(t, patched, "title patch")
		waitErr(t, set, "delegation set")
		if row := rowOf(t, r, session.ID); row.Title != title2 || row.Delegation != "propose" || !row.Pinned {
			t.Fatalf("row after the interleaving = %+v", row)
		}
	})

	// The next Start uses the preference the user chose last. The page builds it from the row; Core
	// enforces it: start_task is offered under propose and not under none.
	start := func(t *testing.T, input string) []string {
		t.Helper()
		provider.mu.Lock()
		provider.parentTools = nil
		provider.mu.Unlock()
		row := rowOf(t, r, session.ID)
		cfg := AgentConfig{Policy: "read-only", MaxSteps: 2, Delegation: pageDelegation(row)}
		if _, err := r.ContinueAgent(ctx, session.ID, input, cfg); err != nil {
			t.Fatal(err)
		}
		waitSessionsIdle(t, r, session.ID)
		return provider.toolsOf(0)
	}
	t.Run("the next Start offers start_task under the stored propose", func(t *testing.T) {
		if tools := start(t, "go on"); !containsString(tools, "start_task") {
			t.Fatalf("start_task not offered under propose: %v", tools)
		}
	})
	t.Run("a cleared preference stays cleared at the next Start", func(t *testing.T) {
		release, cleared := heldDelegationWrite(t, r, session.ID, "none")
		pin := false
		patched := make(chan error, 1)
		go func() {
			_, err := r.UpdateSessionUI(ctx, session.ID, SessionUIPatch{Pinned: &pin})
			patched <- err
		}()
		time.Sleep(100 * time.Millisecond)
		release()
		waitErr(t, cleared, "delegation clear")
		waitErr(t, patched, "unpin")
		r.presentationWriteHook = nil
		if tools := start(t, "and again"); containsString(tools, "start_task") {
			t.Fatalf("start_task offered after the user cleared the preference: %v", tools)
		}
	})
}

// Archiving a session whose run is active is RUN_HELD through the Host, and a refused patch writes none of
// its fields; the Embedded delegation pre-dispatch refuses the same archive before writing anything.
func TestV12ArchiveOfARunningSessionWritesNothing(t *testing.T) {
	workspace := setupGitWorkspace(t)
	block := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(block) }) }
	t.Cleanup(unblock)
	r := openChecksWorkspace(t, workspace, func(w http.ResponseWriter, req *http.Request) {
		select {
		case <-block:
			replyText(w, "done")
		case <-req.Context().Done():
		}
	})
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "running")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); !r.supervisor.Active(session.ID); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the run never became active")
		}
	}

	title, archived, delegation := "renamed while running", true, "propose"
	_, err = r.UpdateSessionUI(ctx, session.ID, SessionUIPatch{Title: &title, Archived: &archived})
	if hostCode(err) != hostapi.CodeRunHeld || !errors.Is(err, ErrArchiveActive) {
		t.Fatalf("archive of a running session: %v, want RUN_HELD as ErrArchiveActive (the page's archive refusal)", err)
	}
	pinned := true
	if _, err := r.UpdateSessionUI(ctx, session.ID, SessionUIPatch{Pinned: &pinned}); hostCode(err) == hostapi.CodeRunHeld && !errors.Is(err, ErrRunHeld) {
		t.Fatalf("a refused non-archive patch: %v, want RUN_HELD as ErrRunHeld", err)
	}
	_, err = r.UpdateSessionUI(ctx, session.ID, SessionUIPatch{Archived: &archived, Delegation: &delegation})
	if !errors.Is(err, ErrArchiveActive) {
		t.Fatalf("archive with a delegation of a running session: %v, want ErrArchiveActive", err)
	}
	if row := rowOf(t, r, session.ID); row.Title != "" || row.Archived || pageDelegation(row) != "none" {
		t.Fatalf("a refused patch wrote a field: %+v", row)
	}
	unblock()
	waitSessionsIdle(t, r, session.ID)
}
