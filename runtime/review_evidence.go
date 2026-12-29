package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/verify"
)

const (
	reviewDiffBytes       = 8 << 10
	reviewConstraintBytes = 8 << 10
	reviewInputBytes      = 4 << 10
	reviewReadBytes       = 16 << 20
)

// MaskEventText applies MaskSecrets plus the credential assignment and CLI
// option rules. Refuse even an unterminated PEM before any byte cut.
var reviewPrivateKey = regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)

func reviewMask(s string) string {
	if reviewPrivateKey.MatchString(s) {
		return diag.Redacted
	}
	return diag.MaskEventText(s)
}

func reviewLocator(owner session.RunOwner, kind, key string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%d\x00%s\x00%s", owner.SessionID, owner.RunID, owner.Epoch, kind, key)
	return kind + ":" + hex.EncodeToString(h.Sum(nil)[:12])
}

// reviewEvidence projects the ledger, never the proposed answer, tool arguments
// or an inventory of pre-existing dirt. Only the latest committed edge per path
// can attest the current image, even when it supersedes a successful write.
func (e *Engine) reviewEvidence(ctx context.Context, owner session.RunOwner) (verify.RunEvidence, error) {
	records, err := e.store.ReadReviewRecords(ctx, owner)
	if err != nil {
		return verify.RunEvidence{}, err
	}
	out := verify.RunEvidence{Partial: records.Partial}
	remaining := reviewConstraintBytes
	for _, input := range records.Inputs {
		kind := "user"
		if input.Steer {
			kind = "steer"
		}
		text := reviewMask(input.Text)
		visible := truncateUTF8(text, min(remaining, reviewInputBytes))
		if visible != text || visible == "" || visible == diag.Redacted {
			out.Partial = true
		}
		if visible != "" {
			out.Constraints = append(out.Constraints, verify.Constraint{ID: reviewLocator(owner, kind, strconv.FormatInt(input.Seq, 10)), Text: visible})
			remaining -= len(visible)
		}
	}
	executions := make(map[string]*session.ExecutionRecord, len(records.Executions))
	for i := range records.Executions {
		x := &records.Executions[i]
		executions[x.ExecutionID] = x
		out.Executions = append(out.Executions, verify.ExecutionFact{
			ID: reviewLocator(owner, "exec", x.ExecutionID), Tool: reviewMask(x.ToolName),
			Outcome: string(x.Outcome), Coverage: string(x.Coverage),
		})
		// Admission-only tools need no workspace observation. A lost or cut
		// snapshot on a tool that did need one is not an empty diff.
		if x.Outcome == session.OutcomeAdmitted || x.Outcome == session.OutcomeUnknown || x.Coverage == session.CoveragePartial ||
			x.PreUnavailable || (x.Coverage == session.CoverageComplete && !x.LineageComplete) ||
			(x.PreRef != "" && x.Coverage != session.CoverageComplete) {
			out.Partial = true
		}
	}
	if len(records.Files) == 0 && len(records.Delivery) == 0 {
		return out, ctx.Err()
	}
	workspace, err := e.agentWorkspace(ctx, owner.SessionID)
	if err != nil {
		return verify.RunEvidence{}, err
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return verify.RunEvidence{}, errors.New("review workspace unavailable")
	}
	defer root.Close()
	readLeft, diffLeft := reviewReadBytes, reviewDiffBytes
	latest := make(map[string]reviewImage, len(records.Files))
	for _, edge := range records.Files {
		if err := ctx.Err(); err != nil {
			return verify.RunEvidence{}, err
		}
		at := strings.LastIndexByte(edge.TargetRef, '@')
		if at < 1 {
			out.Partial = true
			continue
		}
		path, blob := edge.TargetRef[:at], edge.TargetRef[at+1:]
		image, seen := latest[path]
		if seen && !image.metadataOnly {
			continue
		}
		x := executions[edge.ExecutionID]
		if x == nil || !reviewPath(path) || !reviewBlobID(blob) {
			latest[path] = reviewImage{}
			out.Partial = true
			continue
		}
		if !seen {
			image = inspectReviewFile(root, path, &readLeft)
		}
		change := "changed"
		if blob == repository.BlobAbsent {
			change = "deleted"
		}
		// A file-tier snapshot may have seen a competing writer. Its causal
		// seal must positively bind the witnessed change to the edit receipt.
		complete := edge.Complete && x.LineageComplete && x.Outcome == session.OutcomeComplete && x.Coverage == session.CoverageComplete &&
			(!strings.HasPrefix(x.PostRef, "files:") || strings.HasSuffix(x.PostRef, ";cm=proven"))
		// A status-only observation is not a new artifact, nor does it
		// supersede a real write to the very same bytes. Unknown or stale
		// observations must still block fallback to an earlier writer.
		matches := edge.ContentDigest != "" && edge.ContentDigest == image.blob && image.exists == (blob != repository.BlobAbsent)
		image.metadataOnly = complete && matches && !edge.Changed
		if image.metadataOnly {
			latest[path] = image
			continue
		}
		masked := reviewMask(path)
		// A post-image count is not a +/- count: the ledger records IDs, not
		// the original file bytes. Never synthesize a baseline from HEAD.
		diff := diag.MaskSecrets(fmt.Sprintf("status=%s post=%s live=%s bytes=%d lines=%d", change, truncateUTF8(edge.ContentDigest, 16), truncateUTF8(image.blob, 16), image.size, image.lines))
		fact := verify.ArtifactFact{
			ID: reviewLocator(owner, "file", edge.ExecutionID+"\x00"+edge.TargetRef), ExecutionID: reviewLocator(owner, "exec", edge.ExecutionID),
			Path: truncateUTF8(masked, 192), Change: change, Exists: image.exists, Structure: image.structure,
			Verified: complete && edge.Changed && matches && image.valid, Diff: truncateUTF8(diff, min(128, diffLeft)),
		}
		if !complete || edge.ContentDigest == "" || image.structure == "unavailable" || fact.Path != path || fact.Diff != diff {
			out.Partial = true
		}
		diffLeft -= len(fact.Diff)
		image.valid = fact.Verified
		latest[path] = image
		out.Artifacts = append(out.Artifacts, fact)
	}
	// A declared file may legitimately predate this run. Check its shape and
	// existence without turning that observation into a write or a delivery
	// verdict. A resume must compare the original native baseline; it must
	// neither demand a second write nor borrow the predecessor's execution.
	for _, req := range records.Delivery {
		if err := ctx.Err(); err != nil {
			return verify.RunEvidence{}, err
		}
		image, observed := latest[req.Path]
		if !observed && reviewPath(req.Path) {
			image = inspectReviewFile(root, req.Path, &readLeft)
		}
		valid := image.valid && image.exists != req.Absent
		if req.Changed {
			valid = valid && req.Baseline != nil && *req.Baseline != image.snapshot
		}
		if !valid {
			out.Partial = true
			out.Gaps = append(out.Gaps, verify.Gap{Kind: "invalid_artifact", Ref: truncateUTF8(reviewMask(req.Path), 96)})
		}
	}
	return out, ctx.Err()
}

func reviewPath(path string) bool {
	if !fs.ValidPath(path) || path == "." || !filepath.IsLocal(path) || strings.ContainsAny(path, "\\:\x00") {
		return false
	}
	for part := range strings.SplitSeq(path, "/") {
		if strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}

func reviewBlobID(blob string) bool {
	if blob == repository.BlobAbsent {
		return true
	}
	if len(blob) != 40 && len(blob) != 64 {
		return false
	}
	for _, c := range blob {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

type reviewImage struct {
	structure, blob string
	exists, valid   bool
	size, lines     int
	snapshot        DeliverySnapshot
	metadataOnly    bool
}

func inspectReviewFile(root *os.Root, path string, remaining *int) reviewImage {
	image := reviewImage{structure: "unavailable", blob: "unavailable", size: -1, lines: -1}
	name := filepath.FromSlash(path)
	before, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return reviewImage{structure: "absent", blob: repository.BlobAbsent, valid: true}
	}
	if err != nil {
		return image
	}
	image.exists = true
	if !before.Mode().IsRegular() || before.Size() > repository.MaxBlobFileBytes || before.Size()+1 > int64(*remaining) {
		return image
	}
	f, err := root.Open(name)
	if err != nil {
		return image
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(before, opened) || opened.Size() != before.Size() {
		return image
	}
	// One extra byte detects growth without allowing a racing writer to make
	// this read unbounded. Reject replacement, shrinkage and concurrent edits.
	data := make([]byte, int(opened.Size())+1)
	*remaining -= len(data)
	n, err := io.ReadFull(f, data)
	if n != len(data)-1 || (err != io.EOF && err != io.ErrUnexpectedEOF) {
		return image
	}
	after, err := root.Lstat(name)
	if err != nil || !os.SameFile(opened, after) || after.Size() != opened.Size() || after.Mode() != opened.Mode() || !after.ModTime().Equal(opened.ModTime()) {
		return image
	}
	data = data[:n]
	image.structure, image.valid = reviewStructure(path, data)
	image.size, image.lines = n, bytes.Count(data, []byte{'\n'})
	if n > 0 && data[n-1] != '\n' {
		image.lines++
	}
	// Git may normalize text (e.g. eol=crlf). Compare the raw post-image
	// captured alongside the canonical Git ref without invoking any filters.
	sum := sha256.Sum256(data)
	image.snapshot = DeliverySnapshot{Exists: true, Kind: "regular", Mode: uint32(opened.Mode()), Size: int64(n), SHA256: hex.EncodeToString(sum[:])}
	image.blob = "sha256:" + image.snapshot.SHA256
	return image
}

func reviewStructure(path string, data []byte) (string, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		if !utf8.Valid(data) || !json.Valid(data) {
			return "invalid_json", false
		}
		return "json", true
	case ".jsonl", ".ndjson":
		for line := range bytes.SplitSeq(bytes.TrimSuffix(data, []byte{'\n'}), []byte{'\n'}) {
			if !utf8.Valid(line) || !json.Valid(line) {
				return "invalid_jsonl", false
			}
		}
		return "jsonl", true
	case ".go":
		// Bound parser allocations separately from the raw digest budget.
		if len(data) > 512<<10 {
			return "unavailable", false
		}
		if _, err := parser.ParseFile(token.NewFileSet(), path, data, parser.SkipObjectResolution); err != nil {
			return "invalid_go", false
		}
		return "go", true
	default:
		return "regular", true
	}
}
