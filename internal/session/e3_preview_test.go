package session

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// TestPreviewCognitionIntersectsDurableParent: the preview of a related child must agree with what its first
// admission would decide, which is capped by the parent's executed posture, not by the global activation alone.
func TestPreviewCognitionIntersectsDurableParent(t *testing.T) {
	for _, tc := range []struct {
		name     string
		parentOn bool
	}{{"parent_on", true}, {"parent_off", false}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			s := gapStore(t)
			for _, id := range []string{"p", "child", "root", "next"} {
				gapSession(t, s, id, "created", "")
			}
			if tc.parentOn {
				if err := s.EnsureMaintenanceState(ctx, "project", testPolicy, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			p, err := s.AdmitRun(ctx, "p", "parent-run", CognitionInherit, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err = s.BeginRun(ctx, "p", RunStart{RunID: p.RunID, Admission: &p}); err != nil {
				t.Fatal(err)
			}
			finish(t, s, "p", "completed")
			if !tc.parentOn {
				// The parent's executed posture is off; the global activation turns on only afterwards.
				if err := s.EnsureMaintenanceState(ctx, "project", testPolicy, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.AddRelation(ctx, Relation{ParentSessionID: "p", ChildSessionID: "child", Kind: "execution"}); err != nil {
				t.Fatal(err)
			}
			if err := s.SetCoreMetadataKey(ctx, "child", MetadataKeySubagent, json.RawMessage(`{"parentSessionId":"p","mode":"execution"}`)); err != nil {
				t.Fatal(err)
			}

			want := p.Enabled
			preview, err := s.PreviewCognition(ctx, "child")
			if err != nil || preview != want {
				t.Fatalf("preview of a related child before its first run = %t err=%v, want the parent's %t", preview, err, want)
			}
			launch, err := s.AdmitLaunch(ctx, "child", "child-run", CognitionInherit, nil, "p")
			if err != nil || launch.Enabled != preview {
				t.Fatalf("admission %t err=%v disagrees with the preview %t", launch.Enabled, err, preview)
			}
			root, err := s.PreviewCognition(ctx, "root")
			if err != nil || !root {
				t.Fatalf("an unstarted root preview = %t err=%v, want the global activation", root, err)
			}

			if _, err := s.RevokeSession(ctx, "p", "owner"); err != nil {
				t.Fatal(err)
			}
			if on, err := s.PreviewCognition(ctx, "child"); on || !errors.Is(err, ErrFenced) {
				t.Fatalf("preview under a revoked parent = %t err=%v, want false and ErrFenced", on, err)
			}
		})
	}

	t.Run("parent_deleted", func(t *testing.T) {
		ctx := context.Background()
		s := gapStore(t)
		for _, id := range []string{"p", "child"} {
			gapSession(t, s, id, "created", "")
		}
		if err := s.EnsureMaintenanceState(ctx, "project", testPolicy, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := s.AddRelation(ctx, Relation{ParentSessionID: "p", ChildSessionID: "child", Kind: "execution"}); err != nil {
			t.Fatal(err)
		}
		if err := s.SetCoreMetadataKey(ctx, "child", MetadataKeySubagent, json.RawMessage(`{"parentSessionId":"p","mode":"execution"}`)); err != nil {
			t.Fatal(err)
		}
		if err := s.Delete(ctx, "p"); err != nil {
			t.Fatal(err)
		}
		if on, err := s.PreviewCognition(ctx, "child"); on || !errors.Is(err, ErrRunAdmission) {
			t.Fatalf("preview with a deleted parent = %t err=%v, want false and ErrRunAdmission", on, err)
		}
	})

	t.Run("parent_never_started", func(t *testing.T) {
		ctx := context.Background()
		s := gapStore(t)
		for _, id := range []string{"q", "child"} {
			gapSession(t, s, id, "created", "")
		}
		if err := s.EnsureMaintenanceState(ctx, "project", testPolicy, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := s.AddRelation(ctx, Relation{ParentSessionID: "q", ChildSessionID: "child", Kind: "execution"}); err != nil {
			t.Fatal(err)
		}
		if err := s.SetCoreMetadataKey(ctx, "child", MetadataKeySubagent, json.RawMessage(`{"parentSessionId":"q","mode":"execution"}`)); err != nil {
			t.Fatal(err)
		}
		if on, err := s.PreviewCognition(ctx, "child"); on || err != nil {
			t.Fatalf("preview under a parent with no executed run = %t err=%v, want false with the global activation on", on, err)
		}
	})

	t.Run("marker_without_relation", func(t *testing.T) {
		ctx := context.Background()
		s := gapStore(t)
		gapSession(t, s, "orphan", "created", "")
		if err := s.EnsureMaintenanceState(ctx, "project", testPolicy, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := s.SetCoreMetadataKey(ctx, "orphan", MetadataKeySubagent, json.RawMessage(`{"parentSessionId":"p","mode":"execution"}`)); err != nil {
			t.Fatal(err)
		}
		if on, err := s.PreviewCognition(ctx, "orphan"); on || !errors.Is(err, ErrRunAdmission) {
			t.Fatalf("a marked child with no relation previewed %t err=%v, want false and ErrRunAdmission", on, err)
		}
	})
}
