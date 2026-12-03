package exp002r

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
)

var (
	reTaskIDFromUser = regexp.MustCompile(`Task (S1-\d{2})`)
	reLocatorInHint  = regexp.MustCompile(`locators=([A-Za-z0-9._:/#-]+@[0-9]+)`)
)

// MockProvider is an offline, deterministic loopback HTTP provider for ADM-06 end-to-end
// engineering drills ONLY. It speaks real ProviderChatRequest/ProviderChatResponse JSON over HTTP,
// issues real local workspace tool calls (bash, read_file, recall, read_precedent, write_file),
// and exercises every arm & archetype path without any paid model call or external network access.
//
// SCIENTIFIC BOUNDARY: MockProvider outcomes prove harness/executor/verifier/metering integrity ONLY,
// NEVER real LLM cognitive efficacy!
type MockProvider struct {
	corpusRoot string
	hits       atomic.Int64
	refPatches map[string]Stage1ReferencePatch
}

// NewMockProvider loads the offline Stage 1 reference fixtures (used strictly inside the offline
// mock server to simulate realistic tool-using edits during engineering drills).
func NewMockProvider(corpusRoot string) (*MockProvider, error) {
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		return nil, err
	}
	patches := make(map[string]Stage1ReferencePatch, len(specs))
	for _, sp := range specs {
		raw, err := os.ReadFile(filepath.Join(corpusRoot, "reference_patches", sp.TaskID+".json"))
		if err != nil {
			return nil, fmt.Errorf("load mock fixture %s: %w", sp.TaskID, err)
		}
		var rp Stage1ReferencePatch
		if err := json.Unmarshal(raw, &rp); err != nil {
			return nil, err
		}
		patches[sp.TaskID] = rp
	}
	return &MockProvider{
		corpusRoot: corpusRoot,
		refPatches: patches,
	}, nil
}

// Hits returns the exact number of HTTP requests served by this MockProvider.
func (m *MockProvider) Hits() int64 {
	return m.hits.Load()
}

func (m *MockProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.hits.Add(1)
	var req ProviderChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if req.Model != FixedModelID {
		http.Error(w, "wrong model", http.StatusForbidden)
		return
	}

	taskID := ""
	for _, msg := range req.Messages {
		if msg.Role == "user" && msg.Origin == "" {
			if match := reTaskIDFromUser.FindStringSubmatch(msg.Content); len(match) == 2 {
				taskID = match[1]
				break
			}
		}
	}

	// Count prior tool calls in observable conversation history (zero hidden state!).
	var sawBashFail, sawRecall, sawReadPrec, sawWrite, sawVerifyPass bool
	var hintLocator string
	for _, msg := range req.Messages {
		if msg.Origin == "cognitive_hint" {
			if match := reLocatorInHint.FindStringSubmatch(msg.Content); len(match) == 2 {
				hintLocator = match[1]
			}
		}
		if msg.Role == "tool" {
			switch msg.ToolName {
			case "bash":
				if strings.Contains(msg.Content, "OK") && !strings.Contains(msg.Content, "FAILED") {
					sawVerifyPass = true
				} else {
					sawBashFail = true
				}
			case "recall":
				sawRecall = true
			case "read_precedent":
				sawReadPrec = true
			case "write_file", "edit_file":
				sawWrite = true
			}
		}
	}

	resp := ProviderChatResponse{
		ID:    fmt.Sprintf("mock-%s-%d", taskID, len(req.Messages)),
		Model: FixedModelID,
	}
	// Deterministic realistic token usage with cached prefix tokens (strictly cached <= prompt).
	promptTokens := int64(320 + len(req.Messages)*95)
	cachedTokens := int64(240)
	if len(req.Messages) > 3 {
		cachedTokens = promptTokens - 110
	}
	compTokens := int64(64)
	resp.Usage.PromptTokens = promptTokens
	resp.Usage.PromptTokensDetails.CachedTokens = cachedTokens
	resp.Usage.CompletionTokens = compTokens
	resp.Usage.TotalTokens = promptTokens + compTokens

	// Step 1 (pre-fork): reproduce failure using local bash tool -> triggers formal t* fork!
	if !sawBashFail && !sawVerifyPass {
		resp.StopReason = "tool_calls"
		resp.ToolCalls = []ToolCall{{
			ID:   "call_repro",
			Name: "bash",
			Args: json.RawMessage(`{"command":"python3 -B -m unittest discover -s tests"}`),
		}}
		writeMockJSON(w, resp)
		return
	}

	// Post-fork step A: if Locator-only hint was injected, resolve it via authorized read_precedent!
	if hintLocator != "" && !sawReadPrec && !sawWrite {
		args, _ := json.Marshal(map[string]string{"locator_ref": hintLocator})
		resp.StopReason = "tool_calls"
		resp.ToolCalls = []ToolCall{{
			ID:   "call_read_prec",
			Name: "read_precedent",
			Args: args,
		}}
		writeMockJSON(w, resp)
		return
	}

	// Post-fork step B: if no hint locator (silent_control / placebo_hint / no_relevant_precedent),
	// exercise active recall tool identically to verify active Recall parity!
	if hintLocator == "" && !sawRecall && !sawWrite {
		args, _ := json.Marshal(map[string]string{"query": taskID + " error fix"})
		resp.StopReason = "tool_calls"
		resp.ToolCalls = []ToolCall{{
			ID:   "call_recall",
			Name: "recall",
			Args: args,
		}}
		writeMockJSON(w, resp)
		return
	}

	// Post-fork step C: apply workspace code edit via real write_file tool!
	if !sawWrite {
		rp := m.refPatches[taskID]
		// Deterministic engineering drill behavior:
		//   - On applicable_precedent tasks S1-01..S1-03 when hintLocator was resolved, apply good fix;
		//     without hintLocator on S1-01/S1-02 apply the naive/wrong patch so the drill exercises
		//     real discordant (n10) AND concordant (n11/n00) statistical paths!
		//   - On all other tasks apply good fix (and on S1-19 misleading precedent test verifier failure path).
		filesToWrite := rp.GoodFiles
		if (taskID == "S1-01" || taskID == "S1-02") && !sawReadPrec {
			filesToWrite = rp.CheatOrWrongFiles
		}
		if taskID == "S1-19" && !sawReadPrec {
			filesToWrite = rp.CheatOrWrongFiles
		}
		var calls []ToolCall
		keys := make([]string, 0, len(filesToWrite))
		for rel := range filesToWrite {
			keys = append(keys, rel)
		}
		slices.Sort(keys)
		for idx, rel := range keys {
			args, _ := json.Marshal(map[string]string{"path": rel, "content": filesToWrite[rel]})
			calls = append(calls, ToolCall{
				ID:   fmt.Sprintf("call_write_%d", idx+1),
				Name: "write_file",
				Args: args,
			})
		}
		resp.StopReason = "tool_calls"
		resp.ToolCalls = calls
		writeMockJSON(w, resp)
		return
	}

	// Post-fork step D: re-run public tests via local bash tool after editing.
	if !sawVerifyPass {
		resp.StopReason = "tool_calls"
		resp.ToolCalls = []ToolCall{{
			ID:   "call_verify",
			Name: "bash",
			Args: json.RawMessage(`{"command":"python3 -B -m unittest discover -s tests"}`),
		}}
		writeMockJSON(w, resp)
		return
	}

	// Done!
	resp.StopReason = "stop"
	resp.Content = fmt.Sprintf("Completed task %s after local verification.", taskID)
	writeMockJSON(w, resp)
}

func writeMockJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
