package host

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/ipynb"
)

func TestP4WP3R2NotebookProjection(t *testing.T) {
	// Keep the result exactly at the limit, then exceed it by one byte.
	const method = hostapi.MethodNotebooksGet
	f := newP4Fixture(t, true)
	n := hostapi.NotebookView{Version: 4, Cells: []hostapi.NotebookCellView{{CellID: "c", Outputs: []hostapi.NotebookOutputRef{{ArtifactID: "ref"}}}}}
	n.Cells[0].Source = strings.Repeat("x", hostapi.MaxProjectionPageBytes-len(p4MustJSON(t, n)))
	raw, err := f.facade.encodeChecked(method, n)
	if err != nil || len(raw) != hostapi.MaxProjectionPageBytes {
		t.Fatalf("at limit: %d %v", len(raw), err)
	}
	n.Cells[0].Source += "x"
	n.Document = "{}"
	if raw, err = f.facade.encodeChecked(method, n); hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge || len(raw) != 0 {
		t.Fatalf("oversize cells: %d %v", len(raw), err)
	}
}

func TestP4WP3R2CompactExport(t *testing.T) {
	// A valid, full-size canonical upload. Even indentation can push the
	// escaped export of a backslash-heavy notebook over the unary limit.
	f := newP4EvalFixture(t, nil)
	doc := ipynb.New("")
	for _, id := range []string{"a", "b"} {
		doc.Cells = append(doc.Cells, ipynb.Cell{ID: id, CellType: "raw"})
	}
	spaces := ipynb.MaxDocumentBytes - len(p4MustJSON(t, doc))
	for i := range doc.Cells {
		doc.Cells[i].Source = ipynb.Source(strings.Repeat("\\", spaces/4))
	}
	doc.Cells[0].Source += ipynb.Source(strings.Repeat("x", spaces%4))
	data := p4MustJSON(t, doc)
	if len(data) != ipynb.MaxDocumentBytes {
		t.Fatalf("upload: %d", len(data))
	}
	var n hostapi.NotebookView
	f.call("dense", hostapi.MethodNotebooksImport, hostapi.NotebooksImportRequest{Scope: f.owner, AttachmentID: f.attachment, Title: "dense", Data: string(data)}, &n, "")
	req := hostapi.NotebooksGetRequest{Scope: f.owner, AttachmentID: f.attachment, NotebookID: n.NotebookID}
	var got hostapi.NotebookView
	raw, err := f.facade.Call(context.Background(), f.cc(""), hostapi.MethodNotebooksGet, p4MustJSON(t, req))
	if err != nil || len(raw) > hostapi.MaxProjectionPageBytes || json.Unmarshal(raw, &got) != nil || got.Document != "" || len(got.Cells) != 2 {
		t.Errorf("get: bytes=%d err=%v", len(raw), err)
	}
	var export hostapi.NotebookExportView
	raw = f.call("", hostapi.MethodNotebooksExport, hostapi.NotebooksExportRequest(req), &export, "")
	normalized, err := ipynb.Parse(export.Data)
	if err != nil || len(raw) > hostapi.MaxProjectionPageBytes || len(normalized.Cells) != 2 {
		t.Fatalf("export: bytes=%d err=%v", len(raw), err)
	}
	for i, c := range doc.Cells {
		if normalized.Cells[i].Source != c.Source || len(got.Cells) == 2 && got.Cells[i].Source != string(c.Source) {
			t.Fatalf("cell %s changed", c.ID)
		}
	}
}
