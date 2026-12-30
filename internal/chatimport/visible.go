package chatimport

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/pluginapi"
	"github.com/edynasty/LumenCortex/protocol"
)

// ValidID accepts portable source record identifiers, never paths.
func ValidID(id string) bool {
	return len(id) > 0 && len(id) <= 512 && strings.Trim(id, "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ-_.") == "" && id != "." && id != ".."
}

// Clip limits UTF-8 text to size bytes, including the ellipsis when truncated.
func Clip(text string, size int) string {
	if len(text) <= size {
		return text
	}
	if size < len("…") {
		return ""
	}
	n := size - len("…")
	for !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n] + "…"
}

// Titles also appear in the Host catalog. Do not turn paths, markup or active
// locators from a prompt into a Title, even when a source has no custom one.
func Title(text string) string {
	text, _, _ = strings.Cut(strings.TrimSpace(text), "\n")
	text = Clip(strings.Join(strings.Fields(text), " "), 240)
	if strings.ContainsAny(text, "<>/\\") || strings.IndexFunc(text, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) >= 0 {
		return ""
	}
	lower := strings.ToLower(text)
	for _, token := range []string{"http:", "https:", "file:", "data:", "javascript:", "bearer ", "api_key=", "token=", "password=", "sk-"} {
		if strings.Contains(lower, token) {
			return ""
		}
	}
	return text
}

// Renames are appended, not written back into the header. Inspect only a
// bounded tail for title metadata; never convert requests while listing.
func (s source) readTitleEdits(f *os.File, size int64, t *pluginapi.ImportTranscript) {
	const tail = 16 << 10
	offset := max(0, size-tail)
	scan := bufio.NewScanner(io.NewSectionReader(f, offset, size-offset))
	if offset > 0 {
		scan.Scan() // This may be the middle of a record.
	}
	for scan.Scan() {
		line := scan.Bytes()
		if s == Claude && bytes.Contains(line, []byte(`"custom-title"`)) {
			var edit struct{ Type, SessionID, CustomTitle string }
			if json.Unmarshal(line, &edit) == nil && edit.Type == "custom-title" && edit.SessionID == t.SourceID {
				t.Title = edit.CustomTitle
			}
		} else if s == VSCode && bytes.Contains(line, []byte(`"customTitle"`)) {
			var op struct {
				Kind int
				K    []string
				V    string
			}
			if json.Unmarshal(line, &op) == nil && len(op.K) == 1 && op.K[0] == "customTitle" {
				switch op.Kind {
				case 1:
					t.Title = op.V
				case 3:
					t.Title = ""
				}
			}
		}
	}
}

func (s source) finish(root *safefs.Root, rel string, stat os.FileInfo, t *pluginapi.ImportTranscript) {
	t.Size, t.ModTime = stat.Size(), stat.ModTime().UTC()
	if t.CreatedAt.IsZero() {
		t.CreatedAt = t.ModTime
	}
	if t.UpdatedAt.IsZero() {
		t.UpdatedAt = t.ModTime
	}
	if t.UpdatedAt.Before(t.CreatedAt) {
		t.UpdatedAt = t.CreatedAt
	}
	if s == VSCode && t.Cwd == "" {
		t.Cwd = workspaceFolder(root, rel)
	}
	if !filepath.IsAbs(t.Cwd) || len(t.Cwd) > 4096 || strings.IndexFunc(t.Cwd, unicode.IsControl) >= 0 {
		t.Cwd = ""
	}
	t.Model = Clip(t.Model, 256)
	t.Title = cmp.Or(Title(t.Title), Title(t.FirstUser))
	if t.Title == "" {
		t.Title = s.ImportSource().Name + " · " + t.CreatedAt.Format("2006-01-02 15:04")
	}
	t.Goal = t.Title
}

// AddMessage appends one already-visible user or assistant row, updating the
// preview and statistics without retaining any of the source's other fields.
func AddMessage(t *pluginapi.ImportTranscript, role, text string, at time.Time) {
	const maxRow = 256 << 10
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if len(text) > maxRow {
		text = Clip(text, maxRow)
		t.Stats.TruncatedRows++
	}
	switch role {
	case "user":
		if t.FirstUser == "" {
			t.FirstUser = Clip(text, 512)
		}
		t.Stats.UserMessages++
	case "assistant":
		t.LastAssistant = Clip(text, 512)
		t.Stats.AssistantMessages++
	default:
		return
	}
	if !at.IsZero() {
		if t.CreatedAt.IsZero() {
			t.CreatedAt = at
		}
		t.UpdatedAt = at
	}
	t.Messages = append(t.Messages, protocol.Message{Role: role, Content: text})
}
