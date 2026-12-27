//go:build unix && cgo

package runtime

import (
	"bufio"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
)

// Stop the real child on either side of agentStore.CommitToolResult. Every
// earlier step has exactly one receipt. The sibling read has not run yet.
func TestHelperCrashAtProbeClose(t *testing.T) {
	root, point := os.Getenv(crashWorkspaceEnv), os.Getenv(toolCrashPointEnv)
	if root == "" || point == "" {
		t.Skip("helper process only")
	}
	t.Setenv("XDG_CONFIG_HOME", os.Getenv("LCX_PROBE_TEST_CONFIG"))
	steps := probeSteps("refuted")
	commits := 0
	hold := func() {
		commits++
		if commits == len(steps) {
			probeHold(point)
		}
	}
	switch point {
	case "before_commit":
		testHookBeforeToolCommit = hold
	case "after_commit":
		testHookAfterToolCommit = hold
	default:
		t.Fatalf("invalid crash point %q", point)
	}
	runProbeTurn(t, openEngineAt(t, root), os.Getenv(crashSessionEnv), "", steps...)
	t.Fatal("probe close never reached the crash point")
}

func TestProbeCloseCrashRecovery(t *testing.T) {
	for _, point := range []string{"before_commit", "after_commit"} {
		t.Run(point, func(t *testing.T) {
			e, root, id := newProbeTrial(t)
			cmd := exec.Command(os.Args[0], "-test.run=^TestHelperCrashAtProbeClose$", "-test.count=1")
			cmd.Env = append(os.Environ(), crashWorkspaceEnv+"="+root, crashSessionEnv+"="+id,
				toolCrashPointEnv+"="+point, "LCX_PROBE_TEST_CONFIG="+os.Getenv("XDG_CONFIG_HOME"))
			cmd.Stderr = os.Stderr
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if cmd.ProcessState == nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
				_ = in.Close()
			})
			child := helperProc{cmd: cmd, stdin: in, stdout: bufio.NewReader(out)}
			child.waitLine(t, point)
			killHolder(t, cmd)

			// Inspect the durable boundary before Open can reconcile any gaps.
			committed := point == "after_commit"
			before := probeState(t, e, id)
			if len(before.Open)+len(before.Folds) != 1 || (len(before.Folds) == 1) != committed || len(before.Pending) != 0 {
				t.Fatalf("unexpected crash state: open=%d folded=%d pending=%d", len(before.Open), len(before.Folds), len(before.Pending))
			}
			closeRows := countRows(t, e, `SELECT count(*) FROM session_messages WHERE session_id=? AND role='tool' AND json_extract(json,'$.tool_call_id')='close'`, id)
			closes := countRows(t, e, `SELECT count(*) FROM session_context_marks WHERE session_id=? AND kind='close' AND outcome='refuted'`, id)
			if closes != closeRows || closes != len(before.Folds) {
				t.Fatalf("torn close: receipts=%d closes=%d folds=%d", closeRows, closes, len(before.Folds))
			}
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			e = openEngineAt(t, root)
			if info, cause := sessionState(t, e, id); info.Status != "interrupted" || cause == nil || cause.Kind != session.KindStaleRunRecovered {
				t.Fatalf("recovery: status=%s cause=%+v", info.Status, cause)
			}
			if got := probeState(t, e, id); !reflect.DeepEqual(got, before) {
				t.Fatal("reconciliation invented or rewrote probe marks")
			}
			rows := transcriptRows(t, e, id)
			assertPaired(t, rows)
			want := string(session.OutcomeUnknown)
			if committed {
				want = string(session.OutcomeComplete)
			}
			execs, _ := readProvenance(t, e, id)
			if len(execs) != 3 || execs[2].Tool != "probe" || execs[2].Outcome != want {
				t.Fatalf("recovered executions: %+v; want close %s", execs, want)
			}
			req := runProbeTurn(t, e, id, "continue after interruption")
			if got := lastToolResult(req, "sibling"); got != session.InterruptedToolResult {
				t.Fatal("unexecuted sibling was replayed or lost")
			}
			after := probeState(t, e, id)
			if committed {
				assertProbeView(t, req, before.Folds[0].Anchor)
				if !strings.Contains(lastToolResult(req, "close"), "refuted") || !reflect.DeepEqual(before, after) {
					t.Fatal("committed close did not survive resume unchanged")
				}
			} else {
				if lastToolResult(req, "close") != session.InterruptedToolResult || !strings.Contains(lastToolResult(req, "read1"), probeRaw) {
					t.Fatal("uncommitted close hid raw history on resume")
				}
				if len(after.Open) != 0 || countRows(t, e, `SELECT count(*) FROM session_context_marks WHERE session_id=? AND kind='close' AND outcome='abandoned'`, id) != 1 {
					t.Fatal("successful resume did not retire the unfinished probe as abandoned")
				}
			}
			if final, _ := readProvenance(t, e, id); !reflect.DeepEqual(final, execs) {
				t.Fatal("resume replayed a tool or rewrote its outcome")
			}
			if countRows(t, e, `SELECT count(*) FROM session_messages WHERE session_id=? AND reasoning_text=?`, id, probeDisplay) != 1 {
				t.Fatal("recovery lost the accepted display-only thought")
			}
		})
	}
}
