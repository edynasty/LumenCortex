package toolset

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

type extensionNotes struct {
	stubNotebooks
	writes   int
	writeErr error
}

func (n *extensionNotes) Update(_ context.Context, u NotebookUpdate) (any, error) {
	n.writes++
	if n.writeErr != nil {
		return nil, n.writeErr
	}
	if u.Expected != -1 {
		return nil, &NotebookConflict{CurrentVersion: 7}
	}
	return map[string]any{"body": u.Content}, nil
}

func TestExtensionGatewayUsesOriginalHandlersAndImmutableCatalog(t *testing.T) {
	ctx := t.Context()
	set, err := New(Options{Workspace: t.TempDir(), Policy: PolicyReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	active := false
	store := &extensionNotes{}
	if err := set.BindExtensions(ExtensionOptions{Notebook: store, Access: func(_ context.Context, domain string, describe bool) error {
		if domain != "notebook" {
			t.Fatalf("unexpected domain: %s", domain)
		}
		if describe {
			active = true
		}
		if !active {
			return ErrExtensionInactive
		}
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	prefix := func() []byte {
		t.Helper()
		raw, err := json.Marshal(set.Specs(nil))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	before := prefix()
	if bytes.Count(before, []byte(`"name":"use_extension"`)) != 1 || bytes.Contains(before, []byte("notebook_update")) {
		t.Fatalf("unexpected provider surface: %s", before)
	}
	params := map[string]any{"notebook": "notes", "op": "create", "content": "test"}
	call := map[string]any{"action": "call", "extension": "notebook", "method": "notebook_update", "params": params}
	if r, err := set.Execute(ctx, ToolUseExtension, call, nil); err != nil || !r.Denied || store.writes != 0 {
		t.Fatalf("unactivated call: %+v err=%v writes=%d", r, err, store.writes)
	}
	result, err := set.Execute(ctx, ToolUseExtension, map[string]any{"action": "describe", "extension": "notebook"}, nil)
	if err != nil || !result.OK {
		t.Fatalf("describe: %+v, %v", result, err)
	}
	var catalog struct {
		Methods []protocol.ToolSpec `json:"methods"`
	}
	if err := json.Unmarshal([]byte(result.Content), &catalog); err != nil {
		t.Fatal(err)
	}
	original, err := New(Options{Workspace: t.TempDir(), Policy: PolicyReadOnly, Notebook: store})
	if err != nil {
		t.Fatal(err)
	}
	var want []protocol.ToolSpec
	for _, spec := range original.Specs(nil) {
		if strings.HasPrefix(spec.Name, "notebook_") {
			want = append(want, spec)
		}
	}
	gotJSON, _ := json.Marshal(catalog.Methods)
	wantJSON, _ := json.Marshal(want)
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Fatalf("incomplete notebook schemas: %s, want %s", gotJSON, wantJSON)
	}
	gateway := set.Specs([]string{ToolUseExtension})
	t.Logf("notebook schema estimates: direct=%d gateway=%d describe tool row=%d", window.Estimate(want), window.Estimate(gateway), window.Estimate(protocol.Message{Role: "tool", Name: ToolUseExtension, ToolCallID: "describe", Content: result.Content}))
	list := map[string]any{"action": "call", "extension": "notebook", "method": "notebook_list"}
	if method, values := ResolveExtension(ToolUseExtension, list); method != "notebook_list" || values == nil || len(values) != 0 {
		t.Fatalf("omitted params lost method identity: %q %+v", method, values)
	}
	if r, err := set.Execute(ctx, ToolUseExtension, list, nil); err != nil || !r.OK {
		t.Fatalf("omitted params: %+v, %v", r, err)
	}
	if _, err := set.Execute(ctx, "notebook_update", params, nil); err == nil {
		t.Fatal("method became callable outside the gateway")
	}
	for _, forged := range []map[string]any{
		{"action": "describe", "extension": "notebook", "params": map[string]any{}},
		{"action": "call", "extension": "notebook", "method": "notebook_list", "params": nil},
		{"action": "call", "extension": "notebook", "method": "notebook_list", "session_id": "other"},
		{"action": "call", "extension": "notebook", "method": "notebook_update"},
		{"action": "call", "extension": "notebook", "method": "notebook_update", "params": map[string]any{"notebook": "n", "op": "replace", "content": "x"}},
		{"action": "call", "extension": "debugger", "method": "notebook_update", "params": params},
		{"action": "call", "extension": "notebook", "method": "bash", "params": params},
		{"action": "call", "extension": "notebook", "method": "notebook_update", "params": params, "session_id": "other"},
		{"action": "call", "extension": "notebook", "method": "notebook_update", "params": nil},
		{"action": "call", "extension": "notebook", "method": "notebook_update", "params": map[string]any{"notebook": "n", "op": "create"}},
		{"action": "call", "extension": "notebook", "method": "notebook_update", "params": map[string]any{"notebook": "n", "op": "create", "content": "x", "session_id": "other"}},
	} {
		if r, err := set.Execute(ctx, ToolUseExtension, forged, nil); err != nil || r.OK || !r.Denied || !json.Valid([]byte(r.Content)) || store.writes != 0 {
			t.Fatalf("forged call reached a handler: %v, %+v, %v", forged, r, err)
		}
	}
	result, err = set.Execute(ctx, ToolUseExtension, call, nil)
	if err != nil || !result.OK || result.Content != `{"body":"test"}` || store.writes != 1 {
		t.Fatalf("read-only state update: %+v, %v", result, err)
	}
	params["op"], params["expected_version"] = "replace", float64(1)
	result, err = set.Execute(ctx, ToolUseExtension, call, nil)
	if err != nil || result.OK || !strings.Contains(result.Content, `"currentVersion":7`) {
		t.Fatalf("conflict was not preserved: %+v, %v", result, err)
	}
	store.writeErr = errors.New("write receipt lost")
	if r, err := set.Execute(ctx, ToolUseExtension, call, nil); !errors.Is(err, store.writeErr) || r.Denied || store.writes != 3 {
		t.Fatalf("uncertain write treated as a validation failure: %+v, %v", r, err)
	}
	if !bytes.Equal(before, prefix()) {
		t.Fatal("activation or dispatch changed provider schemas or order")
	}
}

func TestExtensionAdmissionCannotBeWidenedByWorkflow(t *testing.T) {
	for _, tc := range []struct {
		name              string
		allow, deny, step []string
	}{
		{"gateway only", []string{ToolUseExtension}, nil, nil},
		{"method only", []string{"notebook_update"}, nil, nil},
		{"gateway denied", nil, []string{ToolUseExtension}, nil},
		{"method denied", nil, []string{"notebook_update"}, []string{ToolUseExtension, "notebook_update"}},
		{"workflow method only", nil, nil, []string{"notebook_update"}},
		{"workflow list only", nil, nil, []string{ToolUseExtension, "notebook_list"}},
		{"workflow none", nil, nil, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set, err := New(Options{Workspace: t.TempDir(), Policy: PolicyFull})
			if err != nil {
				t.Fatal(err)
			}
			store := &extensionNotes{}
			activated := false
			err = set.BindExtensions(ExtensionOptions{Notebook: store, Allow: tc.allow, Deny: tc.deny,
				Access: func(_ context.Context, _ string, describe bool) error { activated = describe; return nil },
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx := WithExtensionAllowlist(t.Context(), tc.step)
			desc, err := set.Execute(ctx, ToolUseExtension, map[string]any{"action": "describe", "extension": "notebook"}, nil)
			if err != nil || strings.Contains(desc.Content, "notebook_update") || (desc.Denied && activated) {
				t.Fatalf("describe disclosed or activated a withheld method: %+v %v", desc, err)
			}
			if tc.step == nil && slices.Contains(set.ExtensionMethods(), "notebook_update") {
				t.Fatal("reservation includes a denied method")
			}
			call := map[string]any{"action": "call", "extension": "notebook", "method": "notebook_update", "params": map[string]any{"notebook": "n", "op": "create", "content": "x"}}
			r, err := set.Execute(ctx, ToolUseExtension, call, nil)
			if err != nil || !r.Denied || store.writes != 0 {
				t.Fatalf("write escaped restrictions: %+v, %v", r, err)
			}
		})
	}
}
