package taskstate

import (
	"testing"
	"time"
)

// A second AddStartedTask for the same child session returns the first task unchanged; a conflicting objective or
// agent is refused without adding a task.
func TestAddStartedTaskIsIdempotent(t *testing.T) {
	var s State
	at := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	first, err := s.AddStartedTask("verify the checkout", "worker", "session_child", at)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.AddStartedTask("verify the checkout", "worker", "session_child", at.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Tasks) != 1 || again.ID != first.ID || !again.StartedAt.Equal(*first.StartedAt) {
		t.Fatalf("second add changed the list: %d tasks, %+v", len(s.Tasks), again)
	}
	if _, err := s.AddStartedTask("another objective", "worker", "session_child", at); err == nil {
		t.Fatal("a conflicting objective was accepted")
	}
	if _, err := s.AddStartedTask("verify the checkout", "explore", "session_child", at); err == nil {
		t.Fatal("a conflicting agent was accepted")
	}
	if len(s.Tasks) != 1 {
		t.Fatalf("refused adds grew the list to %d", len(s.Tasks))
	}
}
