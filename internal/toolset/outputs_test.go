//go:build !windows

package toolset

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/jobs"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/outputs"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// offered is the context of a call in a step that offers read_output.
var offered = WithOutputReader(context.Background())

const inlineBytes = 50 << 10 // bytes of one stream shown before a step's token limit applies

// testOutputs is one session's kept output without the runtime's transcript check.
type testOutputs struct {
	store   *outputs.Store
	session string
}

func (o testOutputs) Capture() *outputs.Capture { return o.store.Capture(o.session) }
func (o testOutputs) Read(_ context.Context, handle string, q outputs.Query) (outputs.Page, error) {
	return o.store.Read(o.session, handle, q)
}

func outputSet(t *testing.T, limits outputs.Limits, policy string) (*Set, string, func() []string) {
	t.Helper()
	ws, dir := t.TempDir(), filepath.Join(t.TempDir(), "outputs")
	s, err := New(Options{Workspace: ws, Policy: policy, Outputs: testOutputs{outputs.New(dir, limits), "session_a"}})
	if err != nil {
		t.Fatal(err)
	}
	s.shell.Interpreter = shell.Interpreter{Path: "/bin/sh", Args: []string{"-c"}, Name: "sh"}
	return s, ws, func() []string {
		files, _ := filepath.Glob(filepath.Join(dir, "*"))
		return files
	}
}

func putStreamFixture(t *testing.T, ws, name string, n int) []byte {
	t.Helper()
	out := bytes.Repeat([]byte("0123456789abcde\n"), n/16+1)[:n]
	for i := 0; i < n; i += 97 {
		out[i] = byte('A' + i/97%26)
	}
	if err := os.WriteFile(filepath.Join(ws, name), out, 0o600); err != nil {
		t.Fatal(err)
	}
	return out
}

func span(t *testing.T, view map[string]any, key string) (handle string, from, to int64) {
	t.Helper()
	m, ok := view[key].(map[string]any)
	if !ok {
		return "", 0, 0
	}
	handle, _ = m["handle"].(string)
	return handle, int64(m["from"].(float64)), int64(m["to"].(float64))
}

// readSpan follows read_output's next through [from, to).
func readSpan(t *testing.T, s *Set, handle string, from, to int64) []byte {
	t.Helper()
	var got []byte
	for at := from; at < to; {
		res, err := s.Execute(offered, ToolReadOutput, map[string]any{"handle": handle, "offset": float64(at)}, nil)
		if err != nil || !res.OK || res.MutatesWorkspace {
			t.Fatalf("read at %d: %+v %v", at, res, err)
		}
		page := decode(t, res)
		data := []byte(page["data"].(string))
		if page["encoding"] == "base64" {
			data, _ = base64.StdEncoding.DecodeString(string(data))
		}
		if int64(page["offset"].(float64)) != at || len(data) == 0 {
			t.Fatalf("read at %d: %s", at, res.Content)
		}
		got = append(got, data...)
		at += int64(len(data))
	}
	return got[:to-from]
}

func TestMCPInlineBoundaryAndPaging(t *testing.T) {
	s, _, files := outputSet(t, outputs.DefaultLimits, PolicyFull)
	const wrapper = `{"content":[{"type":"text","text":""}]}`
	result := mcp.CallToolResult{Content: []mcp.ToolContent{{Type: "text", Text: strings.Repeat("a", inlineBytes-len(wrapper))}}}
	full := s.mcpResult(offered, mcp.AgentTool{}, result)
	if !full.OK || len(full.Content) != inlineBytes || len(files()) != 0 || strings.Contains(full.Content, `"truncated"`) {
		t.Fatalf("exactly fitting MCP result: bytes=%d, files=%d", len(full.Content), len(files()))
	}
	result.Content[0].Text += "b"
	for _, failed := range []bool{false, true} {
		result.IsError = failed
		raw, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		got := s.mcpResult(offered, mcp.AgentTool{}, result)
		view := decode(t, got)
		handle, _ := view["outputId"].(string)
		read, _ := view[ToolReadOutput].(map[string]any)
		if got.OK == failed || (view["isError"] == true) != failed || view["truncated"] != true || len(got.Content) > inlineBytes ||
			!outputs.ValidHandle(handle) || read["handle"] != handle || read["offset"] != float64(0) || view["kept"] != float64(len(raw)) {
			t.Fatalf("bad paging receipt: ok=%v, bytes=%d, kept=%v", got.OK, len(got.Content), view["kept"])
		}
		if got := readSpan(t, s, handle, 0, int64(len(raw))); !bytes.Equal(got, raw) {
			t.Fatal("the paged result did not preserve every byte")
		}
	}
}

func TestMCPKeptTextAtOffsetZeroAndReadableQuota(t *testing.T) {
	limits := outputs.DefaultLimits
	limits.StreamBytes = 40_000
	s, ws, files := outputSet(t, limits, PolicyFull)
	const share = 1800
	ctx := WithResultBudget(offered, share)
	result := mcp.CallToolResult{Content: []mcp.ToolContent{{Type: "text", Text: strings.Repeat("hello world\n", 7500)}}}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	got := s.mcpResult(ctx, mcp.AgentTool{}, result)
	view := decode(t, got)
	handle, _ := view["outputId"].(string)
	if !got.OK || !outputs.ValidHandle(handle) || window.Estimate(got.Content) > share || view["total"] != float64(len(raw)) || view["kept"] != float64(limits.StreamBytes) || len(files()) != 1 {
		t.Fatalf("incorrect quota receipt: %.200s", got.Content)
	}
	if prefix := readSpan(t, s, handle, 0, limits.StreamBytes); !bytes.Equal(prefix, raw[:limits.StreamBytes]) {
		t.Fatal("paging from offset zero did not reconstruct the entire retained prefix")
	}
	if _, err := s.Execute(offered, ToolReadOutput, map[string]any{"handle": handle, "offset": int(limits.StreamBytes)}, nil); !errors.Is(err, outputs.ErrRange) {
		t.Fatalf("quota overread: %v", err)
	}
	if _, err := s.Execute(WithResultBudget(offered, 1), ToolReadOutput, map[string]any{"handle": handle, "offset": 0}, nil); !errors.Is(err, errResultBudget) {
		t.Fatalf("a page exceeding the share was returned: %v", err)
	}
	checkNoReader := func(name string, set *Set, call context.Context) {
		t.Helper()
		out := set.mcpResult(call, mcp.AgentTool{}, result)
		v := decode(t, out)
		if !out.OK || v["truncated"] != true || v["outputId"] != nil || v[ToolReadOutput] != nil || v["kept"] != float64(0) || len(files()) != 1 {
			t.Fatalf("%s promised unavailable output or wrote a copy: %.200s", name, out.Content)
		}
	}
	checkNoReader("not offered", s, t.Context())
	checkNoReader("nested", s, protocol.WithToolCallID(ctx, "inner"))
	checkNoReader("tiny share", s, WithResultBudget(offered, 100))
	ro, _, roFiles := outputSet(t, limits, PolicyReadOnly)
	checkNoReader("read only", ro, ctx)
	if len(roFiles()) != 0 {
		t.Fatal("read-only call retained output")
	}
	blocked := filepath.Join(ws, "not-a-directory")
	if err := os.WriteFile(blocked, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	s.outputs = testOutputs{outputs.New(filepath.Join(blocked, "outputs"), limits), "session_a"}
	checkNoReader("disk failure", s, ctx)
}

func TestStepBudgetPublishesNewlyCutMiddle(t *testing.T) {
	s, ws, _ := outputSet(t, outputs.DefaultLimits, PolicyFull)
	data := strings.Repeat("<你好>&\n", 2057) // fits the native head + tail, not the step
	if err := os.WriteFile(filepath.Join(ws, "data"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	const share = 2600
	ctx := WithResultBudget(offered, share)
	out, err := s.Execute(ctx, "bash", map[string]any{"command": "cat data"}, nil)
	if err != nil || !out.OK || window.Estimate(out.Content) > share {
		t.Fatalf("command result: %d tokens, err=%v", window.Estimate(out.Content), err)
	}
	stream := decode(t, out)["stdout"].(map[string]any)
	handle, from, to := span(t, stream, "middle")
	if handle == "" || from == 0 || to <= from || to >= int64(len(data)) {
		t.Fatalf("bad middle: handle present=%t, range=%d:%d", handle != "", from, to)
	}
	got := stream["head"].(string)
	for at := from; at < to; {
		page, err := s.Execute(ctx, "read_output", map[string]any{"handle": handle, "offset": float64(at)}, nil)
		if err != nil || !page.OK || window.Estimate(page.Content) > share {
			t.Fatalf("page at %d: %d tokens, err=%v", at, window.Estimate(page.Content), err)
		}
		reply := decode(t, page)
		chunk := reply["data"].(string)
		if len(chunk) == 0 || int64(reply["offset"].(float64)) != at {
			t.Fatalf("no progress at %d", at)
		}
		got += chunk[:min(int64(len(chunk)), to-at)]
		at += int64(len(chunk))
		if at < to && int64(reply["next"].(float64)) != at {
			t.Fatalf("incorrect next at %d", at)
		}
	}
	if got+stream["tail"].(string) != data {
		t.Fatal("budgeted head + kept middle + tail did not reconstruct the original stream")
	}
}

// The result of a command whose output fits is the one a run without kept output returns, and leaves no
// file. One byte more and head, middle and tail are the whole output.
func TestBashKeepsExactlyWhatItsResultCuts(t *testing.T) {
	s, ws, files := outputSet(t, outputs.DefaultLimits, PolicyFull)
	plain, err := New(Options{Workspace: ws, Policy: PolicyFull})
	if err != nil {
		t.Fatal(err)
	}
	plain.shell.Interpreter = s.shell.Interpreter
	fits := putStreamFixture(t, ws, "fits", inlineBytes)
	res, err := s.Execute(offered, "bash", map[string]any{"command": "cat fits"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want, err := plain.Execute(offered, "bash", map[string]any{"command": "cat fits"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, ref := decode(t, res), decode(t, want)
	delete(got, "durationNanos")
	delete(ref, "durationNanos")
	if string(textJSON(got)) != string(textJSON(ref)) || got["stdout"].(map[string]any)["head"] != string(fits) || len(files()) != 0 {
		t.Fatalf("a result that holds its output changed, files %q", files())
	}
	// A step that does not offer read_output names no handle it could not use.
	putStreamFixture(t, ws, "big", inlineBytes+1)
	if res, err := s.Execute(context.Background(), "bash", map[string]any{"command": "cat big"}, nil); err != nil || strings.Contains(res.Content, "out_") || len(files()) != 0 {
		t.Fatalf("without the reader: files %q %v", files(), err)
	}
	for _, n := range []int{inlineBytes + 1, 300_000} {
		out := putStreamFixture(t, ws, "big", n)
		errOut := putStreamFixture(t, ws, "err", n+7)
		res, err := s.Execute(offered, "bash", map[string]any{"command": "cat big; cat err >&2; exit 3"}, nil)
		if err != nil || res.OK {
			t.Fatalf("%+v %v", res, err)
		}
		result := decode(t, res)
		if result["exitCode"] != float64(3) {
			t.Fatalf("exit code %v", result["exitCode"])
		}
		for name, want := range map[string][]byte{"stdout": out, "stderr": errOut} {
			view := result[name].(map[string]any)
			handle, from, to := span(t, view, "middle")
			if _, lost := view["lost"]; handle == "" || lost || view["truncated"] != true {
				t.Fatalf("%s of %d bytes: %v", name, n, view["middle"])
			}
			whole := view["head"].(string) + string(readSpan(t, s, handle, from, to)) + view["tail"].(string)
			if whole != string(want) {
				t.Fatalf("%s of %d bytes: head, middle and tail are %d bytes, not the output", name, len(want), len(whole))
			}
		}
	}
	if n := len(files()); n != 4 {
		t.Fatalf("%d files for two commands of two cut streams", n)
	}
}

func TestBashMiddleOwnsCharactersCutAtBothEnds(t *testing.T) {
	s, ws, _ := outputSet(t, outputs.DefaultLimits, PolicyFull)
	// One byte of each three-byte character would be shown inline on the two ends.
	out := strings.Repeat("a", shell.DefaultHeadBytes-1) + "界中" + strings.Repeat("b", shell.DefaultTailBytes-1)
	if err := os.WriteFile(filepath.Join(ws, "big"), []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := s.Execute(offered, "bash", map[string]any{"command": "cat big"}, nil)
	if err != nil || !res.OK {
		t.Fatalf("bash: %v", err)
	}
	view := decode(t, res)["stdout"].(map[string]any)
	h, from, to := span(t, view, "middle")
	if from != shell.DefaultHeadBytes-1 || to-from != int64(len("界中")) {
		t.Fatalf("middle %d..%d does not cover exactly the two split characters", from, to)
	}
	if view["head"].(string)+string(readSpan(t, s, h, from, to))+view["tail"].(string) != out {
		t.Fatal("head, middle and tail did not reproduce valid UTF-8")
	}
}

// Past the stream limit the result says which bytes are gone, and read_output stops there.
func TestBashReportsWhatWasNotKept(t *testing.T) {
	limits := outputs.Limits{StreamBytes: 40_000, SessionBytes: 1 << 20, SessionFiles: 64, Files: 512}
	s, ws, _ := outputSet(t, limits, PolicyFull)
	out := putStreamFixture(t, ws, "big", 100_000)
	res, err := s.Execute(offered, "bash", map[string]any{"command": "cat big"}, nil)
	if err != nil || !res.OK {
		t.Fatalf("%+v %v", res, err)
	}
	view := decode(t, res)["stdout"].(map[string]any)
	handle, from, to := span(t, view, "middle")
	_, lostFrom, lostTo := span(t, view, "lost")
	if from != shell.DefaultHeadBytes || to != 40_000 || lostFrom != 40_000 || lostTo != 100_000-shell.DefaultTailBytes {
		t.Fatalf("middle %d..%d lost %d..%d", from, to, lostFrom, lostTo)
	}
	if !bytes.Equal(readSpan(t, s, handle, from, to), out[from:to]) {
		t.Fatal("the kept middle differs")
	}
	if _, err := s.Execute(offered, ToolReadOutput, map[string]any{"handle": handle, "offset": float64(lostFrom)}, nil); err == nil {
		t.Fatal("a lost byte was returned")
	}
	last, err := s.Execute(offered, ToolReadOutput, map[string]any{"handle": handle, "offset": float64(39_990)}, nil)
	if page := decode(t, last); err != nil || page["next"] != nil || page["kept"] != float64(40_000) || page["total"] != float64(100_000) {
		t.Fatalf("last page %s %v", last.Content, err)
	}

	// A directory that cannot be written keeps nothing: same exit code, no handle, the whole gap lost.
	blocked := filepath.Join(ws, "fits")
	putStreamFixture(t, ws, "fits", 1)
	s.outputs = testOutputs{outputs.New(filepath.Join(blocked, "outputs"), limits), "session_a"}
	res, err = s.Execute(offered, "bash", map[string]any{"command": "cat big"}, nil)
	if err != nil || !res.OK {
		t.Fatalf("a full disk changed the command: %+v %v", res, err)
	}
	view = decode(t, res)["stdout"].(map[string]any)
	if _, lostFrom, lostTo := span(t, view, "lost"); view["middle"] != nil || lostFrom != shell.DefaultHeadBytes || lostTo != 100_000-shell.DefaultTailBytes {
		t.Fatalf("middle %v lost %v", view["middle"], view["lost"])
	}
}

// A command stopped by its timeout or by cancellation still names the bytes it wrote before.
func TestStoppedCommandsKeepTheirOutput(t *testing.T) {
	s, ws, files := outputSet(t, outputs.DefaultLimits, PolicyFull)
	out := putStreamFixture(t, ws, "big", 200_000)
	check := func(res protocol.ToolResult, err error) {
		t.Helper()
		if err != nil || res.OK || !res.Interrupted {
			t.Fatalf("%+v %v", res, err)
		}
		view := decode(t, res)["stdout"].(map[string]any)
		handle, from, to := span(t, view, "middle")
		if handle == "" || view["head"].(string)+string(readSpan(t, s, handle, from, to))+view["tail"].(string) != string(out) {
			t.Fatalf("middle %v", view["middle"])
		}
	}
	check(s.Execute(offered, "bash", map[string]any{"command": "cat big; sleep 20", "timeout_sec": float64(1)}, nil))
	ctx, cancel := context.WithCancel(offered)
	defer cancel()
	seen := 0
	check(s.Execute(ctx, "bash", map[string]any{"command": "cat big; sleep 20"}, func(o protocol.ToolOutput) {
		if seen += len(o.Chunk); seen == len(out) {
			cancel()
		}
	}))
	for _, path := range files() {
		if strings.HasSuffix(path, ".part") {
			t.Fatalf("unfinished copy %s", path)
		}
	}
}

// Moved to the background, a command's kept output ends where the job's begins: the handle covers the
// partial receipt, and what the process writes later reaches the job only.
func TestKeptOutputEndsAtTheHandoff(t *testing.T) {
	ws := t.TempDir()
	s, m := jobSet(t, ws, func(m *jobs.Manager) JobController {
		return testJobs{manager: m, sessionID: "session_a", runID: "run_a", workspace: ws}
	})
	dir := filepath.Join(t.TempDir(), "outputs")
	s.outputs = testOutputs{outputs.New(dir, outputs.DefaultLimits), "session_a"}
	s.registerOutputTool()
	s.shell.Interpreter.Args = []string{"-c"}
	s.foregroundWait = 500 * time.Millisecond
	out := putStreamFixture(t, ws, "big", 100_000)
	res, err := s.Execute(offered, "bash", map[string]any{"command": "cat big; while [ ! -f go ]; do sleep .01; done; cat big"}, nil)
	if err != nil || !res.OK {
		t.Fatalf("%+v %v", res, err)
	}
	partial := decode(t, res)
	view := partial["stdout"].(map[string]any)
	handle, from, to := span(t, view, "middle")
	if partial["backgrounded"] != true || view["total"] != float64(len(out)) || handle == "" {
		t.Fatalf("handoff %v %v", partial["state"], view["total"])
	}
	if view["head"].(string)+string(readSpan(t, s, handle, from, to))+view["tail"].(string) != string(out) {
		t.Fatal("head, middle and tail are not the partial output")
	}
	if err := os.WriteFile(filepath.Join(ws, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	done, ok, err := m.Wait(context.Background(), []string{partial["jobId"].(string)}, 10*time.Second)
	if err != nil || !ok || done.StdoutBytes != int64(2*len(out)) {
		t.Fatalf("job %+v %v", done, err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if info, err := os.Stat(files[0]); len(files) != 1 || err != nil || info.Size() != int64(len(out)) {
		t.Fatalf("files %q %v", files, err)
	}
}

// read_output shows what bash printed, so a policy without bash has neither; and it takes no argument
// its schema refuses.
func TestReadOutputSharesBashsPolicyAndChecksItsArguments(t *testing.T) {
	t.Run("workspace approval is per output read", func(t *testing.T) {
		ws := t.TempDir()
		allowRead := false
		set, err := New(Options{
			Workspace: ws, Policy: PolicyWorkspace,
			Outputs: testOutputs{outputs.New(t.TempDir(), outputs.DefaultLimits), "session_a"},
			ApproveExec: func(_ context.Context, name string, args map[string]any) bool {
				return name == protocol.ToolBash || name == ToolReadOutput && allowRead
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if spec, ok := findSpec(set.Specs(nil), ToolReadOutput); !ok || spec.Permission != "exec" {
			t.Fatalf("missing exec-tier output reader: %+v", spec)
		}
		putStreamFixture(t, ws, "big", inlineBytes+1)
		res, err := set.Execute(offered, protocol.ToolBash, map[string]any{"command": "cat big"}, nil)
		if err != nil || !res.OK {
			t.Fatalf("capture: %+v %v", res, err)
		}
		handle, from, _ := span(t, decode(t, res)["stdout"].(map[string]any), "middle")
		args := map[string]any{"handle": handle, "offset": float64(from)}
		if denied, err := set.Execute(offered, ToolReadOutput, args, nil); err != nil || !denied.Denied || denied.Permission != "exec" {
			t.Fatalf("bash approval leaked into read_output: %+v %v", denied, err)
		}
		allowRead = true
		if read, err := set.Execute(offered, ToolReadOutput, args, nil); err != nil || !read.OK {
			t.Fatalf("approved read_output: %+v %v", read, err)
		}
	})
	for policy, want := range map[string]bool{PolicyReadOnly: false, PolicyWorkspace: false, PolicyFull: true} {
		s, _, _ := outputSet(t, outputs.DefaultLimits, policy)
		names := map[string]bool{}
		for _, spec := range s.Specs(nil) {
			names[spec.Name] = true
		}
		res, err := s.Execute(offered, ToolReadOutput, map[string]any{"handle": "out_" + strings.Repeat("0", 32), "offset": float64(0)}, nil)
		if names["bash"] != want || names[ToolReadOutput] != want || res.Denied == want || (err != nil) != want {
			t.Fatalf("%s: offered %v, call %+v %v", policy, names, res, err)
		}
	}
	s, ws, _ := outputSet(t, outputs.DefaultLimits, PolicyFull)
	putStreamFixture(t, ws, "big", inlineBytes+1)
	res, err := s.Execute(offered, "bash", map[string]any{"command": "cat big"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	handle, _, _ := span(t, decode(t, res)["stdout"].(map[string]any), "middle")
	for _, bad := range []map[string]any{
		{}, {"offset": nil}, {"offset": 0, "limit": nil}, {"offset": 0, "find": 1}, {"offset": 0, "find": nil},
		{"offset": 0, "unexpected": true},
		{"offset": float64(-1)}, {"offset": 1.5}, {"offset": "0"}, {"offset": float64(inlineBytes + 1)}, {"offset": 1e300},
		{"offset": float64(0), "limit": float64(0)}, {"offset": float64(0), "limit": float64(outputs.MaxPage + 1)},
		{"offset": float64(0), "find": strings.Repeat("x", outputs.MaxFind+1)},
	} {
		bad["handle"] = handle
		if res, err := s.Execute(offered, ToolReadOutput, bad, nil); err == nil {
			t.Errorf("%v: returned %d bytes", bad, len(res.Content))
		}
	}
	found, err := s.Execute(offered, ToolReadOutput, map[string]any{"handle": handle, "offset": float64(10_000), "find": "cde\n", "limit": float64(40)}, nil)
	if page := decode(t, found); err != nil || page["match"].(float64) < 10_000 || !strings.Contains(page["data"].(string), "cde\n") {
		t.Fatalf("find: %s %v", found.Content, err)
	}
	none, err := s.Execute(offered, ToolReadOutput, map[string]any{"handle": handle, "offset": float64(0), "find": "absent"}, nil)
	if page := decode(t, none); err != nil || page["match"] != nil || page["data"] != nil || !strings.Contains(none.Content, `"match":null`) {
		t.Fatalf("absent: %s %v", none.Content, err)
	}
}
