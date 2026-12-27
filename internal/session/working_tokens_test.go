package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/edynasty/LumenCortex/internal/taskstate"
)

func TestAutomaticShakePreservesPrivateAperture(t *testing.T) {
	ctx := t.Context()
	s := provStore(t)
	gapSession(t, s, "space", "idle", "")
	initial, err := taskstate.Decode(0, nil)
	if err != nil {
		t.Fatal(err)
	}
	initial.WorkingTokens = 272000
	if !taskstate.SameContent(initial, initial.Clone()) || initial.Clone().WorkingTokens != 272000 {
		t.Fatal("clone lost private aperture")
	}
	public, err := json.Marshal(initial)
	if err != nil || bytes.Contains(public, []byte("272000")) {
		t.Fatal("aperture entered host JSON")
	}
	put := func(state taskstate.State, reason string, base int64) error {
		raw, err := state.Encode()
		if err != nil {
			return err
		}
		_, err = s.PutTaskState(ctx, "space", TaskStateWrite{Base: base, Reason: reason, JSON: raw})
		return err
	}
	if err := put(initial, taskstate.ReasonUser, 0); err != nil {
		t.Fatal(err)
	}
	next := initial.Clone()
	next.ShakeBeforeSeq = 3
	wrong := next
	wrong.WorkingTokens = 0
	if taskstate.SameContent(next, wrong) || !errors.Is(put(wrong, taskstate.ReasonAutomaticShake, 1), ErrInvalid) {
		t.Fatal("automatic shake accepted a hidden policy change")
	}
	if err := put(next, taskstate.ReasonAutomaticShake, 1); err != nil {
		t.Fatal(err)
	}
	row, err := s.LatestTaskState(ctx, "space")
	if err != nil {
		t.Fatal(err)
	}
	got, err := taskstate.Decode(row.Version, row.JSON)
	if err != nil || got.WorkingTokens != 272000 || got.ShakeBeforeSeq != 3 || got.Version != 2 {
		t.Fatalf("aperture or boundary lost: %+v %v", got, err)
	}
	addFence(t, s, "session", "space")
	if _, err := s.QueueEdit(ctx, "space", json.RawMessage(`{"workingTokens":0}`)); !errors.Is(err, ErrFenced) {
		t.Fatalf("queued edit behind open fence: %v", err)
	}
}
