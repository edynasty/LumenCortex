package taskstate

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHandoffIsStorageOnly(t *testing.T) {
	state := State{WindowStartSeq: 21, Handoff: &Handoff{FirstSeq: 2, LastSeq: 20, Text: "derived-marker"}, ShakeBeforeSeq: 34}
	copy := state.Clone()
	if copy.Handoff == nil || *copy.Handoff != *state.Handoff || copy.ShakeBeforeSeq != 34 {
		t.Fatal("lost handoff or source during storage round trip")
	}
	copy.Handoff.Text = "different-marker"
	if state.Handoff.Text != "derived-marker" || SameContent(copy, state) {
		t.Fatal("handoff write did not produce independent state")
	}
	public, err := json.Marshal(state)
	if err != nil || strings.Contains(string(public), "derived-marker") || strings.Contains(Render("keep goal", state, nil), "derived-marker") {
		t.Fatalf("private projection in public state: %s (%v)", public, err)
	}
}
