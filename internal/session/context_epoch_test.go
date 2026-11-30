package session

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/edynasty/LumenCortex/protocol"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestContextEpochPinnedAcrossRetentionReopenAndReset(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	gapSession(t, s, "p", "created", "")
	row, err := s.LatestTaskState(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	base, err := s.PutTaskState(ctx, "p", TaskStateWrite{Base: row.Version, Reason: "user", JSON: json.RawMessage(`{"brief":"stable"}`)})
	if err != nil {
		t.Fatal(err)
	}
	r, _, err := s.BeginRun(ctx, "p", RunStart{RunID: "r"})
	if err != nil {
		t.Fatal(err)
	}
	owner := RunOwner{"p", "r", r.RunEpoch}
	v := base
	for i := range taskStateHistory + 2 {
		v, err = s.PutTaskState(ctx, "p", TaskStateWrite{Base: v, Reason: "user", JSON: json.RawMessage(fmt.Sprintf(`{"brief":"edit-%d"}`, i))})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.ContextBaseline(ctx, owner)
	if err != nil || b.Version != base || b.Brief != "stable" {
		t.Fatalf("missing pinned baseline %+v %v", b, err)
	}
	finish(t, s, "p", "completed")
	if _, err = s.PutTaskState(ctx, "p", TaskStateWrite{Base: v, Reason: "context_reset", JSON: json.RawMessage(`{"brief":"fresh","windowStartSeq":6}`)}); err != nil {
		t.Fatal(err)
	}
	r, _, err = s.BeginRun(ctx, "p", RunStart{RunID: "new"})
	if err != nil {
		t.Fatal(err)
	}
	b, err = s.ContextBaseline(ctx, RunOwner{"p", "new", r.RunEpoch})
	if err != nil || b.Brief != "fresh" || b.WindowStartSeq != 6 {
		t.Fatalf("reset %+v %v", b, err)
	}
}
func TestRecoveryNoticeCitesOnlySealedInspectorEvidence(t *testing.T) {
	ctx := context.Background()
	s, child := inspectorFixture(t)
	calls := 0
	r, err := s.InspectChild(ctx, "p", child, ChildInspectionCommand{CommandID: "inspection", RunID: "run1", RunEpoch: 1, ExecutionID: "witnessed-write"}, fixedObserver(&calls))
	if err != nil {
		t.Fatal(err)
	}
	// Inspect the sealed receipt on its owning child, independently of any new launch grant.
	conn, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Removal facts and uncertain effects belong in one bounded, body-free row.
	reserved := []string{"private input: do not project", strings.Repeat("s", 129), "read_file"}
	var expected []string
	for i := 0; i < 19; i++ {
		name := fmt.Sprintf("tool_%02d", i)
		reserved = append(reserved, name)
		if i < 16 {
			expected = append(expected, name)
		}
	}
	var start RunStart
	start.DescribeRecoveryTools(reserved, []protocol.ToolSpec{{Name: "read_file", Description: "private tool body"}})
	msg, ok, err := recoveryNotice(ctx, conn, child, start.removedTools)
	conn.Close()
	if err != nil || !ok {
		t.Fatalf("inspection projection %+v %v", msg, err)
	}
	_, body, _ := strings.Cut(msg.Content, "\n")
	var tools removedRecoveryTools
	if err := json.Unmarshal([]byte(body), &tools); err != nil || !slices.Equal(tools.Names, expected) || tools.Omitted != 5 || strings.Contains(body, "private") || strings.Contains(body, reserved[1]) {
		t.Fatalf("unsafe or incomplete tool-removal projection %q: %v", body, err)
	}
	for _, want := range []string{r.ExecutionID, r.CommandID, r.Observation, r.Decision} {
		if !strings.Contains(msg.Content, want) {
			t.Fatalf("missing %s in %s", want, msg.Content)
		}
	}
	if strings.Contains(msg.Content, r.ArgsDigest) || strings.Contains(msg.Content, r.CurrentDigest) {
		t.Fatal("notice exposed raw inspector evidence")
	}
	gapSession(t, s, "root", "running", "")
	settledFixtureRoot := execAdmission("root", "root-unknown", "root-request")
	admit(t, s, mainAdmission("root", "root-request"))
	if err := s.AdmitExecution(ctx, settledFixtureRoot); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reconcile(ctx, "root"); err != nil {
		t.Fatal(err)
	}
	row, _, err := s.BeginRun(ctx, "root", RunStart{RunID: "next"})
	if err != nil || !row.StartRecoveryNotice {
		t.Fatalf("root recovery %+v %v", row, err)
	}
	n := 0
	err = s.EachMessageFrom(ctx, "root", 0, func(m Message) error {
		var msg protocol.Message
		if err := json.Unmarshal(m.JSON, &msg); err != nil {
			return err
		}
		if msg.Origin == protocol.OriginRuntimeNotice {
			n++
			if !strings.Contains(msg.Content, "root-unknown") || strings.Contains(msg.Content, r.CommandID) {
				t.Fatal("notice did not isolate root unknowns from child evidence")
			}
			for _, bad := range []string{r.ArgsDigest, r.CurrentDigest, "files:1:", "from-model"} {
				if strings.Contains(msg.Content, bad) {
					t.Errorf("private evidence %q in notice", bad)
				}
			}
		}
		return nil
	})
	if err != nil || n != 1 {
		t.Fatalf("durable notices=%d err=%v", n, err)
	}
}
