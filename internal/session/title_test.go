package session

import (
	"testing"
	"time"
)

func TestTitleCASPreservesMetadataAndRejectsStaleIdentity(t *testing.T) {
	s := openMetadataStore(t, `{"ui":{"pinned":true,"future":"kept"},"other":true}`)
	ctx := t.Context()
	v, err := s.Get(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := s.SetTitleIfAbsent(ctx, v.ID, v.CreatedAt.Add(time.Second), "stale"); err != nil || changed {
		t.Fatalf("wrong incarnation accepted: %v %v", changed, err)
	}
	if changed, err := s.SetTitleIfAbsent(ctx, v.ID, v.CreatedAt, "first"); err != nil || !changed {
		t.Fatalf("set title: %v %v", changed, err)
	}
	if changed, err := s.SetTitleIfAbsent(ctx, v.ID, v.CreatedAt, "late"); err != nil || changed {
		t.Fatalf("overwrote title: %v %v", changed, err)
	}
	meta := metadataOf(t, s)
	ui := meta["ui"].(map[string]any)
	if ui["title"] != "first" || ui["future"] != "kept" || ui["pinned"] != true || meta["other"] != true {
		t.Fatal(meta)
	}
}

func TestTitleRecoveryRespectsLiveOwner(t *testing.T) {
	s := openMetadataStore(t, "{}")
	ctx := t.Context()
	lock, err := s.AcquireTitle("s")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	if _, err := s.AdmitRequest(ctx, RequestAdmission{SessionID: "s", RequestID: "title-test", Purpose: PurposeTitle}); err != nil {
		t.Fatal(err)
	}
	for _, state := range []RequestState{RequestAdmitted, RequestUnknown} {
		if _, err := s.Reconcile(ctx, "s"); err != nil {
			t.Fatal(err)
		}
		states, err := s.RequestStates(ctx, []string{"title-test"})
		if err != nil || states["title-test"] != state {
			t.Fatalf("want %s: %v %v", state, states, err)
		}
		if err := lock.Release(); err != nil {
			t.Fatal(err)
		}
	}
}
