package toolset

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

type batchReadRow struct {
	Index                     int
	OK                        bool
	Path, Content, Rev, Error string
	Bytes                     int64
	Truncated, Anchors        bool
}

func readBatchRows(t *testing.T, set *Set, files ...any) []batchReadRow {
	t.Helper()
	out := callTool(t, set, "read_file", map[string]any{"files": files})
	if out.MutatesWorkspace || len(out.Content) > maxReadBytes {
		t.Fatalf("batch mutated workspace or exceeded output limit: %d bytes, mutation=%t", len(out.Content), out.MutatesWorkspace)
	}
	var response struct{ Results []batchReadRow }
	if err := json.Unmarshal([]byte(out.Content), &response); err != nil || len(response.Results) != len(files) {
		t.Fatalf("want one result per input: %v, got %d rows", err, len(response.Results))
	}
	ok := true
	for i, row := range response.Results {
		if row.Index != i || row.OK != (row.Error == "") {
			t.Fatalf("row %d: index=%d, ok=%t, error=%q", i, row.Index, row.OK, row.Error)
		}
		ok = ok && row.OK
	}
	if out.OK != ok {
		t.Fatalf("batch OK=%t, want %t", out.OK, ok)
	}
	return response.Results
}

func TestReadFileBatchSchema(t *testing.T) {
	set := newEditingSet(t, t.TempDir())
	spec := set.Specs([]string{"read_file"})[0]
	params := spec.Parameters
	if spec.Permission != "read" || spec.MutatesWorkspace || params["type"] != "object" || params["additionalProperties"] != false || params["required"] != nil || params["oneOf"] != nil || params["anyOf"] != nil {
		t.Fatalf("expected a read-only object schema accepting either form: %+v", spec)
	}
	props := params["properties"].(map[string]any)
	files := props["files"].(map[string]any)
	item := files["items"].(map[string]any)
	required := item["required"].([]string)
	if files["type"] != "array" || files["minItems"] != 1 || files["maxItems"] != 8 || item["type"] != "object" || item["additionalProperties"] != false || len(required) != 1 || required[0] != "path" {
		t.Fatalf("files schema: %v", files)
	}
	fields := item["properties"].(map[string]any)
	if len(fields) != 4 {
		t.Fatalf("unexpected read fields: %v", fields)
	}
	for _, key := range []string{"path", "start_line", "end_line", "anchors"} {
		if props[key] == nil || fields[key] == nil {
			t.Errorf("missing %s in flat or batch form", key)
		}
	}
}

func TestReadFileImageMagicAndGrants(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	address := protocol.ToolCall{Name: "read_file", ID: `local"<&>`}
	ctx := protocol.WithToolCallID(t.Context(), address.ID)
	vision := WithToolImages(ctx, address, 1)
	canvas := image.NewGray(image.Rect(0, 0, 12, 15))
	var p, j, g bytes.Buffer
	if err := png.Encode(&p, canvas); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&j, canvas, nil); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&g, canvas, nil); err != nil {
		t.Fatal(err)
	}
	webp, err := base64.StdEncoding.DecodeString("UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoMAA8AAgA0JaQAA3AA/vv9UAA=")
	if err != nil {
		t.Fatal(err)
	}
	for mime, raw := range map[string][]byte{"image/png": p.Bytes(), "image/jpeg": j.Bytes(), "image/gif": g.Bytes(), "image/webp": webp} {
		t.Run(mime, func(t *testing.T) {
			const path = "image.txt"
			writeTestFile(t, root, path, string(raw))
			read := func(ctx context.Context) protocol.ToolResult {
				t.Helper()
				res, err := set.Execute(ctx, "read_file", map[string]any{"path": path}, nil)
				var meta struct {
					MediaType, Rev, Content string
					Width, Height, Bytes    int
				}
				if err != nil || !res.OK || json.Unmarshal([]byte(res.Content), &meta) != nil || meta.MediaType != mime || meta.Bytes != len(raw) ||
					meta.Width != 12 || meta.Height != 15 || meta.Rev != "" || meta.Content != "" || set.edit.LatestRev(set.actor(), filepath.Join(root, path)) != "" {
					t.Fatalf("invalid image metadata or text revision: %v", err)
				}
				return res
			}
			full := read(vision)
			data := base64.StdEncoding.EncodeToString(raw)
			if len(full.Images) != 1 || full.Images[0].MIMEType != mime || full.Images[0].Data != data || strings.Contains(full.Content, data) {
				t.Fatal("misrouted local image")
			}
			cost := window.Estimate(full.Content) + window.Estimate(protocol.ToolImageMessage(address.Name, address.ID, full.Images))
			if exact := read(WithResultBudget(vision, cost)); len(exact.Images) != 1 {
				t.Fatal("dropped an exactly fitting image")
			}
			for reason, fallback := range map[string]context.Context{
				"no vision": ctx,
				"no slots":  WithToolImages(ctx, address, 0),
				"nested":    protocol.WithToolCallID(vision, "child"),
				"eval":      evalapi.WithCallDepth(vision, 1),
				"wrong id":  WithToolImages(ctx, protocol.ToolCall{ID: "other", Name: "read_file"}, 1),
				"MCP grant": WithToolImages(ctx, protocol.ToolCall{ID: address.ID, Name: "mcp__s__read"}, 1),
				"budget":    WithResultBudget(vision, cost-1),
			} {
				if got := read(fallback); len(got.Images) != 0 || got.Content != full.Content {
					t.Errorf("%s: expected only metadata", reason)
				}
			}
		})
	}
}

func TestReadFileTextWithGIFSignature(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	ctx := WithToolImages(protocol.WithToolCallID(t.Context(), "read"), protocol.ToolCall{Name: "read_file", ID: "read"}, 1)
	for _, sig := range []string{"GIF87a", "GIF89a"} {
		writeTestFile(t, root, sig, sig+"\n")
		for _, anchors := range []bool{false, true} {
			out, err := set.Execute(ctx, "read_file", map[string]any{"path": sig, "anchors": anchors}, nil)
			if err != nil || !out.OK || len(out.Images) != 0 || !strings.Contains(out.Content, sig) || set.edit.LatestRev(set.actor(), filepath.Join(root, sig)) == "" || anchors && !strings.Contains(out.Content, "|"+sig) {
				t.Errorf("text read lost revision or content (anchors=%t): %v, %s", anchors, err, out.Content)
			}
		}
	}
}

func TestReadFileImageLimitsAndBatch(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	ctx := WithToolImages(protocol.WithToolCallID(t.Context(), "pics"), protocol.ToolCall{ID: "pics", Name: "read_file"}, 1)
	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewGray(image.Rect(0, 0, 5, 3))); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, root, "pic", raw.String())
	writeTestFile(t, root, "text.png", "ordinary text")
	file := map[string]any{"path": "pic"}
	text := map[string]any{"path": "text.png", "anchors": true}
	batch := map[string]any{"files": []any{file, text, file}}
	out, err := set.Execute(ctx, "read_file", batch, nil)
	if err != nil || !out.OK || len(out.Images) != 1 || strings.Count(out.Content, `"mediaType":"image/png"`) != 2 || !strings.Contains(out.Content, "|ordinary text") {
		t.Fatalf("mixed batch lost metadata, image cap or text anchors: %v", err)
	}
	bad := map[string]any{"files": []any{file, map[string]any{"path": "missing"}}}
	if out, err := set.Execute(ctx, "read_file", bad, nil); err != nil || out.OK || len(out.Images) != 0 || !strings.Contains(out.Content, `"mediaType":"image/png"`) {
		t.Fatal("failed group exposed pixels or dropped a valid summary")
	}
	if out, err := set.Execute(ctx, "read_file", map[string]any{"path": "pic", "start_line": 1}, nil); err == nil || out.OK || len(out.Images) != 0 {
		t.Fatal("image accepted as an anchored read")
	}
	path := filepath.Join(root, "pic")
	if err := os.Truncate(path, editing.MaxFileBytes+1); err != nil {
		t.Fatal(err)
	}
	out, err = set.Execute(ctx, "read_file", file, nil)
	if err != nil || !out.OK || len(out.Images) != 1 || out.Images[0].MIMEType != "image/jpeg" || !strings.Contains(out.Content, `"bytes":4194305`) {
		t.Fatalf("single image was not normalized from the complete file above the edit cap: %v", err)
	}
	if err := os.Truncate(path, protocol.MaxImageBytes); err != nil {
		t.Fatal(err)
	}
	if rows := readBatchRows(t, set, file); rows[0].Error != errBatchSourceLimit.Error() {
		t.Fatal("oversized batch bypassed the aggregate source limit")
	}
	out, err = set.Execute(t.Context(), "read_file", file, nil)
	if err != nil || !out.OK || !strings.Contains(out.Content, `"bytes":10485760`) || len(out.Images) != 0 {
		t.Fatalf("single image should use the image cap, not the text edit limit: %v", err)
	}
	if err := os.Truncate(path, protocol.MaxImageBytes+1); err != nil {
		t.Fatal(err)
	}
	if out, err := set.Execute(ctx, "read_file", file, nil); err == nil || out.OK || len(out.Images) != 0 || out.Content != "" {
		t.Fatal("image above the attachment limit escaped as text or pixels")
	}
}

func TestReadFileBatchImagesAreAReceiptPrefix(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	for name, side := range map[string]int{"large": 1000, "small": 1} {
		var raw bytes.Buffer
		if err := png.Encode(&raw, image.NewGray(image.Rect(0, 0, side, side))); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, root, name, raw.String())
	}
	call := protocol.ToolCall{ID: "pics", Name: "read_file"}
	ctx := WithToolImages(protocol.WithToolCallID(t.Context(), call.ID), call, 2)
	for _, tc := range []struct {
		first, second string
		want          int
	}{{"large", "small", 0}, {"small", "large", 1}} {
		args := map[string]any{"files": []map[string]any{{"path": tc.first}, {"path": tc.second}}}
		out, err := set.Execute(WithResultBudget(ctx, 1500), call.Name, args, nil)
		var batch struct{ Results []batchReadRow }
		if err != nil || !out.OK || json.Unmarshal([]byte(out.Content), &batch) != nil || len(batch.Results) != 2 ||
			batch.Results[0].Path != tc.first || batch.Results[1].Path != tc.second || strings.Count(out.Content, `"mediaType":"image/png"`) != 2 {
			t.Fatalf("missing or reordered image receipts: %v, %s", err, out.Content)
		}
		if len(out.Images) != tc.want {
			t.Fatalf("%s first: got %d attachments, want a prefix of %d", tc.first, len(out.Images), tc.want)
		}
		if tc.want == 1 {
			if w, h := out.Images[0].BudgetDimensions(); w != 1 || h != 1 {
				t.Fatalf("expected the first image, got %dx%d", w, h)
			}
		}
	}
}

func TestReadFileImageChargesNormalizedPixelsAndRetainsSourceReceipt(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewGray(image.Rect(0, 0, 3000, 120))); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, root, "pic", raw.String())
	file := map[string]any{"path": "pic"}
	call := protocol.ToolCall{ID: "pic", Name: "read_file"}
	ctx := WithToolImages(protocol.WithToolCallID(t.Context(), call.ID), call, 1)
	for _, args := range []map[string]any{file, {"files": []any{file}}} {
		meta, err := set.Execute(t.Context(), call.Name, args, nil)
		if err != nil || !meta.OK || !strings.Contains(meta.Content, `"width":3000`) || !strings.Contains(meta.Content, `"mediaType":"image/png"`) {
			t.Fatalf("source receipt: %v", err)
		}
		cost := window.Estimate(meta.Content) + window.Estimate(protocol.ToolImageMessage(call.Name, call.ID, nil)) + window.ImageTokens(1568, 63)
		out, err := set.Execute(WithResultBudget(ctx, cost), call.Name, args, nil)
		if err != nil || !out.OK || out.Content != meta.Content || len(out.Images) != 1 || out.Images[0].MIMEType != "image/jpeg" {
			t.Fatalf("lost normalized attachment at its exact tile budget: %v", err)
		}
		if w, h := out.Images[0].BudgetDimensions(); w != 1568 || h != 63 {
			t.Fatalf("wrong attachment dimensions: %dx%d", w, h)
		}
		out, err = set.Execute(WithResultBudget(ctx, cost-1), call.Name, args, nil)
		if err != nil || !out.OK || out.Content != meta.Content || len(out.Images) != 0 {
			t.Fatalf("exceeded the normalized tile budget: %v", err)
		}
	}
	writeTestFile(t, root, "pic", raw.String()[:raw.Len()-16])
	if out, err := set.Execute(ctx, call.Name, file, nil); err == nil || out.OK || len(out.Images) != 0 {
		t.Fatal("read_file admitted an image with corrupt pixels")
	}
}

func TestReadFileImageLongJPEGHeaderUsesWindowPrice(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewGray(image.Rect(0, 0, 12, 15)), nil); err != nil {
		t.Fatal(err)
	}
	// Four APP1 segments push the canvas past the estimator's bounded prefix.
	var data bytes.Buffer
	data.Write(jpg.Bytes()[:2])
	payload := make([]byte, 65533)
	for range 4 {
		data.WriteString("\xff\xe1\xff\xff")
		data.Write(payload)
	}
	data.Write(jpg.Bytes()[2:])
	writeTestFile(t, root, "large.jpg", data.String())
	ctx := WithToolImages(protocol.WithToolCallID(t.Context(), "jpeg"), protocol.ToolCall{ID: "jpeg", Name: "read_file"}, 1)
	for _, c := range []context.Context{t.Context(), WithResultBudget(ctx, 8192)} {
		out, err := set.Execute(c, "read_file", map[string]any{"path": "large.jpg"}, nil)
		if err != nil || !out.OK || len(out.Images) != 0 || !strings.Contains(out.Content, `"width":12`) || !strings.Contains(out.Content, `"height":15`) {
			t.Fatalf("long header lost metadata or escaped the conservative tile budget: %v", err)
		}
	}
}

func TestReadFileImageSymlinkConfinement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink privileges vary on Windows")
	}
	f := newGuardFixture(t)
	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	ctx := WithToolImages(protocol.WithToolCallID(t.Context(), "pic"), protocol.ToolCall{ID: "pic", Name: "read_file"}, 1)
	for name, dir := range map[string]string{"inside": f.ws, "protected": f.insideExt, "outside": t.TempDir()} {
		writeTestFile(t, dir, "image", raw.String())
		if err := os.Symlink(filepath.Join(dir, "image"), filepath.Join(f.ws, name)); err != nil {
			t.Fatal(err)
		}
		out, err := f.set.Execute(ctx, "read_file", map[string]any{"path": name}, nil)
		if name == "inside" {
			if err != nil || !out.OK || len(out.Images) != 1 {
				t.Fatalf("safe image link rejected: %v", err)
			}
		} else if err == nil || out.OK || len(out.Images) != 0 || out.Content != "" {
			t.Fatalf("%s link leaked image or metadata", name)
		}
	}
}

func TestReadFileRejectsBinary(t *testing.T) {
	for _, tc := range []struct {
		path, data string
		anchors    bool
	}{
		{"assets/image.png", "\x89PNG\r\n\x1a\n\x00" + strings.Repeat("\xff", 95041-9), false},
		{"program", "\x7fELF\x02\x01\x01\x00", false},
		{"notes.txt", "one\ntwo\x00three", true},
		{"late.txt", strings.Repeat("a", maxReadBytes) + "\x00", false},
		{"oversized", strings.Repeat("a", maxReadBytes-1) + "\x00" + strings.Repeat("b", editing.MaxFileBytes+1-maxReadBytes), false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			root := t.TempDir()
			set := newEditingSet(t, root)
			writeTestFile(t, root, tc.path, tc.data)
			path := filepath.Join(root, tc.path)
			out, err := set.Execute(t.Context(), "read_file", map[string]any{"path": path, "anchors": tc.anchors}, nil)
			if err == nil || out.OK || out.Content != "" || set.edit.LatestRev(set.actor(), path) != "" {
				t.Fatalf("binary returned or registered: ok=%t content bytes=%d err=%v", out.OK, len(out.Content), err)
			}
			for _, part := range []string{tc.path, strconv.Itoa(len(tc.data)) + " bytes", "text files", "binary", "NUL", "metadata"} {
				if !strings.Contains(err.Error(), part) || strings.Contains(err.Error(), root) {
					t.Fatalf("expected relative path and binary guidance, missing %q or leaked root: %v", part, err)
				}
			}
		})
	}
}

func TestReadFileBatchBinarySourceBudget(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	writeTestFile(t, root, "asset", "\x00")
	if err := os.Truncate(filepath.Join(root, "asset"), editing.MaxFileBytes); err != nil {
		t.Fatal(err)
	}
	// The first binary block and the next two text files exactly fill the source budget.
	const plain, first = "v1\n", "visible\n"
	writeTestFile(t, root, "out.bin", plain)
	writeTestFile(t, root, "tail", first+strings.Repeat("t", editing.MaxFileBytes-maxReadBytes-len(plain)-len(first)))
	writeTestFile(t, root, "extra", "x")
	rows := readBatchRows(t, set, map[string]any{"path": "asset"}, map[string]any{"path": "out.bin"},
		map[string]any{"path": "tail", "end_line": 1}, map[string]any{"path": "extra"})
	bad := rows[0]
	if bad.OK || bad.Content != "" || bad.Rev != "" || !strings.Contains(bad.Error, "NUL") || !strings.Contains(bad.Error, "asset") || !strings.Contains(bad.Error, "4194304 bytes") {
		t.Fatalf("missing binary error or exposed data: error=%q content bytes=%d", bad.Error, len(bad.Content))
	}
	if !rows[1].OK || rows[1].Content != plain || rows[1].Rev != editing.RevOf([]byte(plain)) || !rows[2].OK || !strings.Contains(rows[2].Content, "|visible\n") {
		t.Fatalf("lost a text result after binary refusal: %q, %q", rows[1].Error, rows[2].Error)
	}
	if rows[3].Error != errBatchSourceLimit.Error() {
		t.Fatalf("binary bytes not charged: %+v", rows[3])
	}
	for i, name := range []string{"asset", "out.bin", "tail", "extra"} {
		if got := set.edit.LatestRev(set.actor(), filepath.Join(root, name)); got != rows[i].Rev || (got != "") != rows[i].OK {
			t.Errorf("%s: snapshot %q does not match returned view", name, got)
		}
	}
}

func TestReadFileEmptyAndMalformedText(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	writeTestFile(t, root, "empty", "")
	out := callTool(t, set, "read_file", map[string]any{"path": "empty"})
	var row batchReadRow
	if err := json.Unmarshal([]byte(out.Content), &row); err != nil || !out.OK || row.Bytes != 0 || row.Content != "" || row.Truncated ||
		row.Rev != editing.RevOf(nil) || set.edit.LatestRev(set.actor(), filepath.Join(root, "empty")) != row.Rev {
		t.Fatalf("empty file: %s, %v", out.Content, err)
	}
	writeTestFile(t, root, "legacy", "\xff")
	if _, err := set.Execute(t.Context(), "read_file", map[string]any{"path": "legacy", "anchors": true}, nil); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("malformed anchored text: %v", err)
	}
	out = callTool(t, set, "read_file", map[string]any{"path": "legacy"})
	if err := json.Unmarshal([]byte(out.Content), &row); err != nil || !out.OK || row.Content != "\ufffd" || row.Rev != editing.RevOf([]byte{0xff}) {
		t.Fatalf("malformed plain text: %s, %v", out.Content, err)
	}
}

func TestReadFileFlatKeepsSingleFileLimits(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	text := strings.Repeat("x", maxReadBytes+1)
	writeTestFile(t, root, "p", text)
	plain := callTool(t, set, "read_file", map[string]any{"path": "p"})
	var view batchReadRow
	if err := json.Unmarshal([]byte(plain.Content), &view); err != nil || !plain.OK || !view.Truncated || view.Content != text[:maxReadBytes] || view.Bytes != int64(len(text)) || view.Rev == "" {
		t.Fatalf("plain read lost its bounded prefix or revision: %v", err)
	}
	rev, anchored := readAnchors(t, set, "p", nil)
	if rev != view.Rev || !strings.HasPrefix(anchored, "@@ p rev=") || !strings.HasSuffix(anchored, "|"+text+"\n") {
		t.Fatal("flat anchored read was wrapped or cut by the batch limit")
	}
}

func TestReadFileFlatUTF8Boundary(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	for _, suffix := range []string{"é", "界", "𐐀"} {
		for n := 1; n <= len(suffix); n++ {
			prefix := strings.Repeat("x", maxReadBytes-n)
			text := prefix + suffix + "!"
			if n == len(suffix) {
				prefix += suffix
			}
			writeTestFile(t, root, "p", text)
			out := callTool(t, set, "read_file", map[string]any{"path": "p"})
			var row batchReadRow
			if err := json.Unmarshal([]byte(out.Content), &row); err != nil || !out.OK || !row.Truncated || row.Bytes != int64(len(text)) || row.Rev != editing.RevOf([]byte(text)) || row.Content != prefix {
				t.Fatalf("cut %d bytes into %q: got %d bytes, want %d, err=%v", n, suffix, len(row.Content), len(prefix), err)
			}
		}
	}
}

func TestReadFileBatchFitsEncodedPrefix(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"exact", strings.Repeat("p", maxReadBytes)},
		{"large", strings.Repeat("p", 3*maxReadBytes)},
		{"escaped", strings.Repeat("\n\"\\\r\b\f\t<&>\x01\u2028\u2029", 6144)},
		{"multibyte", strings.Repeat("界𐐀é", 16000)},
		{"malformed", strings.Repeat("\xff", 32<<10)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			set := newEditingSet(t, root)
			writeTestFile(t, root, "p", tc.text)
			out := callTool(t, set, "read_file", map[string]any{"files": []any{map[string]any{"path": "p"}}})
			var body struct{ Results []batchReadRow }
			if err := json.Unmarshal([]byte(out.Content), &body); err != nil || !out.OK || len(body.Results) != 1 || !utf8.ValidString(out.Content) || len(out.Content) > maxReadBytes {
				t.Fatalf("want a whole successful batch, ok=%t, bytes=%d, err=%v", out.OK, len(out.Content), err)
			}
			row := body.Results[0]
			if !row.OK || row.Index != 0 || row.Path != "p" || row.Anchors || !row.Truncated || row.Bytes != int64(len(tc.text)) || row.Rev != editing.RevOf([]byte(tc.text)) {
				t.Fatal("truncated plain read lost metadata or used a partial revision")
			}
			snap, err := set.edit.SnapshotFor(set.actor(), filepath.Join(root, "p"), row.Rev)
			if err != nil || snap.SeenLine(1) {
				t.Fatalf("expected plain revision without edit anchors: %v", err)
			}
			if tc.name == "malformed" {
				if row.Content != strings.Repeat("\ufffd", len(row.Content)/3) || len(out.Content) <= maxReadBytes-6 {
					t.Fatal("malformed bytes lost their JSON replacement or were undercharged")
				}
				return
			}
			if row.Content == "" || !strings.HasPrefix(tc.text, row.Content) || len(row.Content) >= len(tc.text) {
				t.Fatal("not a nonempty UTF-8 prefix of the source")
			}
			_, width := utf8.DecodeRuneInString(tc.text[len(row.Content):])
			next := tc.text[len(row.Content) : len(row.Content)+width]
			if len(out.Content)+len(textJSON(next))-2 <= maxReadBytes {
				t.Fatalf("next rune %q still fits: used %d bytes", next, len(out.Content))
			}
		})
	}
}

func TestReadFileBatchOverEditLimitReadsOnlyPlainPrefix(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	text := strings.Repeat("x", editing.MaxFileBytes+1)
	writeTestFile(t, root, "large", text)
	writeTestFile(t, root, "tail", "visible\n"+strings.Repeat("y", editing.MaxFileBytes-maxReadBytes-len("visible\n")))
	rows := readBatchRows(t, set, map[string]any{"path": "large", "anchors": true}, map[string]any{"path": "large"}, map[string]any{"path": "tail", "end_line": 1})
	if !strings.Contains(rows[0].Error, "4 MiB") || !rows[1].OK || rows[1].Rev != "" || !rows[1].Truncated || rows[1].Bytes != int64(len(text)) || len(rows[1].Content) < maxReadBytes-1024 || !strings.HasPrefix(text, rows[1].Content) {
		t.Fatalf("oversized file: anchor error=%q plain error=%q bytes=%d", rows[0].Error, rows[1].Error, len(rows[1].Content))
	}
	if !rows[2].OK || !strings.Contains(rows[2].Content, "|visible\n") || set.edit.LatestRev(set.actor(), filepath.Join(root, "large")) != "" {
		t.Fatalf("unread bytes charged or partial revision registered: %s", rows[2].Error)
	}
}

func TestReadFileBatchAnchorPageOnlyRegistersShownRows(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	writeTestFile(t, root, "p", strings.Repeat("row\n", maxAnchorRows)+"unseen\n")
	row := readBatchRows(t, set, map[string]any{"path": "p", "anchors": true})[0]
	if !row.OK || !row.Truncated || !strings.Contains(row.Content, "continue with start_line=") || strings.Contains(row.Content, "unseen") {
		t.Fatalf("missing or unbounded anchor page: %s", row.Error)
	}
	snap, err := set.edit.SnapshotFor(set.actor(), filepath.Join(root, "p"), row.Rev)
	if err != nil || !snap.SeenLine(maxAnchorRows) || snap.SeenLine(maxAnchorRows+1) {
		t.Fatalf("registered lines differ from returned page: %v", err)
	}
}

func TestReadFileBatchOrderedRangesAndStaleRead(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	writeTestFile(t, root, "p", "plain <&>\n")
	writeTestFile(t, root, "r", "one\r\ntwo\r\nthree\r\n")
	rows := readBatchRows(t, set,
		map[string]any{"path": "r", "start_line": float64(3)},
		map[string]any{"path": "missing"},
		map[string]any{"path": "p", "anchors": false},
		map[string]any{"path": "r", "end_line": 1},
		map[string]any{"path": "r", "start_line": 4},
	)
	if !rows[0].OK || !rows[0].Anchors || rows[0].Path != "r" || !strings.Contains(rows[0].Content, "|three\n") || strings.Contains(rows[0].Content, "|two") || !strings.Contains(rows[0].Content, "eol=crlf") || rows[0].Rev == "" {
		t.Fatalf("last range: %+v", rows[0])
	}
	if rows[1].OK || !rows[2].OK || rows[2].Path != "p" || rows[2].Content != "plain <&>\n" || rows[2].Bytes != 10 || rows[2].Truncated || rows[2].Anchors || rows[2].Rev == "" {
		t.Fatalf("missing/plain: %+v", rows[1:3])
	}
	if !rows[3].OK || rows[3].Rev != rows[0].Rev || !strings.Contains(rows[3].Content, "|one\n") || strings.Contains(rows[3].Content, "|two") || !strings.Contains(rows[4].Error, "past the end") {
		t.Fatalf("first range/EOF: %+v", rows[3:])
	}
	snap, err := set.edit.SnapshotFor(set.actor(), filepath.Join(root, "r"), rows[0].Rev)
	if err != nil || !snap.SeenLine(1) || snap.SeenLine(2) || !snap.SeenLine(3) {
		t.Fatalf("only the two returned ranges must be editable: %v", err)
	}
	writeTestFile(t, root, "p", "newer")
	out := callTool(t, set, "write_file", map[string]any{"path": "p", "content": "replacement"})
	if out.OK || !strings.Contains(out.Content, editing.CodeConflict) || readTestFile(t, root, "p") != "newer" {
		t.Fatalf("stale write not fenced: %+v", out)
	}
}

func TestReadFileBatchRefusesMalformedBeforeOpening(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	writeTestFile(t, root, "p", "plain")
	good := map[string]any{"path": "p"}
	bad := []map[string]any{
		{}, {"files": nil}, {"files": "p"}, {"files": []any{}}, {"files": []any{good, good, good, good, good, good, good, good, good}},
		{"files": []any{good}, "path": "p"}, {"files": []any{good}, "anchors": false}, {"files": []any{good}, "tool": "write_file"},
	}
	for _, entry := range []any{nil, "p", map[string]any{}, map[string]any{"path": " "}, map[string]any{"path": 1},
		map[string]any{"path": "p", "files": []any{good}}, map[string]any{"path": "p", "tool": "write_file"},
		map[string]any{"path": "p", "start_line": 0}, map[string]any{"path": "p", "end_line": 1.5},
		map[string]any{"path": "p", "anchors": "true"}, map[string]any{"path": "p", "anchors": false, "end_line": 1},
	} {
		bad = append(bad, map[string]any{"files": []any{good, entry}})
	}
	testHookBeforeOpen = func(path string) { t.Fatalf("invalid batch opened %q", path) }
	t.Cleanup(func() { testHookBeforeOpen = nil })
	for _, args := range bad {
		if out, err := set.Execute(t.Context(), "read_file", args, nil); err == nil || out.OK {
			t.Errorf("accepted malformed read: %v", args)
		}
	}
}

func TestReadFileBatchProtectedAndEscapingPaths(t *testing.T) {
	f := newGuardFixture(t)
	outside := filepath.Join(f.outsideEx, "lumencortex.db")
	if err := os.Link(outside, filepath.Join(f.ws, "hard")); err != nil {
		t.Skip(err)
	}
	files := []any{map[string]any{"path": ".lumencortex/lumencortex.db"}, map[string]any{"path": outside}, map[string]any{"path": "hard", "anchors": true}, map[string]any{"path": "../escape"}, map[string]any{"path": "."}}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outside, filepath.Join(f.ws, "sym")); err != nil {
			t.Fatal(err)
		}
		files = append(files, map[string]any{"path": "sym"})
	}
	for _, row := range readBatchRows(t, f.set, files...) {
		if row.OK || row.Content != "" || row.Rev != "" || strings.Contains(row.Error, filepath.Dir(f.ws)) || strings.Contains(row.Error, stateContent) {
			t.Errorf("unsafe result: %+v", row)
		}
	}
}

func TestReadFileBatchOutputLimitDoesNotRegisterSkippedRows(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	writeTestFile(t, root, "p", strings.Repeat("p", maxReadBytes/2))
	writeTestFile(t, root, "escaped", strings.Repeat("\x01", maxReadBytes/8))
	writeTestFile(t, root, "long", strings.Repeat("a", maxReadBytes))
	writeTestFile(t, root, "small", "tiny")
	rows := readBatchRows(t, set, map[string]any{"path": "p"}, map[string]any{"path": "escaped", "anchors": true}, map[string]any{"path": "long"}, map[string]any{"path": "small"})
	if !rows[0].OK || len(rows[0].Content) != maxReadBytes/2 || !rows[3].OK || rows[3].Content != "tiny" {
		t.Fatal("valid reads were discarded")
	}
	if !strings.Contains(rows[1].Error, "limit") || rows[1].Content != "" || set.edit.LatestRev(set.actor(), filepath.Join(root, "escaped")) != "" {
		t.Fatal("an oversized anchored row was split or recorded")
	}
	if !rows[2].OK || !rows[2].Truncated || len(rows[2].Content) < maxReadBytes/2-1024 || rows[2].Content != strings.Repeat("a", len(rows[2].Content)) || rows[2].Rev != editing.RevOf([]byte(strings.Repeat("a", maxReadBytes))) || set.edit.LatestRev(set.actor(), filepath.Join(root, "long")) != rows[2].Rev {
		t.Fatal("plain prefix was discarded or registered at the wrong revision")
	}
}

func TestReadFileBatchRespectsWorkerContentLimit(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	for _, path := range []string{"first", "second"} {
		writeTestFile(t, root, path, strings.Repeat("a", 40<<10))
	}
	args := map[string]any{"files": []any{map[string]any{"path": "first"}, map[string]any{"path": "second"}}}
	res, err := set.Execute(evalapi.WithCallDepth(t.Context(), 1), "read_file", args, nil)
	var body struct{ Results []batchReadRow }
	if err != nil || !res.OK || len(res.Content) != evalapi.MaxToolContent || json.Unmarshal([]byte(res.Content), &body) != nil || len(body.Results) != 2 {
		t.Fatalf("worker would get a cut batch: ok=%t bytes=%d err=%v", res.OK, len(res.Content), err)
	}
	first, second := body.Results[0], body.Results[1]
	if !first.OK || first.Truncated || first.Content != strings.Repeat("a", 40<<10) || !second.OK || !second.Truncated || len(second.Content) < 23<<10 || !strings.HasPrefix(first.Content, second.Content) || second.Rev != editing.RevOf([]byte(first.Content)) || set.edit.LatestRev(set.actor(), filepath.Join(root, "second")) != second.Rev {
		t.Fatal("worker lost the first read or a usable prefix of the second")
	}
}

func TestReadFileWorkerFlatNeverSplitsJSONOrAnchor(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	ctx := evalapi.WithCallDepth(t.Context(), 1)
	text := strings.Repeat("\"界", 20<<10)
	writeTestFile(t, root, "p", text)
	out, err := set.Execute(ctx, "read_file", map[string]any{"path": "p", "anchors": true}, nil)
	if err == nil || out.OK || set.edit.LatestRev(set.actor(), filepath.Join(root, "p")) != "" {
		t.Fatal("worker received or registered an oversized anchor")
	}
	out, err = set.Execute(ctx, "read_file", map[string]any{"path": "p"}, nil)
	var row batchReadRow
	if err != nil || !out.OK || len(out.Content) > evalapi.MaxToolContent || len(out.Content) <= evalapi.MaxToolContent-3 || json.Unmarshal([]byte(out.Content), &row) != nil || row.Anchors || !row.Truncated || !strings.HasPrefix(text, row.Content) || row.Rev != editing.RevOf([]byte(text)) {
		t.Fatalf("worker plain read: ok=%t, bytes=%d, err=%v", out.OK, len(out.Content), err)
	}
}

func TestReadFileBatchLeavesRoomForLaterReads(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	text := strings.Repeat("a", maxReadBytes)
	writeTestFile(t, root, "large", text)
	tail := strings.Repeat("t", 6<<10) + "last"
	writeTestFile(t, root, "tail", tail)
	files := make([]any, maxBatchReads)
	for i := range files[:maxBatchReads-1] {
		files[i] = map[string]any{"path": "large"}
	}
	files[maxBatchReads-1] = map[string]any{"path": "tail", "anchors": true}
	rows := readBatchRows(t, set, files...)
	for i, row := range rows[:maxBatchReads-1] {
		if !row.OK || !row.Truncated || len(row.Content) < 1024 || !strings.HasPrefix(text, row.Content) {
			t.Fatalf("read %d lost a usable prefix: %q (%d bytes)", i, row.Error, len(row.Content))
		}
	}
	last := rows[maxBatchReads-1]
	if !last.OK || !last.Anchors || !strings.HasSuffix(last.Content, "|"+tail+"\n") {
		t.Fatal("small trailing anchored read starved")
	}
}

func TestReadFileBatchInputAndItemLimits(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	writeTestFile(t, root, "large", "one\n"+strings.Repeat("a", editing.MaxFileBytes-4))
	writeTestFile(t, root, "small", "two")
	files := []any{map[string]any{"path": "large", "end_line": 1}}
	for range 7 {
		files = append(files, map[string]any{"path": "small"})
	}
	rows := readBatchRows(t, set, files...)
	if !rows[0].OK || !strings.Contains(rows[0].Content, "|one\n") {
		t.Fatalf("boundary read: %v", rows[0].Error)
	}
	for _, row := range rows[1:] {
		if !strings.Contains(row.Error, "limit") {
			t.Errorf("unexpected read after source budget exhausted: %+v", row)
		}
	}
	if set.edit.LatestRev(set.actor(), filepath.Join(root, "small")) != "" {
		t.Fatal("skipped item was registered")
	}
}

func TestReadFileBatchCancellationDiscardsPendingSnapshots(t *testing.T) {
	root := t.TempDir()
	set := newEditingSet(t, root)
	for _, name := range []string{"a", "b", "c"} {
		writeTestFile(t, root, name, name)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	testHookBeforeOpen = func(path string) {
		switch filepath.Base(path) {
		case "b":
			cancel()
		case "c":
			t.Fatal("read continued after cancellation")
		}
	}
	t.Cleanup(func() { testHookBeforeOpen = nil })
	out, err := set.Execute(ctx, "read_file", map[string]any{"files": []any{map[string]any{"path": "a", "anchors": true}, map[string]any{"path": "b"}, map[string]any{"path": "c"}}}, nil)
	if !errors.Is(err, context.Canceled) || out.OK || out.Content != "" {
		t.Fatalf("canceled read: %+v %v", out, err)
	}
	for _, name := range []string{"a", "b", "c"} {
		if set.edit.LatestRev(set.actor(), filepath.Join(root, name)) != "" {
			t.Errorf("canceled read registered %s", name)
		}
	}
}
