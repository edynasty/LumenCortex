//go:build darwin || linux

package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/ipynb"
)

func TestP4WP3R2NotebookHTTP(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	e, root := p4WP2TrustedDaemon(t)
	_, token := e.register(t, "wp3-notebook-http", []string{
		hostapi.CapDaemonDetach, hostapi.CapWorkspace, hostapi.CapSessionsRead, hostapi.CapSessionsWrite,
		hostapi.CapNotebooksRead, hostapi.CapNotebooksWrite, hostapi.CapReceiptsDurable, hostapi.CapExecutionRead,
	})
	client := p4WP2Dial(t, ctx, e, token)
	ws, err := client.WorkspaceOpen(ctx, hostapi.WorkspaceOpenRequest{Path: root, KeepOpen: true})
	if err != nil {
		t.Fatal(err)
	}
	scope := hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}
	sess, err := client.CreateSession(ctx, hostapi.CreateSessionRequest{Scope: scope, Goal: "notebook round trip"})
	if err != nil {
		t.Fatal(err)
	}
	scope.SessionID = sess.SessionID

	const limit = 512 << 10
	rpc := func(t *testing.T, method string, req any, cmd *hostapi.IPCCommandMeta, out any) json.RawMessage {
		t.Helper()
		raw, he, status := callDaemonRPCRawVersion(t, e.cli, token, "1.6", method, req, cmd)
		if status != http.StatusOK || he != nil {
			t.Fatalf("%s failed: HTTP %d: %v", method, status, he)
		}
		if len(raw) > limit {
			t.Fatalf("%s: HTTP response %d bytes exceeds %d", method, len(raw), limit)
		}
		var reply hostapi.IPCResponse
		if err := json.Unmarshal(raw, &reply); err != nil {
			t.Fatalf("%s: invalid envelope: %v", method, err)
		}
		if cmd != nil && (reply.Receipt == nil || reply.Receipt.CommandID != cmd.CommandID || reply.Receipt.Outcome != hostapi.OutcomeSucceeded) {
			t.Fatalf("%s: missing successful receipt for %s", method, cmd.CommandID)
		}
		if err := json.Unmarshal(reply.Result, out); err != nil {
			t.Fatalf("%s: invalid result: %v", method, err)
		}
		t.Logf("%s: HTTP %d, result=%d bytes, response=%d bytes", method, status, len(reply.Result), len(raw))
		return reply.Result
	}

	const quoted = "msg = \"hello world value 0123456789\"\n"
	for _, tc := range []struct {
		name, line  string
		lines, size int
		oversized   bool
	}{
		{"small", quoted, 1, 542, false},
		// NEON-WP3-02: preserve the exact four-cell uploads, not just their sizes.
		{"json_dict_225342", "d = {\"k1\": \"v1\", \"k2\": \"v2\"}\n", 1480, 225342, true},
		{"quoted_code_253182", quoted, 1580, 253182, true},
		{"escaped_262144", "path = \"C:\\\\tmp\\\\file\"\nprint(path)\n", 1518, 262144, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := strings.Repeat(tc.line, tc.lines)
			cells := make([]map[string]any, 4)
			for i := range cells {
				cells[i] = map[string]any{
					"id": fmt.Sprintf("cell%d", i), "cell_type": "code", "metadata": map[string]any{},
					"source": source, "outputs": []any{},
				}
			}
			raw, err := json.Marshal(map[string]any{
				"nbformat": 4, "nbformat_minor": 5, "cells": cells,
				"metadata": map[string]any{"language_info": map[string]any{"name": "python"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			data := string(raw)
			if tc.size == 262144 && len(data) < tc.size {
				// Normalization adds execution_count and per-cell language metadata.
				// Fill the upload to the limit with legal, non-stored JSON whitespace.
				data += strings.Repeat(" ", tc.size-len(data))
			}
			if len(data) != tc.size {
				t.Fatalf("upload is %d bytes, want %d", len(data), tc.size)
			}
			doc, err := ipynb.Parse(data)
			if err != nil {
				t.Fatal(err)
			}
			canonical, err := ipynb.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}

			cmd := &hostapi.IPCCommandMeta{CommandNamespace: client.Handshake().CommandNamespace, CommandID: "import-" + tc.name}
			var imported hostapi.NotebookView
			rpc(t, hostapi.MethodNotebooksImport, hostapi.NotebooksImportRequest{
				Scope: scope, AttachmentID: ws.AttachmentID, Title: tc.name, Data: data,
			}, cmd, &imported)
			if imported.NotebookID == "" || imported.SessionID != scope.SessionID || imported.Title != tc.name || imported.Version != 1 ||
				imported.UpdatedAt == "" || imported.UpdatedBy != "host" || imported.DefaultLanguage != "python" || imported.Omitted || len(imported.Cells) != len(cells) {
				t.Fatalf("notebooks.import: wrong metadata or cells (version=%d, cells=%d)", imported.Version, len(imported.Cells))
			}
			for i, cell := range imported.Cells {
				want := hostapi.NotebookCellView{
					CellID: fmt.Sprintf("cell%d", i), CellType: "code", Language: "python", Source: source, Outputs: []hostapi.NotebookOutputRef{},
				}
				if !reflect.DeepEqual(cell, want) {
					t.Fatalf("notebooks.import: cell %d changed (source bytes=%d, want %d)", i, len(cell.Source), len(source))
				}
			}

			// Measure the duplicated, escaped view before requesting it, even on a failing daemon.
			want := imported
			want.Document = canonical
			full, err := json.Marshal(want)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("upload=%d, canonical=%d, full view=%d, limit=%d bytes", len(data), len(canonical), len(full), limit)
			if (len(full) > limit) != tc.oversized {
				t.Fatalf("unexpected full view size %d, want oversized=%t", len(full), tc.oversized)
			}
			t.Run("get", func(t *testing.T) {
				var got hostapi.NotebookView
				result := rpc(t, hostapi.MethodNotebooksGet, hostapi.NotebooksGetRequest{
					Scope: scope, AttachmentID: ws.AttachmentID, NotebookID: imported.NotebookID,
				}, nil, &got)
				if tc.oversized {
					var fields map[string]json.RawMessage
					if err := json.Unmarshal(result, &fields); err != nil {
						t.Fatal(err)
					}
					if _, present := fields["document"]; present {
						t.Fatal("notebooks.get: oversized view must omit the document field")
					}
					want.Document = ""
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("notebooks.get: changed metadata, cells or document (version=%d, cells=%d, document bytes=%d, omitted=%t)", got.Version, len(got.Cells), len(got.Document), got.Omitted)
				}
			})

			var exported hostapi.NotebookExportView
			rpc(t, hostapi.MethodNotebooksExport, hostapi.NotebooksExportRequest{
				Scope: scope, AttachmentID: ws.AttachmentID, NotebookID: imported.NotebookID,
			}, nil, &exported)
			// Compare the complete normalized JSON, ignoring only export formatting and key order.
			var gotJSON, wantJSON any
			if err := json.Unmarshal([]byte(exported.Data), &gotJSON); err != nil {
				t.Fatalf("notebooks.export: invalid ipynb: %v", err)
			}
			if err := json.Unmarshal([]byte(canonical), &wantJSON); err != nil {
				t.Fatal(err)
			}
			if exported.Filename != tc.name+".ipynb" || !reflect.DeepEqual(gotJSON, wantJSON) {
				t.Fatalf("notebooks.export: changed filename or ipynb (%d bytes)", len(exported.Data))
			}
		})
	}
}
