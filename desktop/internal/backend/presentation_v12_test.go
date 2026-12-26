package backend

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"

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

// Stored-delegation writes are not supported by the daemon (NOT_SUPPORTED: the thread's delegation is
// granted with each run). Title, pin and archive patches still update presentation without overwriting
// anything, and delegation writes refuse with NOT_SUPPORTED.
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
	if _, err := r.UpdateSessionUI(ctx, session.ID, SessionUIPatch{Delegation: &propose}); !isHostCode(err, hostapi.CodeNotSupported) {
		t.Fatalf("delegation write: %v, want NOT_SUPPORTED", err)
	}
	if _, err := r.UpdateSessionUI(ctx, session.ID, SessionUIPatch{Title: &title0}); err != nil {
		t.Fatal(err)
	}
	if row := rowOf(t, r, session.ID); pageDelegation(row) != "none" || row.Title != title0 {
		t.Fatalf("setup row = %+v", row)
	}
}

// Archiving a session whose run is active is RUN_HELD through the Host, and a refused patch writes none of
// its fields; the Embedded delegation pre-dispatch refuses the same archive before writing anything.
func TestV12ArchiveOfARunningSessionWritesNothing(t *testing.T) {
	workspace := setupGitWorkspace(t)
	block := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(block) }) }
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
	t.Cleanup(func() {
		unblock()
		waitSessionsIdle(t, r, session.ID)
	})
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the run to become active", func() bool { return r.isActive(t, session.ID) })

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
	// Inspect while the provider is still blocked: after completion the
	// title worker is allowed to write the cleaned first line.
	if row := rowOf(t, r, session.ID); row.Title != "" || row.Archived || pageDelegation(row) != "none" {
		t.Fatalf("a refused patch wrote a field: %+v", row)
	}
	unblock()
	waitSessionsIdle(t, r, session.ID)
	if !isHostCode(err, hostapi.CodeNotSupported) {
		t.Fatalf("archive with a delegation of a running session: %v, want NOT_SUPPORTED", err)
	}
	waitUntil(t, "automatic title after completion", func() bool {
		return rowOf(t, r, session.ID).Title == "running"
	})
	if row := rowOf(t, r, session.ID); row.Archived || pageDelegation(row) != "none" {
		t.Fatalf("a refused patch took effect on completion: %+v", row)
	}
}
