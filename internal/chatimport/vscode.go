package chatimport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/pluginapi"
)

func localFolder(raw string) string {
	if filepath.IsAbs(raw) {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "file" || u.Host != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !filepath.IsAbs(u.Path) {
		return ""
	}
	return u.Path
}

// Read only the local folder identifier beside chatSessions. Never open a
// referenced URI, .code-workspace file, attachment or extension state database.
func workspaceFolder(root *safefs.Root, rel string) string {
	if !strings.HasPrefix(rel, "workspaceStorage/") {
		return ""
	}
	file := filepath.Join(filepath.Dir(filepath.Dir(rel)), "workspace.json")
	raw, err := root.ReadFile(file, 16<<10)
	var w struct{ Folder string }
	if err != nil || json.Unmarshal(raw, &w) != nil {
		return ""
	}
	return localFolder(w.Folder)
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func vsTime(v any) time.Time {
	if ms, ok := v.(float64); ok && ms > 0 && ms < 253402300800000 {
		return time.UnixMilli(int64(ms)).UTC()
	}
	return parseTime(asString(v))
}

func vsMetadata(t *pluginapi.ImportTranscript, fields map[string]any) {
	t.SourceID = asString(fields["sessionId"])
	t.Title = asString(fields["customTitle"])
	t.Cwd = localFolder(asString(fields["workingDirectory"]))
	t.CreatedAt = vsTime(fields["creationDate"])
}

// JSONL stores an initial snapshot in {kind:0,v:...}; .json stores the
// snapshot directly. Flat snapshots can place sessionId after all requests.
func vsHeader(ctx context.Context, r io.Reader, t *pluginapi.ImportTranscript) error {
	d := json.NewDecoder(r)
	fields := make(map[string]any)
	if tok, _ := d.Token(); tok != json.Delim('{') {
		return errInvalid
	}
	var initial, requests bool
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return errInvalid
		}
		value, err := d.Token()
		if err != nil {
			return errInvalid
		}
		switch key {
		case "kind":
			if value != float64(0) {
				return errInvalid
			}
			initial = true
		case "v":
			if !initial || value != json.Delim('{') {
				return errInvalid
			}
			fields = make(map[string]any)
			initial, requests = false, false
			continue
		case "requests":
			if value != json.Delim('[') {
				return errInvalid
			}
			requests = true
			if fields["sessionId"] != nil {
				vsMetadata(t, fields)
				return nil
			}
		case "sessionId", "creationDate", "customTitle", "workingDirectory":
			fields[key.(string)] = value
		}
		// Walk past nested values without buffering an entire requests array
		// or interpreting a nested sessionId as snapshot metadata.
		if value == json.Delim('[') || value == json.Delim('{') {
			for depth := 1; depth > 0; {
				if err := ctx.Err(); err != nil {
					return err
				}
				tok, err := d.Token()
				if err != nil {
					return errInvalid
				}
				switch tok {
				case json.Delim('['), json.Delim('{'):
					depth++
				case json.Delim(']'), json.Delim('}'):
					depth--
				}
			}
		}
	}
	if !requests {
		return errInvalid
	}
	vsMetadata(t, fields)
	return nil
}

func readVS(ctx context.Context, r io.Reader, b *pluginapi.ImportBundle) error {
	d := json.NewDecoder(r)
	var state map[string]any
	if d.Decode(&state) != nil {
		return errInvalid
	}
	kind, log := state["kind"]
	if log {
		if kind != float64(0) {
			return errInvalid
		}
		state, _ = state["v"].(map[string]any)
	}
	id := asString(state["sessionId"])
	if !ValidID(id) {
		return errInvalid
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var op vsMutation
		err := d.Decode(&op)
		if errors.Is(err, io.EOF) {
			break
		}
		// Do not replay stale or partially patched requests on corrupt logs:
		// the unread operation could hide, replace or retract a message.
		if err != nil || !log || !op.apply(state) {
			return errInvalid
		}
	}
	requests, ok := state["requests"].([]any)
	if !ok || asString(state["sessionId"]) != id {
		return errInvalid
	}
	t := &b.Root
	vsMetadata(t, state)
	for _, v := range requests {
		if err := ctx.Err(); err != nil {
			return err
		}
		req, ok := v.(map[string]any)
		if !ok || req["isHidden"] == true || req["hiddenFromTranscript"] == true || req["shouldBeRemovedOnSend"] != nil && req["shouldBeRemovedOnSend"] != false {
			t.Stats.HiddenMessages++
			continue
		}
		if req["requestHiddenFromTranscript"] == true || req["isSystemInitiated"] == true {
			t.Stats.HiddenMessages++
		} else {
			message := asString(req["message"])
			if obj, ok := req["message"].(map[string]any); ok {
				message = asString(obj["text"])
			}
			AddMessage(t, "user", message, vsTime(req["timestamp"]))
		}
		if result, _ := req["result"].(map[string]any); result["errorDetails"] != nil || req["isCanceled"] == true {
			continue
		}
		if model := asString(req["modelId"]); model != "" {
			t.Model = model
		}
		var text strings.Builder
		parts, _ := req["response"].([]any)
		for _, part := range parts {
			obj, _ := part.(map[string]any)
			switch obj["kind"] {
			case nil: // VS Code serializes markdown as a bare MarkdownString.
				if obj["type"] == nil {
					text.WriteString(asString(obj["value"]))
				}
			case "markdownContent":
				md, _ := obj["content"].(map[string]any)
				text.WriteString(asString(md["value"]))
			case "thinking":
				t.Stats.ThinkingBlocks++
			}
		}
		AddMessage(t, "assistant", text.String(), vsTime(req["responseTimestamp"]))
	}
	return nil
}

// VS Code ObjectMutationLog: 1 replaces a property, 2 optionally truncates an
// array to i and then appends v, 3 deletes a property. No sparse allocation.
type vsMutation struct {
	Kind int
	K    []any
	I    *int
	V    any
}

func (op vsMutation) apply(state map[string]any) bool {
	if len(op.K) == 0 || len(op.K) > 64 {
		return false
	}
	var parent any = state
	for i, key := range op.K {
		last := i == len(op.K)-1
		switch obj := parent.(type) {
		case map[string]any:
			k, ok := key.(string)
			if !ok {
				return false
			}
			if last {
				if op.Kind == 3 {
					delete(obj, k)
					return true
				}
				obj[k], ok = op.value(obj[k])
				return ok
			}
			parent = obj[k]
		case []any:
			n, ok := key.(float64)
			if !ok || n < 0 || n >= float64(len(obj)) || float64(int(n)) != n {
				return false
			}
			if last {
				obj[int(n)], ok = op.value(obj[int(n)])
				return ok
			}
			parent = obj[int(n)]
		default:
			return false
		}
	}
	return false
}

func (op vsMutation) value(current any) (any, bool) {
	switch op.Kind {
	case 1:
		return op.V, true
	case 2:
		arr, ok := current.([]any)
		values, valid := op.V.([]any)
		if !ok && current != nil || !valid && op.V != nil {
			return nil, false
		}
		if op.I != nil {
			if *op.I < 0 || *op.I > len(arr) {
				return nil, false
			}
			arr = arr[:*op.I]
		}
		return append(arr, values...), true
	}
	return nil, false
}
