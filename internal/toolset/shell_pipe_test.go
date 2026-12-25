package toolset

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/protocol"
)

func pipeSet(t *testing.T) *Set {
	t.Helper()
	if shell.Bash().Name != "bash" {
		t.Skip("bash unavailable")
	}
	s, err := New(Options{Workspace: t.TempDir(), Policy: PolicyFull})
	if err != nil {
		t.Fatal(err)
	}
	s.shell.Interpreter.Args = []string{"-c"}
	return s
}

func pipeTemp(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "host's $(exit 77) temp")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, dir)
	}
	return dir
}

func assertPipeTempEmpty(t *testing.T, dir string) {
	t.Helper()
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("left temporary files %v: %v", files, err)
	}
}

func TestBashPipeReceipt(t *testing.T) {
	s := pipeSet(t)
	dir := pipeTemp(t)
	for _, tc := range []struct {
		command      string
		exit         int
		pipe, stdout string
	}{
		{`false | true`, 0, `[1,0]`, ""},
		{`(exit 7) | (exit 141) | (exit 9) | true`, 0, `[7,141,9,0]`, ""},
		{`(exit 141) | true`, 0, "", ""},
		{`true | true`, 0, "", ""},
		{`false | (exit 23)`, 23, "", ""},
		{`set -o pipefail; (exit 23) | true`, 23, "", ""},
		{`set -euC; false | true`, 0, `[1,0]`, ""},
		{`! (exit 11) | (exit 12)`, 0, `[11,12]`, ""},
		{`printf() { echo intercepted; }; false | true`, 0, `[1,0]`, ""},
		{`IFS=:; (exit 14) | true`, 0, `[14,0]`, ""},
		{`IFS=''; false | true`, 0, `[1,0]`, ""},
		{`readonly IFS; false | true`, 0, `[1,0]`, ""},
		{`IFS=1; (exit 14) | true`, 0, `[14,0]`, ""},
		{`false | true; printf done`, 0, "", "done"},
		{`trap 'printf owned' EXIT; false | true`, 0, "", "owned"},
		{`trap 'exit 19' EXIT; false | true`, 19, "", ""},
		{`false | true; exec true`, 0, "", ""},
	} {
		t.Run(tc.command, func(t *testing.T) {
			ctx := protocol.WithReplacedArgs(t.Context())
			res, err := s.Execute(ctx, "bash", map[string]any{"command": tc.command}, nil)
			if err != nil {
				t.Fatal(err)
			}
			out := decode(t, res)
			var raw map[string]json.RawMessage
			if err := json.Unmarshal([]byte(res.Content), &raw); err != nil {
				t.Fatal(err)
			}
			if res.OK != (tc.exit == 0) || res.Interrupted || out["exitCode"] != float64(tc.exit) || out["command"] != tc.command || string(raw["pipe"]) != tc.pipe || out["stdout"].(map[string]any)["head"] != tc.stdout || out["stderr"].(map[string]any)["total"] != float64(0) {
				t.Errorf("want exit %d, pipe %q, stdout %q; got %+v", tc.exit, tc.pipe, tc.stdout, res)
			}
			assertPipeTempEmpty(t, dir)
		})
	}
}

func TestBashPipeBudgetAndDiagnostics(t *testing.T) {
	s := pipeSet(t)
	ctx := WithResultBudget(t.Context(), 256)
	res, err := s.Execute(ctx, "bash", map[string]any{"command": `printf '%08000d' 0; false | true`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := decode(t, res)
	if !res.OK || !strings.Contains(res.Content, `"pipe":[1,0]`) || out["stdout"].(map[string]any)["truncated"] != true || !fitsResult(res.Content, 256) {
		t.Fatalf("budgeted receipt: %+v", res)
	}
	// Bash versions differ in the starting line number for -c.
	const command = "printf '%s ' \"$LINENO\"\nprintf '%s' \"$LINENO\"\n__lcx_missing_executable__ | true"
	baseline, err := s.shell.Run(t.Context(), command, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err = s.Execute(t.Context(), "bash", map[string]any{"command": command}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out = decode(t, res)
	if out["stdout"].(map[string]any)["head"] != string(baseline.Stdout.Head) || out["stderr"].(map[string]any)["head"] != string(baseline.Stderr.Head) || !strings.Contains(res.Content, `"pipe":[127,0]`) {
		t.Fatalf("diagnostic changed from %q: %s", baseline.Stderr.Head, res.Content)
	}
}

func TestBashPipeFailOpen(t *testing.T) {
	s := pipeSet(t)
	for _, tc := range []string{"startup trap", "unavailable temp", "other interpreter"} {
		t.Run(tc, func(t *testing.T) {
			want := ""
			switch tc {
			case "startup trap":
				profile := filepath.Join(t.TempDir(), "bashenv")
				if err := os.WriteFile(profile, []byte("trap 'printf startup' EXIT\n"), 0600); err != nil {
					t.Fatal(err)
				}
				t.Setenv("BASH_ENV", filepath.ToSlash(profile))
				want = "startup"
			case "unavailable temp":
				for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
					t.Setenv(key, filepath.Join(s.workspace, "absent"))
				}
			case "other interpreter":
				s.shell.Interpreter.Name = "sh"
			}
			res, err := s.Execute(t.Context(), "bash", map[string]any{"command": "false | true"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			out := decode(t, res)
			if !res.OK || out["pipe"] != nil || out["stdout"].(map[string]any)["head"] != want || out["stderr"].(map[string]any)["total"] != float64(0) {
				t.Fatalf("%s: %+v", tc, res)
			}
		})
	}
}

func TestBashPipeInterrupted(t *testing.T) {
	for _, cancelOnOutput := range []bool{true, false} {
		s := pipeSet(t)
		dir := pipeTemp(t)
		ctx, cancel := context.WithCancel(t.Context())
		s.shellTimeoutDefault = 500 * time.Millisecond
		res, err := s.Execute(ctx, "bash", map[string]any{"command": `printf begun; sleep 10 | true`}, func(out protocol.ToolOutput) {
			if cancelOnOutput && strings.Contains(out.Chunk, "begun") {
				cancel()
			}
		})
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		out := decode(t, res)
		if res.OK || !res.Interrupted || out["pipe"] != nil || out["exitCode"] != float64(-1) || out["cancelled"] != cancelOnOutput || !cancelOnOutput && out["timedOut"] != true {
			t.Fatalf("interrupted receipt: %+v", res)
		}
		assertPipeTempEmpty(t, dir)
	}
}
