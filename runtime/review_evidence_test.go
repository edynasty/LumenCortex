package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestReviewEvidenceRealWritesAndLiveTampering(t *testing.T) {
	workspace := t.TempDir()
	gitInit(t, workspace)
	e := openEngineAt(t, workspace)
	const target = "report@latest.json"
	const secret = "sk-1234567890abcdefghijklmnop"
	write := func(path, data string) error { return os.WriteFile(filepath.Join(workspace, path), []byte(data), 0600) }
	if err := write("preexisting.json", `{"unrelated":true}`); err != nil {
		t.Fatal(err)
	}
	h := newTestSession(t, e, "Return JSON only. Bearer "+secret)
	var snapshots []verify.RunEvidence
	p := &exitProvider{fn: func(ctx context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		switch n {
		case 1:
			return toolCalls(tc("one", "write_file", `{"path":"report@latest.json","content":"{\"step\":1}"}`)), nil
		case 2:
			return toolCalls(tc("two", "write_file", `{"path":"report@latest.json","content":"{\"token\":\"`+secret+`\"}"}`),
				tc("read", "read_file", `{"path":"preexisting.json"}`)), nil
		}
		row, err := e.store.Get(ctx, h.ID)
		if err != nil {
			return protocol.ProviderResponse{}, err
		}
		owner := session.RunOwner{SessionID: h.ID, RunID: row.CurrentRunID, Epoch: row.RunEpoch}
		original, err := os.ReadFile(filepath.Join(workspace, target))
		if err != nil {
			return protocol.ProviderResponse{}, err
		}
		for _, replacement := range []string{"", `{"changed":true}`, `broken`, string(original)} {
			if replacement != "" {
				if err := write(target, replacement); err != nil {
					return protocol.ProviderResponse{}, err
				}
			}
			facts, err := e.reviewEvidence(ctx, owner)
			if err != nil {
				return protocol.ProviderResponse{}, err
			}
			snapshots = append(snapshots, facts)
		}
		return finalResponse("Saved."), nil
	}}
	delivery := &DeliveryContract{Files: []DeliveryFile{{Path: target, Changed: true}, {Path: "preexisting.json"}}}
	result, err := e.runAgentWith(t.Context(), h.ID, p, AgentOptions{Policy: "full", MaxSteps: 4, Delivery: delivery})
	if err != nil || result.Status != "completed" || len(snapshots) != 4 {
		t.Fatalf("run=%s snapshots=%d err=%v", result.Status, len(snapshots), err)
	}
	for i, facts := range snapshots {
		if len(facts.Executions) != 2 || len(facts.Artifacts) != 1 || len(facts.Constraints) != 1 || !strings.HasPrefix(facts.Constraints[0].ID, "user:") || !strings.Contains(facts.Constraints[0].Text, "Return JSON only") {
			t.Fatalf("unexpected review attribution at %d", i)
		}
		f := facts.Artifacts[0]
		if f.Path != target || f.ExecutionID != facts.Executions[0].ID || !f.Exists || !strings.Contains(f.Diff, "post=") || !strings.Contains(f.Diff, "lines=1") || f.ID != snapshots[0].Artifacts[0].ID {
			t.Fatalf("unexpected latest post-image at %d: %+v", i, f)
		}
		valid := i == 0 || i == 3
		if f.Verified != valid || facts.Partial == valid || (f.Structure == "invalid_json") != (i == 2) || (!valid && (len(facts.Gaps) != 1 || facts.Gaps[0].Kind != "invalid_artifact" || facts.Gaps[0].Ref != target)) {
			t.Fatalf("tamper detection %d: %+v partial=%v gaps=%+v", i, f, facts.Partial, facts.Gaps)
		}
		raw, err := json.Marshal(facts)
		if err != nil || strings.Contains(string(raw), "12345678") || strings.Contains(string(raw), "preexisting") || strings.Contains(string(raw), h.ID) {
			t.Fatal("private payload or pre-existing dirt in review")
		}
	}
}

func TestReviewEvidenceRequiresWorkspaceContentDelta(t *testing.T) {
	useChecks(t, `{"check":{"kind":"test","command":"test -s staged.txt"}}`)
	e, root := gitEngine(t)
	for _, path := range []string{"touched.txt", "staged.txt"} {
		if err := os.WriteFile(filepath.Join(root, path), []byte("preexisting\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	approveChecks(t, e)
	h := newTestSession(t, e, "Stage the existing file.")
	p := &notebookProvider{responses: []protocol.ProviderResponse{
		toolCallResponse("metadata", "bash", `{"command":"touch -t 200001010000 touched.txt && git add staged.txt"}`),
		finalResponse("Done."),
	}}
	result, err := e.runAgentWith(t.Context(), h.ID, p, AgentOptions{Policy: "full", MaxSteps: 3, Verification: &VerificationOptions{Review: true}})
	if err != nil || !result.Outcome.TaskCompleted || !result.Outcome.VerificationPassed || result.Outcome.DeliverySucceeded {
		t.Fatalf("metadata-only work received a delivery receipt or lost the check: %+v err=%v", result.Outcome, err)
	}
	executions, edges := readProvenance(t, e, h.ID)
	if len(executions) != 1 || executions[0].Coverage.String != "complete" || executions[0].Pre == executions[0].Post || len(edges) != 2 || edges[0].Lineage != 1 || edges[1].Lineage != 1 {
		t.Fatalf("metadata changes lost mutation accounting: %+v %+v", executions, edges)
	}
}

func TestReviewEvidenceMatchesRawCRLFPostImages(t *testing.T) {
	e, root := gitEngine(t)
	if err := os.WriteFile(filepath.Join(root, ".gitattributes"), []byte("*.txt text eol=crlf\n"), 0600); err != nil {
		t.Fatal(err)
	}
	h := newTestSession(t, e, "Save both reports.")
	var original, replaced verify.RunEvidence
	p := &exitProvider{fn: func(ctx context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		switch n {
		case 1:
			return toolCalls(tc("write", "write_file", `{"path":"report.txt","content":"first\r\n"}`)), nil
		case 2:
			return toolCalls(tc("shell", "bash", `{"command":"printf 'second\\r\\n' > other.txt && git add report.txt"}`)), nil
		}
		row, err := e.store.Get(ctx, h.ID)
		if err != nil {
			return protocol.ProviderResponse{}, err
		}
		owner := session.RunOwner{SessionID: h.ID, RunID: row.CurrentRunID, Epoch: row.RunEpoch}
		original, err = e.reviewEvidence(ctx, owner)
		if err != nil {
			return protocol.ProviderResponse{}, err
		}
		// Git's normalized blob would still match. The original bytes must not.
		if err := os.WriteFile(filepath.Join(root, "other.txt"), []byte("second\n"), 0600); err != nil {
			return protocol.ProviderResponse{}, err
		}
		replaced, err = e.reviewEvidence(ctx, owner)
		return finalResponse("Done."), err
	}}
	result, err := e.runAgentWith(t.Context(), h.ID, p, AgentOptions{Policy: "full", MaxSteps: 4})
	if err != nil || result.Status != "completed" || original.Partial || len(original.Executions) != 2 || len(original.Artifacts) != 2 || len(replaced.Artifacts) != 2 {
		t.Fatalf("CRLF evidence: original=%+v replaced=%+v err=%v", original, replaced, err)
	}
	for i, fact := range original.Artifacts {
		if !fact.Verified || replaced.Artifacts[i].Verified != (fact.Path == "report.txt") || (fact.Path == "report.txt" && fact.ExecutionID != original.Executions[1].ID) {
			t.Fatalf("wrong bytes or staged-only attribution: %+v -> %+v", fact, replaced.Artifacts[i])
		}
	}
}

func TestReviewEvidenceResumesChangedContract(t *testing.T) {
	e, root := gitEngine(t)
	ctx := t.Context()
	path := filepath.Join(root, "report.json")
	if err := os.WriteFile(path, []byte(`{"v":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	h := newTestSession(t, e, "Update the report.")
	contract := &DeliveryContract{Files: []DeliveryFile{{Path: "report.json", Changed: true}}}
	first, err := e.runAgentWith(ctx, h.ID, &notebookProvider{responses: []protocol.ProviderResponse{
		toolCallResponse("once", "bash", `{"command":"printf '{\"v\":2}' > report.json"}`),
	}}, AgentOptions{Policy: "full", Delivery: contract, MaxSteps: 1})
	if err == nil || first.Status != "interrupted" {
		t.Fatalf("expected interruption after the write: %+v %v", first, err)
	}
	var reviewed bool
	reviewer := &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		var payload reviewPayload
		if err := json.Unmarshal([]byte(req.Messages[1].Content), &payload); err != nil {
			return protocol.ProviderResponse{}, err
		}
		reviewed = !payload.Facts.Partial && len(payload.Facts.Gaps) == 0 && len(payload.Facts.Artifacts) == 0 && len(payload.Facts.Executions) == 0
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: `{"passed":true,"findings":[]}`}}, nil
	}}
	second, err := e.runAgentWith(ctx, h.ID, completingProvider("Done."), AgentOptions{Policy: "full", MaxSteps: 2,
		Review: &ReviewOptions{Enabled: true, Model: bind(e, reviewer)}, Verification: &VerificationOptions{RequireIndependent: true}})
	if err != nil || !reviewed || second.Delivery == nil || second.Delivery.Status != DeliveryVerified || !second.Outcome.VerificationPassed {
		t.Fatalf("resume borrowed an execution or rejected the original delta: reviewed=%t result=%+v err=%v", reviewed, second, err)
	}
	// Returning to the saved bytes must invalidate the change, even though
	// the file still exists and remains well-formed JSON.
	if err := os.WriteFile(path, []byte(`{"v":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	row, _, err := e.store.BeginRun(ctx, h.ID, session.RunStart{RunID: "reverted"})
	if err != nil {
		t.Fatal(err)
	}
	owner := session.RunOwner{SessionID: h.ID, RunID: row.CurrentRunID, Epoch: row.RunEpoch}
	facts, err := e.reviewEvidence(ctx, owner)
	if err != nil || len(facts.Artifacts) != 0 || len(facts.Gaps) != 1 || facts.Gaps[0].Kind != "invalid_artifact" || facts.Gaps[0].Ref != "report.json" {
		t.Fatalf("unchanged baseline accepted: %+v err=%v", facts, err)
	}
}

func TestReviewEvidenceMasksBeforeClippingAndCapsIO(t *testing.T) {
	ctx, e := t.Context(), openTestEngine(t)
	h := newTestSession(t, e, "test")
	const credential = "sk-1234567890abcdefghijklmnop"
	// The transport cut would leave a recognizable credential prefix too
	// short for MaskSecrets, if applied in the wrong order.
	prompt := strings.Repeat("a", reviewInputBytes-13) + " " + credential + strings.Repeat("中", 100)
	start, _, err := e.store.BeginRun(ctx, h.ID, session.RunStart{RunID: "bounded", Input: &protocol.Message{Role: "user", Content: prompt}})
	if err != nil {
		t.Fatal(err)
	}
	owner := session.RunOwner{SessionID: h.ID, RunID: "bounded", Epoch: start.RunEpoch}
	var last int64
	for i, body := range []string{"password=hunter2\n-----BEGIN PRIVATE KEY-----\nprotected", strings.Repeat("x", session.MaxSteerBytes), "tail"} {
		m, err := e.store.QueueSteerMessage(ctx, h.ID, owner.RunID, strconv.Itoa(i), body)
		if err != nil {
			t.Fatal(err)
		}
		last, err = e.store.PersistSteer(ctx, owner, m)
		if err != nil {
			t.Fatal(err)
		}
	}
	first := int64(0)
	if _, err := e.store.AdmitRequest(ctx, session.RequestAdmission{SessionID: h.ID, RunID: owner.RunID, RequestID: "accepted", Purpose: session.PurposeMain, FirstSeq: &first, LastSeq: &last, LineageComplete: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.AppendAnsweredForRun(ctx, owner, "accepted", protocol.Message{Role: "assistant", Content: "assistant-only"}, "display-only", nil); err != nil {
		t.Fatal(err)
	}
	facts, err := e.reviewEvidence(ctx, owner)
	if err != nil || !facts.Partial || len(facts.Constraints) < 2 || !strings.HasPrefix(facts.Constraints[1].ID, "steer:") {
		t.Fatalf("review partial=%v constraints=%d err=%v", facts.Partial, len(facts.Constraints), err)
	}
	var total int
	for _, c := range facts.Constraints {
		total += len(c.Text)
		if len(c.Text) > reviewInputBytes || !utf8.ValidString(c.Text) || strings.Contains(c.Text, "1234") || strings.Contains(c.Text, "hunter2") || strings.Contains(c.Text, "protected") || strings.Contains(c.Text, "-only") {
			t.Fatal("unsafe text or clipped credential in review input")
		}
	}
	if total > reviewConstraintBytes {
		t.Fatalf("constraint bytes=%d", total)
	}
	root, err := os.OpenRoot(e.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	file, err := root.Create("large")
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(file.Truncate(repository.MaxBlobFileBytes+1), file.Close()); err != nil {
		t.Fatal(err)
	}
	left := reviewReadBytes
	if got := inspectReviewFile(root, "large", &left); got.valid || !got.exists || left != reviewReadBytes {
		t.Fatalf("large file accepted or read: %+v remaining=%d", got, left)
	}
	if got := inspectReviewFile(root, "removed", &left); !got.valid || got.exists || got.blob != "-" {
		t.Fatalf("absence not attested: %+v", got)
	}
	if err := root.WriteFile("removed", []byte("restored"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := inspectReviewFile(root, "removed", &left); !got.exists || got.blob == "-" {
		t.Fatalf("recreated file counted as absent: %+v", got)
	}
}

func TestReviewEvidenceBoundedDiffAndDeletion(t *testing.T) {
	ctx, e := t.Context(), openTestEngine(t)
	h := newTestSession(t, e, "Record observed changes only.")
	start, _, err := e.store.BeginRun(ctx, h.ID, session.RunStart{RunID: "bounded-files"})
	if err != nil {
		t.Fatal(err)
	}
	owner := session.RunOwner{SessionID: h.ID, RunID: start.CurrentRunID, Epoch: start.RunEpoch}
	first := int64(0)
	if _, err := e.store.AdmitRequest(ctx, session.RequestAdmission{SessionID: h.ID, RunID: owner.RunID, RequestID: "edit", Purpose: session.PurposeMain, FirstSeq: &first, LastSeq: &first, LineageComplete: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.AppendAnsweredForRun(ctx, owner, "edit", protocol.Message{Role: "assistant", Content: "accepted"}, "", nil); err != nil {
		t.Fatal(err)
	}
	const id = "sk-1234567890abcdefghijklmnop"
	x := session.ExecutionAdmission{SessionID: h.ID, RunID: owner.RunID, ExecutionID: id, RequestID: "edit", ToolName: "bash", ArgsDigest: "sha256:" + strings.Repeat("a", 64), PreRef: "ws:before"}
	if err := e.store.AdmitExecution(ctx, x); err != nil {
		t.Fatal(err)
	}
	const helloBlob = "ce013625030ba8dba906f756967f9e9ca394464a" // Git blob for "hello\n".
	edges := make([]session.DerivedEdge, 64)
	for i := range edges {
		path, blob := "entry-"+strconv.Itoa(i), helloBlob
		digest := "sha256:5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03"
		if i == 0 {
			path, blob, digest = "removed", "-", "-"
		} else {
			if i == 1 {
				path = strings.Repeat("a", 182) + "-" + id
			}
			if err := os.WriteFile(filepath.Join(e.workspace, path), []byte("hello\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		edges[i] = session.DerivedEdge{Kind: "file", TargetRef: path + "@" + blob, DerivedFrom: session.FileContentRef(digest, true), SourceKind: session.SourceRequest, SourceRef: "edit", OriginClass: session.OriginAgentGen, LineageComplete: true}
	}
	if _, err := e.store.SettleExecution(ctx, h.ID, session.ExecutionResult{ExecutionID: id, Outcome: session.OutcomeComplete, Coverage: session.CoverageComplete, PostRef: "ws:after"}, nil, edges...); err != nil {
		t.Fatal(err)
	}
	facts, err := e.reviewEvidence(ctx, owner)
	if err != nil || len(facts.Artifacts) != len(edges) || !facts.Partial {
		t.Fatalf("bounded files=%d partial=%v err=%v", len(facts.Artifacts), facts.Partial, err)
	}
	total, deleted := 0, 0
	for _, fact := range facts.Artifacts {
		total += len(fact.Diff)
		if !fact.Verified || len(fact.Diff) > 128 || !strings.Contains(fact.Diff, "status=") || strings.Contains(fact.Path, "1234") || fact.ExecutionID == id {
			t.Fatalf("invalid or unsafe fact for %s", fact.ID)
		}
		if fact.Change == "deleted" && !fact.Exists && fact.Path == "removed" {
			deleted++
		}
	}
	if deleted != 1 || total > reviewDiffBytes {
		t.Fatalf("deletions=%d diff bytes=%d", deleted, total)
	}
}

func TestReviewEvidenceRefusesExternalSymlinks(t *testing.T) {
	workspace, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("not inside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	left := reviewReadBytes
	for _, path := range []string{"link", "link/secret", "link/nonexistent"} {
		if got := inspectReviewFile(root, path, &left); got.valid || got.blob == "-" || left != reviewReadBytes {
			t.Fatalf("external path observed or counted as deletion: %s %+v", path, got)
		}
	}
}
