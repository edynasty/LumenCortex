package host

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/ipynb"
	"github.com/edynasty/LumenCortex/runtime"
)

var (
	notebookCellID   = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
	notebookDigest   = regexp.MustCompile("^(sha256:)?[a-fA-F0-9]{64}$")
	notebookLanguage = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.+#-]{0,63}$")
)

func notebookValidID(id string) bool {
	return id != "." && id != ".." && p3ID.MatchString(id)
}

func notebookValidTitle(s string) bool {
	return utf8.ValidString(s) && strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= runtime.ExecutionNotebookMaxTitleChars &&
		strings.IndexFunc(s, unicode.IsControl) < 0 && !strings.ContainsAny(s, "\u2028\u2029")
}

func notebookValidCell(c hostapi.NotebookCellInput, add bool) bool {
	if !(add && c.CellID == "") && !notebookCellID.MatchString(c.CellID) {
		return false
	}
	if len(c.Source) > ipynb.MaxCellSourceBytes || !utf8.ValidString(c.Source) || strings.IndexByte(c.Source, 0) >= 0 {
		return false
	}
	switch c.CellType {
	case ipynb.CellCode:
		return c.Language == "" || notebookLanguage.MatchString(c.Language)
	case ipynb.CellMarkdown, ipynb.CellRaw:
		return c.Language == ""
	default:
		return false
	}
}

// Parse normalizes a missing format or cells for in-process editors. An upload
// must actually be a v4 notebook, not an arbitrary JSON object or a path.
func notebookValidImport(data string) bool {
	if data == "" || len(data) > runtime.ExecutionNotebookMaxImportBytes || !utf8.ValidString(data) {
		return false
	}
	var shape struct {
		Format int `json:"nbformat"`
		Minor  int `json:"nbformat_minor"`
		Cells  []struct {
			ID     string          `json:"id"`
			Source json.RawMessage `json:"source"`
		} `json:"cells"`
	}
	if json.Unmarshal([]byte(data), &shape) != nil || shape.Format != ipynb.Format || shape.Minor < 0 || shape.Cells == nil || len(shape.Cells) > ipynb.MaxCells {
		return false
	}
	seen := make(map[string]bool, len(shape.Cells))
	for _, cell := range shape.Cells {
		if len(cell.Source) == 0 || (cell.Source[0] != '"' && cell.Source[0] != '[') {
			return false
		}
		if cell.ID != "" {
			if !notebookCellID.MatchString(cell.ID) || seen[cell.ID] {
				return false
			}
			seen[cell.ID] = true
		}
	}
	doc, err := ipynb.Parse(data)
	if err != nil {
		return false
	}
	if lang := doc.DefaultLanguage(); lang != "" && !notebookLanguage.MatchString(lang) {
		return false
	}
	for _, c := range doc.Cells {
		if strings.IndexByte(string(c.Source), 0) >= 0 {
			return false
		}
		if lang := doc.CellLanguage(c); lang != "" && !notebookLanguage.MatchString(lang) {
			return false
		}
	}
	// Normalizing generated IDs and metadata can push even a bounded upload
	// over the store limit. Use exactly the same fitting rules as import.
	_, err = ipynb.Fit(&doc)
	return err == nil
}

// validP4NotebookRequest runs before workspace admission or receipt reservation.
// Scope, attachment, required keys and strict wire decoding are checked centrally.
func validP4NotebookRequest(v any) bool {
	switch r := v.(type) {
	case *hostapi.NotebooksRuntimesRequest:
		return r != nil
	case *hostapi.NotebooksListRequest:
		return r != nil
	case *hostapi.NotebooksGetRequest:
		return r != nil && notebookValidID(r.NotebookID)
	case *hostapi.NotebooksCreateRequest:
		return r != nil && notebookValidTitle(r.Title) && (r.Language == "" || notebookLanguage.MatchString(r.Language))
	case *hostapi.NotebooksDeleteRequest:
		return r != nil && notebookValidID(r.NotebookID)
	case *hostapi.NotebooksImportRequest:
		return r != nil && notebookValidTitle(r.Title) && notebookValidImport(r.Data)
	case *hostapi.NotebooksExportRequest:
		return r != nil && notebookValidID(r.NotebookID)
	case *hostapi.NotebooksCellAddRequest:
		return r != nil && notebookValidID(r.NotebookID) && r.ExpectedVersion >= 1 && r.Index >= 0 && r.Index < ipynb.MaxCells && notebookValidCell(r.Cell, true)
	case *hostapi.NotebooksCellUpdateRequest:
		return r != nil && notebookValidID(r.NotebookID) && r.ExpectedVersion >= 1 && notebookValidCell(r.Cell, false)
	case *hostapi.NotebooksCellDeleteRequest:
		return r != nil && notebookValidID(r.NotebookID) && r.ExpectedVersion >= 1 && notebookCellID.MatchString(r.CellID)
	case *hostapi.NotebooksCellMoveRequest:
		return r != nil && notebookValidID(r.NotebookID) && r.ExpectedVersion >= 1 && r.Index >= 0 && r.Index < ipynb.MaxCells && notebookCellID.MatchString(r.CellID)
	case *hostapi.NotebooksCellRunRequest:
		return r != nil && notebookValidID(r.NotebookID) && notebookCellID.MatchString(r.CellID)
	case *hostapi.NotebooksRunRequest:
		return r != nil && notebookValidID(r.NotebookID)
	case *hostapi.NotebooksInterruptRequest:
		return r != nil && notebookValidID(r.NotebookID)
	case *hostapi.NotebooksKernelsRequest:
		return r != nil
	case *hostapi.NotebooksRunsRequest:
		return r != nil
	case *hostapi.NotebooksResourcesRequest:
		return r != nil
	case *hostapi.NotebooksKernelControlRequest:
		return r != nil && notebookLanguage.MatchString(r.Language) && (r.Action == hostapi.KernelActionReset || r.Action == hostapi.KernelActionClose)
	case *hostapi.NotebooksArtifactLiveRequest:
		return r != nil && notebookValidID(r.EvalSessionID) && notebookValidID(r.ArtifactID)
	case *hostapi.NotebooksArtifactStoredRequest:
		return r != nil && notebookDigest.MatchString(r.ArtifactID)
	default:
		return false
	}
}
