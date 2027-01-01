package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

// Side-effect tools are admitted before they run (ADR-0018, plan T1-S4). The loop takes the pre-state
// outside any transaction, records the execution with Store.AdmitExecution, runs the tool only after
// that returned nil, takes the post-state outside any transaction, and commits the tool row, the post
// record and the derived edges with Store.CommitToolResult. The command tool's call, stopped by the run's
// cancellation or deadline, is committed that way before the run ends, settled outcome_unknown; an
// execution that never reaches a commit (any other tool's cancelled call, a crash, a failed write) stays
// admitted until Reconcile makes it outcome_unknown. It is never run again.

// Snapshots take the pre- and post-state of side-effect tools in the run's workspace. They only read.
// *repository.Service implements it.
type Snapshots interface {
	SnapshotFiles(ctx context.Context, paths []string) (repository.FilesSnapshot, error)
	SnapshotWorkspace(ctx context.Context) repository.WorkspaceSnapshot
}

// executionTier is how much a tool call records before it runs (plan T1-S4, frozen).
type executionTier int

const (
	// tierNone: local read-only tools and the in-memory Task State tools. No transaction before the
	// call; the result commit and the next request admission re-check the fences.
	tierNone executionTier = iota
	// tierAdmit: an admission without pre-state. MCP tools whose effective permission is not exec (the
	// arguments leave the process), start_task and spawn_subagent (they derive another session).
	tierAdmit
	// tierFiles: admission with the blobs of the target paths, and those blobs again afterwards.
	tierFiles
	// tierWorkspace: admission with a bounded work tree status and HEAD, and both again afterwards.
	// shell and exec-level MCP tools.
	tierWorkspace
)

const toolSpawnSubagent = "spawn_subagent"
const toolResumeSubagent = "resume_subagent"

// executionTierOf classifies a call by name and, for an MCP tool, by the effective permission its spec
// carries: the server annotation or the user override resolved at step admission (ADR-0013); an MCP
// tool without one is exec.
func executionTierOf(name string, specs []protocol.ToolSpec) executionTier {
	switch name {
	case "write_file", "replace_in_file", "apply_patch", "edit_lines":
		return tierFiles
	case protocol.ToolBash:
		return tierWorkspace
	case "lsp_rename", "edit_go":
		// A rename or a structural Go edit writes files the call's arguments do not name (the language
		// server chooses them; a package rename reaches sibling files), so the whole work tree is
		// snapshotted, as for shell.
		return tierWorkspace
	case "eval_artifact":
		// An export writes a kernel artifact into the session workspace at a path the call names
		// (import and copy only read it). The workspace snapshot is taken whole because the action
		// and its path are one argument set: a pre/post pair that shows no change is complete, and a
		// real export keeps its file edges, so a check-definition write still invalidates approval.
		return tierWorkspace
	case "eval", "eval_create", "eval_control", "eval_runtimes", "eval_sessions":
		// The kernel's own directory is private to the runtime, not the session workspace: the call
		// records no workspace pre/post snapshot. Its spec still reports MutatesWorkspace, which the
		// loop uses to reopen the thread and to retire a closed check episode.
		return tierNone
	case toolProbe, "run_pinned_checks", "notebook_update", "job_extend", toolset.ToolShowCard, toolset.ToolProposeRoutine,
		toolset.ToolWorkspaceList, toolset.ToolWorkspaceOrderDerive, toolset.ToolWorkspaceDispatch, toolset.ToolWorkspaceSteer, toolset.ToolWorkspaceCancel, toolset.ToolReportContractDrift:
		// A durable state change or a live process lease must not be retried
		// after an interrupted result commit. Neither writes workspace files.
		return tierAdmit
	case toolStartTask, toolSpawnSubagent, toolResumeSubagent:
		return tierAdmit
	}
	if strings.HasPrefix(name, "debug_") {
		// Debugger tools launch, step, or evaluate inside a live debuggee process that can mutate
		// arbitrary workspace files (including Git-ignored outputs) without an editing.CommitReceipt.
		return tierWorkspace
	}
	if !strings.HasPrefix(name, "mcp__") {
		return tierNone
	}
	for _, spec := range specs {
		if spec.Name == name {
			if spec.Permission == "read" || spec.Permission == "write" {
				return tierAdmit
			}
			return tierWorkspace
		}
	}
	return tierWorkspace
}

// fileTargets are the paths a file tool's arguments name. Arguments the tool would refuse may name
// none; such a call changes nothing.
func fileTargets(name string, args map[string]any) []string {
	switch name {
	case "write_file", "replace_in_file", "edit_lines":
		if p, ok := args["path"].(string); ok {
			return []string{p}
		}
	case "apply_patch":
		var out []string
		patches, _ := args["patches"].([]any)
		for _, item := range patches {
			if m, ok := item.(map[string]any); ok {
				if p, ok := m["path"].(string); ok {
					out = append(out, p)
				}
			}
		}
		return out
	}
	return nil
}

// commitRecorder holds the private CommitReceipt captured for one ExecutionID (ADR-0024 §4.6).
type commitRecorder struct {
	mu      sync.Mutex
	has     bool
	receipt editing.CommitReceipt
}

func (c *commitRecorder) record(r editing.CommitReceipt) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.has = true
	c.receipt = r
}

func (c *commitRecorder) Receipt() (editing.CommitReceipt, bool) {
	if c == nil {
		return editing.CommitReceipt{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.receipt, c.has
}

// fileHasKnownEffects reports whether LC has actual evidence that this path may hold LC bytes: a
// destination or handle write, a known in-place partial, an uncertain publication, or a historical
// rollback state. An external modification is only an LC effect when LC also wrote or published the
// path; a clean compare-and-swap conflict has no effect and must not be counted as dirty (ADR-0024 R7).
func fileHasKnownEffects(f editing.FileCommitReceipt) bool {
	if f.Wrote || f.Published {
		return true
	}
	switch f.PublishState {
	case editing.PublishPartial, editing.PublishUncertain,
		editing.PublishRolledBack, editing.PublishRollbackFailed,
		editing.PublishSucceededWithPostError:
		return true
	}
	return false
}

func receiptHasDirtyOrUncommittedPublish(r editing.CommitReceipt) bool {
	if r.DirtyFailure {
		return true
	}
	if r.Committed {
		return false
	}
	for _, f := range r.Files {
		if fileHasKnownEffects(f) {
			return true
		}
	}
	return false
}

const (
	maxPreservedToolErrorBytes = 8192
	maxNestedPartialNotes      = 8
	maxNestedPartialNoteBytes  = 512
	maxNestedPartialFiles      = 8
)

func truncateAgentUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	const ellipsis = "…"
	if maxBytes <= len(ellipsis) {
		cut := maxBytes
		for cut > 0 && !utf8.ValidString(s[:cut]) {
			cut--
		}
		return s[:cut]
	}
	limit := maxBytes - len(ellipsis)
	cut := 0
	for i := range s {
		if i > limit {
			break
		}
		cut = i
	}
	for cut > 0 && !utf8.ValidString(s[:cut]) {
		cut--
	}
	return s[:cut] + ellipsis
}

// Bulk compaction must not discard provenance or commit state. If these fields
// alone exceed the display budget, report overflow explicitly.
var protectedToolResultKeys = map[string]bool{
	"sourceSessions":       true,
	"applicationId":        true,
	"adoptionId":           true,
	"nodeId":               true,
	"experienceId":         true,
	"sessionId":            true,
	"id":                   true,
	"withdrawn":            true,
	"session":              true,
	"node":                 true,
	"messages":             true,
	"children":             true,
	"evidence":             true,
	"hits":                 true,
	"sources":              true,
	"maintenanceSessionId": true,
	"candidates":           true,
	"state":                true,
	"ok":                   true,
	"error":                true,
	"code":                 true,
	"commitState":          true,
	"dirtyFailure":         true,
	"partialPublication":   true,
	"path":                 true,
	"hint":                 true,
}

func cloneRawJSONMap(src map[string]json.RawMessage) map[string]json.RawMessage {
	dst := make(map[string]json.RawMessage, len(src)+4)
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func marshalJSONValue(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}

// compactJSONObjectToBudget removes only non-protected bulk fields (largest first) and bounds any
// oversized "error" string so the serialized JSON object stays valid and <= maxBytes whenever
// protected provenance/identifier fields themselves fit within maxBytes (ADR-0024 R5-02).
func compactJSONObjectToBudget(base map[string]json.RawMessage, maxBytes int) (map[string]json.RawMessage, bool, bool) {
	working := cloneRawJSONMap(base)
	type candidateKey struct {
		key  string
		size int
	}
	var dropOrder []candidateKey
	for k, v := range working {
		if protectedToolResultKeys[k] ||
			k == "nestedPartialPublications" ||
			k == "nestedPartialPublicationsOmitted" ||
			k == "nestedPartialPublicationsTruncated" ||
			k == "truncated" ||
			k == "omittedFields" {
			continue
		}
		dropOrder = append(dropOrder, candidateKey{key: k, size: len(v)})
	}
	sort.Slice(dropOrder, func(i, j int) bool {
		if dropOrder[i].size != dropOrder[j].size {
			return dropOrder[i].size > dropOrder[j].size
		}
		return dropOrder[i].key < dropOrder[j].key
	})

	changed := false
	var omitted []string
	for _, cand := range dropOrder {
		raw, err := json.Marshal(working)
		if err == nil && len(raw) <= maxBytes {
			break
		}
		delete(working, cand.key)
		omitted = append(omitted, cand.key)
		changed = true
		working["truncated"] = json.RawMessage("true")
	}
	if len(omitted) > 0 {
		sort.Strings(omitted)
		withOmitted := cloneRawJSONMap(working)
		withOmitted["omittedFields"] = marshalJSONValue(omitted)
		if raw, err := json.Marshal(withOmitted); err == nil && len(raw) <= maxBytes {
			working = withOmitted
		}
	}

	// If still over budget and "error" is a long string, bound "error" without dropping provenance.
	if raw, err := json.Marshal(working); err == nil && len(raw) > maxBytes {
		if rawErr, ok := working["error"]; ok {
			var errStr string
			if json.Unmarshal(rawErr, &errStr) == nil && len(errStr) > 256 {
				working["error"] = marshalJSONValue(truncateAgentUTF8(errStr, 256))
				working["truncated"] = json.RawMessage("true")
				changed = true
			}
		}
	}
	raw, mErr := json.Marshal(working)
	return working, changed, mErr == nil && len(raw) <= maxBytes
}

// jsonObjectReportsPartial detects an original payload that itself reports partial publication or a
// dirty failure, so a controlled overflow can carry that honest marker forward.
func isCommitDisplay(obj map[string]json.RawMessage) bool {
	return obj["commitState"] != nil || obj["partialPublication"] != nil || obj["nestedPartialPublications"] != nil || obj["provenanceWithheld"] != nil
}

func jsonObjectReportsPartial(base map[string]json.RawMessage) bool {
	var b bool
	if raw, ok := base["partialPublication"]; ok && json.Unmarshal(raw, &b) == nil && b {
		return true
	}
	if raw, ok := base["dirtyFailure"]; ok && json.Unmarshal(raw, &b) == nil && b {
		return true
	}
	var state string
	if raw, ok := base["commitState"]; ok && json.Unmarshal(raw, &state) == nil &&
		(state == string(editing.CommitStatePartiallyPublished) || state == string(editing.CommitStatePublishedWithPostError)) {
		return true
	}
	return false
}

// controlledOverflowToolContent has a fixed-size envelope: only known key names
// and at most 2048 encoded bytes of nested notes enter it. The dispatcher extracts
// source edges from the original payload, never from this display.
func controlledOverflowToolContent(base map[string]json.RawMessage) string {
	var keys []string
	for k := range base {
		if protectedToolResultKeys[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	payload := map[string]any{
		"ok": false, "error": "tool result exceeds the 8192-byte display limit",
		"truncated": true, "provenanceWithheld": len(keys) > 0,
		"recovery": "reread affected paths and reconcile before retrying",
	}
	if len(keys) > 0 {
		payload["omittedFields"] = keys
	}
	if jsonObjectReportsPartial(base) {
		payload["partialPublication"] = true
	}
	if note := base["nestedPartialPublications"]; len(note) > 0 && len(note) <= 2048 {
		payload["nestedPartialPublications"] = note
	}
	raw, _ := json.Marshal(payload)
	return string(raw)
}

// preserveErrorToolContent preserves structured, bounded partial-publication or rollback failure
// details already built by a tool when the tool also returned a non-nil error (ADR-0024 R4-02-D, R5-02).
func preserveErrorToolContent(existing string, err error) string {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	trimmed := strings.TrimSpace(existing)
	if trimmed == "" {
		return boundedErrorWrapper(msg, "", maxPreservedToolErrorBytes)
	}
	if strings.HasPrefix(trimmed, "{") && json.Valid([]byte(trimmed)) {
		var rawObj map[string]json.RawMessage
		if json.Unmarshal([]byte(trimmed), &rawObj) == nil && rawObj != nil {
			hasNonEmptyErr := false
			if rawErr, exists := rawObj["error"]; exists {
				var errText string
				if json.Unmarshal(rawErr, &errText) == nil && strings.TrimSpace(errText) != "" {
					hasNonEmptyErr = true
				}
			}
			if hasNonEmptyErr && len(trimmed) <= maxPreservedToolErrorBytes {
				return trimmed
			}
			if !hasNonEmptyErr {
				rawObj = cloneRawJSONMap(rawObj)
				rawObj["error"] = marshalJSONValue(truncateAgentUTF8(msg, 1024))
				if raw, mErr := json.Marshal(rawObj); mErr == nil && len(raw) <= maxPreservedToolErrorBytes {
					return string(raw)
				}
			}
			compacted, _, fits := compactJSONObjectToBudget(rawObj, maxPreservedToolErrorBytes)
			if fits {
				compacted["truncated"] = json.RawMessage("true")
				if raw, mErr := json.Marshal(compacted); mErr == nil && len(raw) <= maxPreservedToolErrorBytes {
					return string(raw)
				}
			}
			// Protected provenance alone exceeds the budget: withhold the visible payload explicitly
			// rather than returning an oversized or silently stripped object.
			return controlledOverflowToolContent(rawObj)
		}
	}
	if json.Valid([]byte(trimmed)) {
		// Valid non-object JSON: wrap it rather than appending plain text, then bound the wrapper.
		wrapped, _ := json.Marshal(map[string]any{
			"error":     truncateAgentUTF8(msg, 1024),
			"result":    json.RawMessage(trimmed),
			"truncated": true,
		})
		if len(wrapped) <= maxPreservedToolErrorBytes {
			return string(wrapped)
		}
	}
	return boundedErrorWrapper(msg, trimmed, maxPreservedToolErrorBytes)
}

// boundedErrorWrapper renders a plain-text or unparseable result as a JSON error object of at most
// maxBytes, shrinking only the non-protected details string.
func boundedErrorWrapper(msg, details string, maxBytes int) string {
	payload := map[string]string{"error": truncateAgentUTF8(msg, 1024)}
	if details != "" {
		payload["details"] = truncateAgentUTF8(details, 2048)
	}
	for {
		raw, _ := json.Marshal(payload)
		if len(raw) <= maxBytes {
			return string(raw)
		}
		// JSON escaping can expand text sixfold. The bounded error fits on its own.
		payload["details"] = truncateAgentUTF8(payload["details"], len(payload["details"])/2)
	}
}

func formatDirtyReceiptSummary(toolName string, r editing.CommitReceipt) string {
	partialPub := r.State == editing.CommitStatePartiallyPublished ||
		r.State == editing.CommitStatePublishedWithPostError ||
		r.State == editing.CommitStatePublicationUncertain ||
		(r.State == "" && receiptHasDirtyOrUncommittedPublish(r))
	state := r.State
	if state == "" {
		state = editing.CommitStatePublicationUncertain
	}
	var b strings.Builder
	b.WriteString(toolName)
	b.WriteString(" commitState=")
	b.WriteString(string(state))
	b.WriteString(" dirtyFailure=")
	b.WriteString(strconv.FormatBool(r.DirtyFailure || receiptHasDirtyOrUncommittedPublish(r)))
	b.WriteString(" partialPublication=")
	b.WriteString(strconv.FormatBool(partialPub))
	if len(r.Files) > 0 {
		b.WriteString(" files=[")
		limit := len(r.Files)
		if limit > maxNestedPartialFiles {
			limit = maxNestedPartialFiles
		}
		for i := 0; i < limit; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			rf := r.Files[i]
			b.WriteString(filepath.ToSlash(rf.Path))
			b.WriteString(":")
			b.WriteString(string(rf.PublishState))
		}
		if len(r.Files) > limit {
			b.WriteString(",...(+")
			b.WriteString(strconv.Itoa(len(r.Files) - limit))
			b.WriteString(")")
		}
		b.WriteString("]")
	}
	return truncateAgentUTF8(b.String(), maxNestedPartialNoteBytes)
}

// appendNestedPartialPublication attaches bounded nested partial-publication notes to a parent tool
// result while strictly preserving JSON validity and all required provenance/identifier fields when
// the parent result is JSON (ADR-0024 R5-02). Non-JSON text is used ONLY when the parent content is
// not valid JSON.
func appendNestedPartialPublication(content string, notes []string) string {
	if len(notes) == 0 {
		return content
	}
	var cleaned []string
	for _, n := range notes {
		if s := strings.TrimSpace(n); s != "" {
			cleaned = append(cleaned, s)
		}
	}
	totalNotes := len(cleaned)
	if totalNotes == 0 {
		return content
	}

	buildBoundedNotes := func(countLimit, byteLimit int) []string {
		if countLimit <= 0 || byteLimit <= 0 {
			return nil
		}
		if countLimit > len(cleaned) {
			countLimit = len(cleaned)
		}
		out := make([]string, 0, countLimit)
		for _, s := range cleaned[:countLimit] {
			out = append(out, truncateAgentUTF8(s, byteLimit))
		}
		return out
	}

	bounded := buildBoundedNotes(maxNestedPartialNotes, maxNestedPartialNoteBytes)
	trimmed := strings.TrimSpace(content)

	if trimmed != "" && json.Valid([]byte(trimmed)) {
		var rawObj map[string]json.RawMessage
		if strings.HasPrefix(trimmed, "{") && json.Unmarshal([]byte(trimmed), &rawObj) == nil && rawObj != nil {
			rawObj["partialPublication"] = json.RawMessage("true")
			tryEncodeWithNotes := func(base map[string]json.RawMessage, noteCount, noteBytes int, markTruncated bool) ([]byte, bool) {
				cand := cloneRawJSONMap(base)
				sub := buildBoundedNotes(noteCount, noteBytes)
				if len(sub) > 0 {
					cand["nestedPartialPublications"] = marshalJSONValue(sub)
				} else {
					delete(cand, "nestedPartialPublications")
					cand["nestedPartialPublicationsTruncated"] = json.RawMessage("true")
				}
				if omitted := totalNotes - len(sub); omitted > 0 {
					cand["nestedPartialPublicationsOmitted"] = marshalJSONValue(omitted)
					cand["nestedPartialPublicationsTruncated"] = json.RawMessage("true")
				} else if noteBytes < maxNestedPartialNoteBytes {
					for _, orig := range cleaned[:len(sub)] {
						if len(orig) > noteBytes {
							cand["nestedPartialPublicationsTruncated"] = json.RawMessage("true")
							break
						}
					}
				}
				if markTruncated {
					cand["truncated"] = json.RawMessage("true")
				}
				raw, err := json.Marshal(cand)
				if err != nil {
					return nil, false
				}
				return raw, len(raw) <= maxPreservedToolErrorBytes
			}

			// 1. Fast path: full original JSON object + bounded notes fits <= 8192 bytes.
			if raw, ok := tryEncodeWithNotes(rawObj, maxNestedPartialNotes, maxNestedPartialNoteBytes, false); ok {
				return string(raw)
			}

			// 2. Shrink only the nested notes first so a near-limit parent JSON keeps all fields untouched.
			for _, nc := range []int{4, 2, 1, 0} {
				for _, nb := range []int{256, 128, 64} {
					if nc == 0 && nb != 256 {
						continue
					}
					if raw, ok := tryEncodeWithNotes(rawObj, nc, nb, false); ok {
						return string(raw)
					}
				}
			}

			// 3. Parent JSON itself exceeds (or nearly exceeds) 8192 bytes: drop only non-protected
			// bulk fields (such as "results"/"pad") while preserving all provenance/identifier keys.
			compacted, _, compactFits := compactJSONObjectToBudget(rawObj, maxPreservedToolErrorBytes-256)
			if compactFits {
				for _, nc := range []int{maxNestedPartialNotes, 4, 2, 1, 0} {
					for _, nb := range []int{maxNestedPartialNoteBytes, 256, 128} {
						if nc == 0 && nb != maxNestedPartialNoteBytes {
							continue
						}
						if raw, ok := tryEncodeWithNotes(compacted, nc, nb, true); ok {
							return string(raw)
						}
					}
				}
			}

			// 4. Protected provenance fields alone exceed 8192 bytes. Never return an oversized object
			// and never silently drop the provenance: withhold the visible payload explicitly, mark
			// the partial state, list the withheld protected fields and instruct reread/reconcile. The
			// actual lineage was extracted from the original result before this compaction.
			rawObj["nestedPartialPublications"] = marshalJSONValue(buildBoundedNotes(2, 192))
			return controlledOverflowToolContent(rawObj)
		}

		// Valid non-object JSON (array or scalar): keep valid JSON rather than appending plain text.
		wrapped := map[string]any{
			"result":                    json.RawMessage(trimmed),
			"partialPublication":        true,
			"nestedPartialPublications": bounded,
		}
		if omitted := totalNotes - len(bounded); omitted > 0 {
			wrapped["nestedPartialPublicationsOmitted"] = omitted
		}
		if raw, err := json.Marshal(wrapped); err == nil && len(raw) <= maxPreservedToolErrorBytes {
			return string(raw)
		}
		fallback := map[string]any{
			"truncated":                 true,
			"partialPublication":        true,
			"payloadWithheld":           true,
			"recovery":                  "reread the reported output and reconcile before retrying",
			"nestedPartialPublications": buildBoundedNotes(2, 192),
		}
		if totalNotes > 2 {
			fallback["nestedPartialPublicationsOmitted"] = totalNotes - 2
		}
		fallback["nestedPartialPublicationsTruncated"] = true
		raw, _ := json.Marshal(fallback)
		if len(raw) <= maxPreservedToolErrorBytes {
			return string(raw)
		}
		// Defensive: the fixed fallback is far below the limit.
		return controlledOverflowToolContent(map[string]json.RawMessage{"partialPublication": json.RawMessage("true")})
	}

	obj := map[string]any{"result": truncateAgentUTF8(content, 512), "partialPublication": true, "nestedPartialPublications": bounded}
	if totalNotes > len(bounded) {
		obj["nestedPartialPublicationsOmitted"] = totalNotes - len(bounded)
	}
	if len(content) > 512 {
		obj["truncated"] = true
	}
	raw, _ := json.Marshal(obj)
	if len(raw) > maxPreservedToolErrorBytes {
		obj["result"] = ""
		obj["truncated"] = true
		obj["nestedPartialPublications"] = buildBoundedNotes(2, 192)
		obj["nestedPartialPublicationsOmitted"] = max(0, totalNotes-2)
		raw, _ = json.Marshal(obj)
	}
	return string(raw)
}

// execution is an admitted call between AdmitExecution and CommitToolResult.
type execution struct {
	id             string
	toolName       string
	tier           executionTier
	targets        []string
	files          repository.FilesSnapshot
	ws             repository.WorkspaceSnapshot
	shell          *shellObservation
	preRef         string
	preUnavailable bool
	// preOK: the pre-state was read whole and its ref was recorded.
	preOK    bool
	recorder *commitRecorder
	// snapshot is the time spent taking the pre- and post-state.
	snapshot time.Duration
}

// Shell needs the post-state before returning its mutation flag. Settlement
// consumes exactly that observation, including an unavailable result, or takes
// it itself if dispatch returned early (denial, spawn error, promotion).
type shellObservation struct {
	binding toolset.ShellSnapshots
	once    sync.Once
	post    repository.WorkspaceSnapshot
	elapsed time.Duration
}

func (x *execution) preWorkspace(ctx context.Context, snapshots Snapshots, callID string, args map[string]any) string {
	x.ws = snapshots.SnapshotWorkspace(ctx)
	x.preOK = x.ws.OK && x.ws.Complete
	if x.toolName == protocol.ToolBash && args["mode"] != "background" {
		b := &shellObservation{}
		b.binding.CallID, b.binding.Before = callID, x.ws
		b.binding.Command, _ = args["command"].(string)
		b.binding.After = func(ctx context.Context) repository.WorkspaceSnapshot {
			b.once.Do(func() {
				started := time.Now()
				sctx, cancel := context.WithTimeout(ctx, snapshotTimeout)
				defer cancel()
				b.post = snapshots.SnapshotWorkspace(sctx)
				b.elapsed = time.Since(started)
			})
			return b.post
		}
		x.shell = b
	}
	return x.ws.Ref()
}

func (x *execution) bindContext(ctx context.Context) context.Context {
	var binding *toolset.ShellSnapshots
	if x != nil && x.shell != nil {
		binding = &x.shell.binding
	}
	ctx = toolset.WithShellSnapshots(ctx, binding)
	if x == nil || x.recorder == nil {
		// Isolate non-admitted nested calls from any outer recorder on ctx.
		return editing.WithCommitRecorder(ctx, func(editing.CommitReceipt) {})
	}
	return editing.WithCommitRecorder(ctx, x.recorder.record)
}

var (
	testExecutionHooksMu    sync.RWMutex
	testHookAfterToolAdmit  func(toolName string, targets []string)
	testHookBeforePostFiles func(toolName string, targets []string)
)

// SetTestExecutionHooks installs deterministic timing hooks around execution admission and postFiles
// verification for causal concurrency tests; pass nil, nil to clear.
func SetTestExecutionHooks(afterAdmit, beforePostFiles func(toolName string, targets []string)) {
	testExecutionHooksMu.Lock()
	defer testExecutionHooksMu.Unlock()
	testHookAfterToolAdmit = afterAdmit
	testHookBeforePostFiles = beforePostFiles
}

func runAfterToolAdmitHook(toolName string, targets []string) {
	testExecutionHooksMu.RLock()
	fn := testHookAfterToolAdmit
	testExecutionHooksMu.RUnlock()
	if fn != nil {
		fn(toolName, targets)
	}
}

func runBeforePostFilesHook(toolName string, targets []string) {
	testExecutionHooksMu.RLock()
	fn := testHookBeforePostFiles
	testExecutionHooksMu.RUnlock()
	if fn != nil {
		fn(toolName, targets)
	}
}

// snapshotTimeout bounds each snapshot phase (the pre-state, and the post-state with its hashing). A
// phase that runs out is unavailable, not an error: the tool still runs and its record says so. The
// measured pre+post pair on a 10k-file work tree is well under this (plan T1-S4, report).
var snapshotTimeout = 5 * time.Second

func newExecutionID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "ex-" + hex.EncodeToString(b[:]), nil
}

// admitExecution takes the pre-state and admits the call. It returns the exit the run takes instead
// of running the tool: cancellation before the admission (nothing was recorded), a fenced session
// (nothing was recorded and nothing may run, R-1), or a storage failure (fail closed).
func (l *Loop) admitExecution(ctx context.Context, sessionID string, opts Options, requestID string, call protocol.ToolCall, args map[string]any, tier executionTier) (*execution, *ExitCause) {
	id, err := newExecutionID()
	if err != nil {
		return nil, &ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err}
	}
	x := &execution{id: id, toolName: call.Name, tier: tier, recorder: &commitRecorder{}}
	started := time.Now()
	sctx, cancel := context.WithTimeout(ctx, snapshotTimeout)
	var preRef string
	var inspection json.RawMessage
	switch tier {
	case tierFiles:
		x.targets = fileTargets(call.Name, args)
		if l.Snapshots != nil {
			if snap, err := l.Snapshots.SnapshotFiles(sctx, x.targets); err == nil {
				x.files, x.preOK, preRef = snap, snap.Complete, snap.Ref()
				if x.preOK && l.InspectionSnapshots != nil && !strings.HasPrefix(call.Name, "mcp__") {
					inspection = l.InspectionSnapshots.CaptureInspection(sctx, id, preRef, snap, repository.WorkspaceSnapshot{})
				}
			}
		}
	case tierWorkspace:
		if l.Snapshots != nil {
			preRef = x.preWorkspace(sctx, l.Snapshots, call.ID, args)
			if x.preOK && l.InspectionSnapshots != nil && !strings.HasPrefix(call.Name, "mcp__") {
				inspection = l.InspectionSnapshots.CaptureInspection(sctx, id, preRef, repository.FilesSnapshot{}, x.ws)
			}
		}
	}
	cancel()
	x.snapshot = time.Since(started)
	if err := ctx.Err(); err != nil {
		return nil, &ExitCause{Status: StatusInterrupted, Kind: KindCancelled, Err: err}
	}
	a := session.ExecutionAdmission{
		SessionID: sessionID, RunID: opts.RunID, ExecutionID: id, RequestID: requestID,
		ToolCallID: call.ID,
		ToolName:   call.Name, ArgsDigest: digestOf(call.Arguments),
	}
	if tier != tierAdmit {
		if x.preOK {
			a.PreRef = preRef
			a.InspectionPre = inspection
			x.preRef = preRef
		} else {
			a.PreUnavailable = true
			x.preUnavailable = true
		}
	}
	if err := l.Store.AdmitExecution(ctx, a); err != nil {
		return nil, storeExit(err)
	}
	runAfterToolAdmitHook(call.Name, x.targets)
	return x, nil
}

// storeExit is the exit for a failed admission or commit: a fence ends the run as revoked without a
// retry (R-1), anything else is a storage failure.
func storeExit(err error) *ExitCause {
	if errors.Is(err, session.ErrFenced) {
		return &ExitCause{Status: StatusFailed, Kind: KindFenced, Err: err}
	}
	return &ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err}
}

// postExecution takes the post-state of an admitted call that returned, and builds its post record and
// derived edges: derived(path, blob) <- the request whose answer issued the call. toolErr is the error
// the tool returned, if any; lineage is whether that request's envelope is lineage-complete.
//
// Outcome: a result the tool returned is completed when OK and failed otherwise. A tool that returned
// an error may still have acted (an MCP server got the arguments, a command started), so the outcome
// is unknown, except for a file tool whose targets the post-state shows unchanged and whole: the file
// tools validate before they write, so that call did nothing. A CommitReceipt reporting DirtyFailure
// upgrades the outcome to OutcomeUnknown and seals ";cm=unknown".
func (l *Loop) postExecution(ctx context.Context, x *execution, result protocol.ToolResult, toolErr error, requestID string, lineage bool) (*session.ExecutionResult, []session.DerivedEdge) {
	return l.postExecutionWithResultLineage(ctx, x, result, toolErr, requestID, lineage, true)
}

// postExecutionWithResultLineage is postExecution with the completeness of the lineage extracted
// from the original tool result. An incomplete extraction (unreadable result, or more sources than
// one commit stores) fails closed to OutcomeUnknown rather than claiming a complete observation.
func (l *Loop) postExecutionWithResultLineage(ctx context.Context, x *execution, result protocol.ToolResult, toolErr error, requestID string, lineage, resultLineageComplete bool) (*session.ExecutionResult, []session.DerivedEdge) {
	// The status read and any edge hashing share a single post-phase budget,
	// even when Shell already paid for the read before returning.
	remaining := snapshotTimeout
	if x.shell != nil {
		x.shell.binding.After(ctx)
		x.snapshot += x.shell.elapsed
		remaining -= x.shell.elapsed
	}
	started := time.Now()
	defer func() { x.snapshot += time.Since(started) }()
	sctx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	post := &session.ExecutionResult{ExecutionID: x.id, Coverage: session.CoverageComplete}
	var changed []repository.FileState
	var postSnap repository.FilesSnapshot
	var postWorkspace repository.WorkspaceSnapshot
	var postSnapOK bool
	receipt, hasReceipt := x.recorder.Receipt()
	var sandwichOK bool
	switch x.tier {
	case tierFiles:
		changed, postSnap, postSnapOK, post.Coverage, sandwichOK = l.postFiles(sctx, x, receipt, hasReceipt)
	case tierWorkspace:
		changed, postWorkspace, post.Coverage = l.postWorkspace(sctx, x)
		post.PostRef = postWorkspace.Ref()
	}
	dirtyReceipt := receiptHasDirtyOrUncommittedPublish(receipt)
	switch {
	case dirtyReceipt:
		post.Outcome = session.OutcomeUnknown
	case toolErr == nil && result.OK && resultLineageComplete:
		post.Outcome = session.OutcomeComplete
	case toolErr == nil && result.Interrupted:
		// The tool stopped the operation partway (a command past its timeout): its effects are unknown.
		post.Outcome = session.OutcomeUnknown
	case toolErr == nil:
		post.Outcome = session.OutcomeFailed
	case x.tier == tierFiles && post.Coverage == session.CoverageComplete:
		// A file plan that refused before any destination write is a clean failure. A compare-and-swap
		// conflict caused by an external writer is clean: it must not be inferred as a dirty LC write.
		if (hasReceipt && !receipt.Committed && !dirtyReceipt) || len(changed) == 0 {
			post.Outcome = session.OutcomeFailed
		} else {
			post.Outcome = session.OutcomeUnknown
		}
	default:
		post.Outcome = session.OutcomeUnknown
	}
	if !resultLineageComplete {
		post.Outcome = session.OutcomeUnknown
	}
	complete := lineage && resultLineageComplete && post.Coverage == session.CoverageComplete && post.Outcome != session.OutcomeUnknown
	edges := make([]session.DerivedEdge, 0, len(changed))
	for _, f := range changed {
		ref, ok := fileEdgeRef(f)
		if !ok {
			complete = false
			if post.Coverage == session.CoverageComplete {
				post.Coverage = session.CoveragePartial
			}
			continue
		}
		// Keep the original path@Git-blob provenance and mutation accounting
		// even for staging or touch. Only a separate content witness can
		// attest delivery, in the same raw domain used by the live reader.
		var content string
		if x.tier == tierWorkspace && complete && sctx.Err() == nil {
			content = session.FileContentRef(x.ws.ContentChange(postWorkspace, f))
		} else if x.tier == tierFiles && sandwichOK {
			for _, rf := range receipt.Files {
				if rf.Wrote && filepath.ToSlash(rf.Path) == f.Path {
					content = session.FileContentRef(rf.NewSHA256, rf.OldSHA256 != rf.NewSHA256)
					break
				}
			}
		}
		edges = append(edges, session.DerivedEdge{Kind: "file", TargetRef: ref, DerivedFrom: content,
			SourceKind: session.SourceRequest, SourceRef: requestID, OriginClass: session.OriginAgentGen,
		})
	}
	if x.tier == tierFiles && postSnapOK {
		seal := sealFilesMutation(x, post.Outcome, post.Coverage, postSnap, changed, receipt, hasReceipt, sandwichOK)
		post.PostRef = postSnap.Ref() + ";cm=" + seal
	}
	for i := range edges {
		// Legacy tools have observation edges but no editing receipt; their mutation
		// seal remains unknown. A receipt with an unverified effect cannot attest lineage.
		edges[i].LineageComplete = complete && (x.tier != tierFiles || !hasReceipt || (receipt.Committed && sandwichOK && result.OK))
	}
	return post, edges
}

// postFiles hashes the target paths again, verifies raw disk SHA-256 before and after SnapshotFiles
// against CommitReceipt.NewSHA256, and returns changed files plus causal sandwich verification status.
func (l *Loop) postFiles(ctx context.Context, x *execution, receipt editing.CommitReceipt, hasReceipt bool) ([]repository.FileState, repository.FilesSnapshot, bool, session.Coverage, bool) {
	runBeforePostFilesHook(x.toolName, x.targets)
	if l.Snapshots == nil {
		return nil, repository.FilesSnapshot{}, false, session.CoverageUnavailable, false
	}
	var preInfos []os.FileInfo
	sandwichOK := false
	if hasReceipt && receipt.Committed && !receipt.DirtyFailure {
		preInfos, sandwichOK = verifyReceiptDiskBefore(receipt.Files)
	}
	after, err := l.Snapshots.SnapshotFiles(ctx, x.targets)
	if err != nil {
		return nil, repository.FilesSnapshot{}, false, session.CoverageUnavailable, false
	}
	if sandwichOK {
		sandwichOK = verifyReceiptDiskAfter(receipt.Files, preInfos)
	}
	var changed []repository.FileState
	for _, f := range after.Files {
		if before, ok := x.files.Blob(f.Path); ok && before == f.Blob {
			continue
		}
		if f.Blob != "" {
			changed = append(changed, f)
		}
	}
	coverage := session.CoverageComplete
	switch {
	case !x.preOK:
		coverage = session.CoverageUnavailable
	case !after.Complete:
		coverage = session.CoveragePartial
	}
	return changed, after, true, coverage, sandwichOK
}

func verifyReceiptDiskBefore(files []editing.FileCommitReceipt) ([]os.FileInfo, bool) {
	infos := make([]os.FileInfo, len(files))
	for i, rf := range files {
		if !rf.Wrote {
			continue
		}
		if rf.AbsPath == "" {
			return nil, false
		}
		info, err := os.Lstat(rf.AbsPath)
		if rf.Deleted {
			if !errors.Is(err, os.ErrNotExist) {
				return nil, false
			}
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Size() > editing.MaxFileBytes {
			return nil, false
		}
		if digest, ok := rawFileSHA256(rf.AbsPath); !ok || digest != rf.NewSHA256 {
			return nil, false
		}
		infos[i] = info
	}
	return infos, true
}

func verifyReceiptDiskAfter(files []editing.FileCommitReceipt, preInfos []os.FileInfo) bool {
	if len(preInfos) != len(files) {
		return false
	}
	for i, rf := range files {
		if !rf.Wrote {
			continue
		}
		info, err := os.Lstat(rf.AbsPath)
		if rf.Deleted {
			if !errors.Is(err, os.ErrNotExist) {
				return false
			}
			continue
		}
		pre := preInfos[i]
		if err != nil || pre == nil || !info.Mode().IsRegular() ||
			!os.SameFile(pre, info) || info.Size() != pre.Size() ||
			info.ModTime().UnixNano() != pre.ModTime().UnixNano() {
			return false
		}
		if digest, ok := rawFileSHA256(rf.AbsPath); !ok || digest != rf.NewSHA256 {
			return false
		}
	}
	return true
}

func rawFileSHA256(absPath string) (string, bool) {
	f, err := os.Open(absPath)
	if err != nil {
		return "", false
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, int64(editing.MaxFileBytes)+1))
	if err != nil || len(buf) > editing.MaxFileBytes {
		return "", false
	}
	sum := sha256.Sum256(buf)
	return "sha256:" + hex.EncodeToString(sum[:]), true
}

func sealFilesMutation(
	x *execution,
	outcome session.ExecutionOutcome,
	coverage session.Coverage,
	after repository.FilesSnapshot,
	changed []repository.FileState,
	receipt editing.CommitReceipt,
	hasReceipt bool,
	sandwichOK bool,
) string {
	if receiptHasDirtyOrUncommittedPublish(receipt) ||
		outcome != session.OutcomeComplete ||
		x.preUnavailable ||
		!hasPositiveFilesSnapshotRef(x.preRef) ||
		coverage != session.CoverageComplete ||
		!hasReceipt ||
		!receipt.Committed ||
		len(receipt.Files) == 0 ||
		len(receipt.Files) != len(x.targets) ||
		len(receipt.Files) != len(x.files.Files) ||
		len(receipt.Files) != len(after.Files) {
		return string(MutationUnknown)
	}
	preByPath := make(map[string]repository.FileState, len(x.files.Files))
	for _, preF := range x.files.Files {
		key := filepath.ToSlash(preF.Path)
		if key == "" || preF.Blob == "" {
			return string(MutationUnknown)
		}
		if _, dup := preByPath[key]; dup {
			return string(MutationUnknown)
		}
		preByPath[key] = preF
	}
	postByPath := make(map[string]repository.FileState, len(after.Files))
	for _, postF := range after.Files {
		key := filepath.ToSlash(postF.Path)
		if key == "" || postF.Blob == "" {
			return string(MutationUnknown)
		}
		if _, dup := postByPath[key]; dup {
			return string(MutationUnknown)
		}
		postByPath[key] = postF
	}

	seenReceipt := make(map[string]bool, len(receipt.Files))
	wroteCount := 0
	for _, rf := range receipt.Files {
		key := filepath.ToSlash(rf.Path)
		if key == "" || seenReceipt[key] {
			return string(MutationUnknown)
		}
		seenReceipt[key] = true
		preF, okPre := preByPath[key]
		postF, okPost := postByPath[key]
		if !okPre || !okPost {
			return string(MutationUnknown)
		}
		if !rf.Wrote {
			if preF.Blob != postF.Blob {
				return string(MutationUnknown)
			}
			continue
		}
		wroteCount++
		if preF.Blob == postF.Blob {
			return string(MutationUnknown)
		}
		if rf.Deleted && postF.Blob != repository.BlobAbsent {
			return string(MutationUnknown)
		}
		// A write can be published yet fail verification (post-publication handle/identity/close
		// error, external modification, unknown partial). Without a verified post SHA the seal cannot
		// claim the intended bytes reached the destination (ADR-0024 R7).
		if rf.NewSHA256 == "" {
			return string(MutationUnknown)
		}
	}
	afterRef := after.Ref()
	if wroteCount == 0 {
		if len(changed) == 0 && x.preRef == afterRef {
			return string(MutationNone)
		}
		return string(MutationUnknown)
	}
	if sandwichOK && x.preRef != afterRef {
		return string(MutationProven)
	}
	return string(MutationUnknown)
}

// hasPositiveFilesSnapshotRef reports whether ref is a valid FilesSnapshot ref ("files:<N>:sha256:<64hex>")
// naming at least one target path (N >= 1).
func hasPositiveFilesSnapshotRef(ref string) bool {
	if !strings.HasPrefix(ref, "files:") {
		return false
	}
	rest := strings.TrimPrefix(ref, "files:")
	idx := strings.Index(rest, ":sha256:")
	if idx <= 0 {
		return false
	}
	count, err := strconv.Atoi(rest[:idx])
	if err != nil || count < 1 {
		return false
	}
	hexPart := rest[idx+len(":sha256:"):]
	if len(hexPart) != 64 {
		return false
	}
	for i := 0; i < len(hexPart); i++ {
		ch := hexPart[i]
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
			return false
		}
	}
	return true
}

// splitFilesSnapshotPostRef splits a tierFiles post_ref into its base FilesSnapshot ref and its causal
// seal ("proven", "none", or "unknown"). Legacy rows without a valid ";cm=" seal return seal == "".
func splitFilesSnapshotPostRef(postRef string) (snapRef string, seal string) {
	idx := strings.LastIndex(postRef, ";cm=")
	if idx <= 0 {
		return postRef, ""
	}
	base := postRef[:idx]
	candidate := postRef[idx+len(";cm="):]
	switch candidate {
	case string(MutationProven), string(MutationNone), string(MutationUnknown):
		if hasPositiveFilesSnapshotRef(base) {
			return base, candidate
		}
	}
	return postRef, ""
}

// postWorkspace reads the work tree again, lists the paths whose status entry changed and hashes at most
// MaxEdgesPerCommit of them. A moved HEAD, a cut status, more paths than that, or a path that cannot be
// hashed makes the coverage partial.
func (l *Loop) postWorkspace(ctx context.Context, x *execution) ([]repository.FileState, repository.WorkspaceSnapshot, session.Coverage) {
	if l.Snapshots == nil {
		return nil, repository.WorkspaceSnapshot{}, session.CoverageUnavailable
	}
	var after repository.WorkspaceSnapshot
	if x.shell != nil {
		after = x.shell.post
	} else {
		after = l.Snapshots.SnapshotWorkspace(ctx)
	}
	if !x.ws.OK || !after.OK {
		return nil, after, session.CoverageUnavailable
	}
	paths, whole := repository.ChangedPaths(x.ws, after)
	if len(paths) > session.MaxEdgesPerCommit {
		paths, whole = paths[:session.MaxEdgesPerCommit], false
	}
	var changed []repository.FileState
	if len(paths) > 0 {
		blobs, err := l.Snapshots.SnapshotFiles(ctx, paths)
		if err != nil {
			return nil, after, session.CoveragePartial
		}
		whole = whole && blobs.Complete
		for _, f := range blobs.Files {
			if f.Blob != "" {
				changed = append(changed, f)
			}
		}
	}
	coverage := session.CoverageComplete
	if !whole || !x.preOK {
		coverage = session.CoveragePartial
	}
	return changed, after, coverage
}

// fileEdgeRef is the target ref of a file edge, "<path>@<blob>" (blob "-" for a path the call
// removed), or false when it does not fit the edge column (printable UTF-8, at most MaxEdgeRefBytes).
func fileEdgeRef(f repository.FileState) (string, bool) {
	ref := f.Path + "@" + f.Blob
	if len(ref) > session.MaxEdgeRefBytes || !utf8.ValidString(ref) || strings.IndexFunc(ref, unicode.IsControl) >= 0 {
		return "", false
	}
	return ref, true
}
