package session

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestRecoveryNoticeIdentifiesOnlyProvenSpawn(t *testing.T) {
	for _, tc := range []struct {
		name, observation, child     string
		committed, inspect, mismatch bool
	}{
		{"claimed", "child_created", "reserved", true, false, false},
		{"sealed", "child_created", "reserved", true, true, false},
		{"rolled_back", "not_created", "", false, false, false},
		{"different_call", "unverifiable", "", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			s, cmd := inspectionSpawn(t, tc.committed)
			if tc.mismatch {
				if _, err := s.db.Exec(`UPDATE derived_origins SET derived_from='call:other' WHERE execution_id='dispatch'`); err != nil {
					t.Fatal(err)
				}
			}
			if tc.inspect {
				if _, err := s.InspectChild(ctx, "p", "c", cmd, nil); err != nil {
					t.Fatal(err)
				}
			}
			conn, err := s.db.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			msg, ok, err := recoveryNotice(ctx, conn, "c", removedRecoveryTools{})
			if err != nil || !ok {
				t.Fatalf("notice %v: %v", ok, err)
			}
			_, body, _ := strings.Cut(msg.Content, "\n")
			var note struct {
				UnknownEffects []struct{ ExecutionID, Observation, ChildID, InspectionID string }
			}
			if err := json.Unmarshal([]byte(body), &note); err != nil || len(note.UnknownEffects) != 1 {
				t.Fatalf("invalid notice %q: %v", body, err)
			}
			item := note.UnknownEffects[0]
			if item.ExecutionID != cmd.ExecutionID || item.Observation != tc.observation || item.ChildID != tc.child || (item.InspectionID == cmd.CommandID) != tc.inspect {
				t.Fatalf("recovering %s exposed %+v", tc.name, item)
			}
		})
	}
}
