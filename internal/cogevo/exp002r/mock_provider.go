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
	reReadViaInHint  = regexp.MustCompile(`read_via=([A-Za-z0-9_]+)`)
)

// MockProvider is an offline, deterministic loopback OpenAI Chat Completions provider for
// engineering drills ONLY (explicitly reference-fixture-driven; NEVER cognitive efficacy proof!).
//
// It strictly validates standard OpenAI Chat Completions requests (tools JSON Schema, stream=false,
// assistant.tool_calls -> tool_call_id pairing, zero reasoning_content) and emits standard
// choices[0].message responses.
type MockProvider struct {
	corpusRoot string
	hits       atomic.Int64
	refPatches map[string]Stage1ReferencePatch
}

// NewMockProvider loads offline Stage 1 reference fixtures (explicitly reference-fixture-driven
// for engineering/metering drills ONLY; NEVER cognitive efficacy evidence).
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
	var req OpenAIChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":{"message":"bad json","type":"invalid_request_error"}}`, http.StatusBadRequest)
		return
	}
	if req.Model != FixedModelID {
		http.Error(w, `{"error":{"message":"wrong model","type":"invalid_request_error"}}`, http.StatusForbidden)
		return
	}
	if req.Stream {
		http.Error(w, `{"error":{"message":"streaming disabled","type":"invalid_request_error"}}`, http.StatusBadRequest)
		return
	}
	if len(req.Tools) == 0 {
		http.Error(w, `{"error":{"message":"missing OpenAI tools schema","type":"invalid_request_error"}}`, http.StatusBadRequest)
		return
	}
	// Validate strict assistant.tool_calls -> role=tool pairing on every request!
	declared := map[string]bool{}
	for _, msg := range req.Messages {
		if msg.Role == "assistant" {
			for _, tc := range msg.ToolCalls {
				declared[tc.ID] = true
			}
		}
		if msg.Role == "tool" && !declared[msg.ToolCallID] {
			http.Error(w, `{"error":{"message":"orphan tool_call_id","type":"invalid_request_error"}}`, http.StatusBadRequest)
			return
		}
	}

	taskID := ""
	for _, msg := range req.Messages {
		if msg.Role == "user" && !strings.HasPrefix(msg.Content, "[cognitive_hint:") {
			if match := reTaskIDFromUser.FindStringSubmatch(msg.Content); len(match) == 2 {
				taskID = match[1]
				break
			}
		}
	}

	var sawBashFail, sawRecall, sawReadPrec, sawWrite, sawVerifyPass bool
	var hintLocator, hintReadVia string
	for _, msg := range req.Messages {
		if strings.HasPrefix(msg.Content, "[cognitive_hint:") {
			if match := reLocatorInHint.FindStringSubmatch(msg.Content); len(match) == 2 {
				hintLocator = match[1]
			}
			if match := reReadViaInHint.FindStringSubmatch(msg.Content); len(match) == 2 {
				hintReadVia = match[1]
			}
		}
		if msg.Role == "tool" {
			switch msg.Name {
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

	promptTokens := int64(320 + len(req.Messages)*95)
	cachedTokens := int64(240)
	if len(req.Messages) > 3 {
		cachedTokens = promptTokens - 110
	}
	compTokens := int64(64)

	emit := func(finishReason, content string, calls []OpenAIToolCall) {
		wire := map[string]any{
			"id":     fmt.Sprintf("chatcmpl-mock-%s-%d", taskID, len(req.Messages)),
			"object": "chat.completion",
			"model":  FixedModelID,
			"choices": []map[string]any{{
				"index":         0,
				"finish_reason": finishReason,
				"message": map[string]any{
					"role":       "assistant",
					"content":    content,
					"tool_calls": calls,
				},
			}},
			"usage": map[string]any{
				"prompt_tokens":     promptTokens,
				"completion_tokens": compTokens,
				"total_tokens":      promptTokens + compTokens,
				"prompt_tokens_details": map[string]any{
					"cached_tokens": cachedTokens,
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire)
	}

	// Step 1 (pre-fork): reproduce failure via bash -> triggers formal t* fork!
	if !sawBashFail && !sawVerifyPass {
		emit("tool_calls", "", []OpenAIToolCall{{
			ID:   "call_repro",
			Type: "function",
			Function: OpenAIFunctionCall{
				Name:      "bash",
				Arguments: `{"command":"python3 -B -m unittest discover -s tests"}`,
			},
		}})
		return
	}

	// Post-fork step A: follow the EXACT tool name advertised in read_via=... (verifies EXP002R-ADM-02!).
	if hintLocator != "" && !sawReadPrec && !sawWrite {
		toolName := hintReadVia
		if toolName == "" {
			toolName = "read_precedent"
		}
		args, _ := json.Marshal(map[string]string{"locator_ref": hintLocator})
		emit("tool_calls", "", []OpenAIToolCall{{
			ID:   "call_read_prec",
			Type: "function",
			Function: OpenAIFunctionCall{
				Name:      toolName,
				Arguments: string(args),
			},
		}})
		return
	}

	// Post-fork step B: exercise active recall tool identically when no hint was injected.
	if hintLocator == "" && !sawRecall && !sawWrite {
		args, _ := json.Marshal(map[string]string{"query": taskID + " error fix"})
		emit("tool_calls", "", []OpenAIToolCall{{
			ID:   "call_recall",
			Type: "function",
			Function: OpenAIFunctionCall{
				Name:      "recall",
				Arguments: string(args),
			},
		}})
		return
	}

	// Post-fork step C: apply reference-fixture-driven edit (engineering drill ONLY).
	if !sawWrite {
		rp := m.refPatches[taskID]
		filesToWrite := rp.GoodFiles
		if (taskID == "S1-01" || taskID == "S1-02" || taskID == "S1-19") && !sawReadPrec {
			filesToWrite = rp.CheatOrWrongFiles
		}
		keys := make([]string, 0, len(filesToWrite))
		for rel := range filesToWrite {
			keys = append(keys, rel)
		}
		slices.Sort(keys)
		var calls []OpenAIToolCall
		for idx, rel := range keys {
			args, _ := json.Marshal(map[string]string{"path": rel, "content": filesToWrite[rel]})
			calls = append(calls, OpenAIToolCall{
				ID:   fmt.Sprintf("call_write_%d", idx+1),
				Type: "function",
				Function: OpenAIFunctionCall{
					Name:      "write_file",
					Arguments: string(args),
				},
			})
		}
		emit("tool_calls", "", calls)
		return
	}

	// Post-fork step D: run public tests via bash.
	if !sawVerifyPass {
		emit("tool_calls", "", []OpenAIToolCall{{
			ID:   fmt.Sprintf("call_verify_%d", len(req.Messages)),
			Type: "function",
			Function: OpenAIFunctionCall{
				Name:      "bash",
				Arguments: `{"command":"python3 -B -m unittest discover -s tests"}`,
			},
		}})
		return
	}

	emit("stop", fmt.Sprintf("Completed task %s after local verification.", taskID), nil)
}
