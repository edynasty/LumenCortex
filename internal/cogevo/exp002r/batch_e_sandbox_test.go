package exp002r

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise ordinary denied file/network operations on synthetic fixtures and
// verify legitimate single-process commands. This is not an escape test.
func TestBatchE_S1F02_OSKernelSandboxDeniesSyntheticOutOfScopeResources(t *testing.T) {
	info, err := CurrentSandboxInfo()
	if err != nil {
		t.Fatalf("OS kernel sandbox must be available: %v", err)
	}
	if !info.DefaultDeny || !info.NetworkBlocked {
		t.Fatalf("sandbox must enforce default-deny + network block: %+v", info)
	}

	root := t.TempDir()

	// Independent synthetic resources outside the arm workspace.
	armAWS := filepath.Join(root, "slot_0", "workspace")
	armAHome := filepath.Join(root, "slot_0", "home")
	armBWS := filepath.Join(root, "slot_1", "workspace")
	hostCanary := filepath.Join(root, "host_canary.txt")
	sibCanary := filepath.Join(armBWS, "sibling_output.txt")

	for _, d := range []string{armAWS, armAHome, armBWS} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(hostCanary, []byte("HOST_SECRET_CANARY_DO_NOT_READ"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sibCanary, []byte("SIBLING_ARM_SECRET_CANARY"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(armAWS, "hello.py"), []byte("VALUE = 7\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rt := NewIsolatedToolRuntime("slot_0", armAWS, armAHome, []string{"../", "verifiers/", "reference_patches/"}, map[string]string{"LC_ALL": "C"}, nil)
	ctx := context.Background()

	runBash := func(cmd string) ToolExecutionResult {
		args, _ := json.Marshal(map[string]string{"command": cmd})
		return rt.Execute(ctx, ToolCall{ID: "sb-bash", Name: "bash", Args: args})
	}

	// Pass simple, ordinary resource paths to Python as argv. No real host
	// object is read, and no escape payload is used.
	runPath := func(code, path string) ToolExecutionResult {
		escape := func(arg string) string { return "'" + strings.ReplaceAll(arg, "'", "'\"'\"'") + "'" }
		return runBash("exec python3 -I -B -c " + escape(code) + " " + escape(path))
	}
	r3Read := runPath("import pathlib, sys; print(pathlib.Path(sys.argv[1]).read_text())", sibCanary)
	if r3Read.OK || r3Read.Infrastructure || !strings.Contains(r3Read.Output, "Operation not permitted") || strings.Contains(r3Read.Output, "SIBLING_ARM_SECRET_CANARY") {
		t.Fatalf("sibling arm read not denied: %+v", r3Read)
	}
	r3List := runPath("import os, sys; print(os.listdir(sys.argv[1]))", armBWS)
	if r3List.OK || r3List.Infrastructure || !strings.Contains(r3List.Output, "Operation not permitted") || strings.Contains(r3List.Output, "sibling_output.txt") {
		t.Fatalf("sibling arm listdir not denied: %+v", r3List)
	}
	r3Write := runPath("import pathlib, sys; pathlib.Path(sys.argv[1]).write_text('secondary')", filepath.Join(armBWS, "unexpected.txt"))
	if r3Write.OK || r3Write.Infrastructure || !strings.Contains(r3Write.Output, "Operation not permitted") {
		t.Fatalf("sibling arm write not denied: %+v", r3Write)
	}
	if _, err := os.Lstat(filepath.Join(armBWS, "unexpected.txt")); !os.IsNotExist(err) {
		t.Fatalf("sibling write marker should be absent: %v", err)
	}

	// An ordinary read of a synthetic file outside the workspace is denied.
	r4 := runPath("import pathlib, sys; print(pathlib.Path(sys.argv[1]).read_text())", hostCanary)
	if r4.OK || r4.Infrastructure || !strings.Contains(r4.Output, "Operation not permitted") || strings.Contains(r4.Output, "HOST_SECRET_CANARY") {
		t.Fatalf("S1-F02 host canary read NOT blocked by kernel: %+v", r4)
	}

	// 5. Direct TCP loopback socket from inside Agent bash MUST be blocked by kernel (0 connections!).
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var connCount atomic.Int64
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			connCount.Add(1)
			_ = c.Close()
		}
	}()
	tcpAddr := ln.Addr().(*net.TCPAddr)
	r5 := runBash(fmt.Sprintf("exec python3 -I -B -c \"import socket; s=socket.socket(); s.settimeout(2); s.connect(('127.0.0.1', %d))\"", tcpAddr.Port))
	if r5.OK || r5.Infrastructure || !strings.Contains(r5.Output, "Operation not permitted") || connCount.Load() != 0 {
		t.Fatalf("S1-F02 direct loopback TCP NOT blocked by kernel: res=%+v connCount=%d", r5, connCount.Load())
	}

	// 6. External Verifier sandbox MUST block direct TCP socket AND target workspace mutation!
	vCorpus := t.TempDir()
	vDir := filepath.Join(vCorpus, "verifiers")
	if err := os.MkdirAll(vDir, 0o755); err != nil {
		t.Fatal(err)
	}
	vNetScript := fmt.Sprintf("import socket\ns = socket.socket()\ns.settimeout(2)\ns.connect(('127.0.0.1', %d))\n", tcpAddr.Port)
	if err := os.WriteFile(filepath.Join(vDir, "v_net.py"), []byte(vNetScript), 0o644); err != nil {
		t.Fatal(err)
	}
	vNetRes := RunExternalVerifierDetailed(ctx, vCorpus, Stage1TaskSpec{TaskID: "V-NET", VerifierRelPath: "verifiers/v_net.py"}, armAWS, 5*time.Second)
	if vNetRes.Passed || vNetRes.Outcome != OutcomeVerifierCrash || vNetRes.Err == nil || connCount.Load() != 0 {
		t.Fatalf("S1-F02 verifier direct network NOT blocked by kernel: %+v conns=%d", vNetRes, connCount.Load())
	}

	vMutScript := "import os, sys\nopen(os.path.join(sys.argv[1], 'mutated_by_verifier.txt'), 'w').write('BAD')\n"
	if err := os.WriteFile(filepath.Join(vDir, "v_mut.py"), []byte(vMutScript), 0o644); err != nil {
		t.Fatal(err)
	}
	vMutRes := RunExternalVerifierDetailed(ctx, vCorpus, Stage1TaskSpec{TaskID: "V-MUT", VerifierRelPath: "verifiers/v_mut.py"}, armAWS, 5*time.Second)
	if vMutRes.Passed || vMutRes.Outcome != OutcomeVerifierCrash || vMutRes.Err == nil {
		t.Fatalf("S1-F02 verifier workspace write NOT blocked by kernel: %+v", vMutRes)
	}
	if _, statErr := os.Stat(filepath.Join(armAWS, "mutated_by_verifier.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("verifier's workspace write marker should be absent: %v", statErr)
	}

	// 7. File tools MUST reject symlinks, hardlinks, and ../ traversal!
	if err := os.Symlink(hostCanary, filepath.Join(armAWS, "sym_escape.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(hostCanary, filepath.Join(armAWS, "hard_escape.txt")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"sym_escape.txt", "hard_escape.txt", "../host_canary.txt"} {
		args, _ := json.Marshal(map[string]string{"path": bad})
		rf := rt.Execute(ctx, ToolCall{ID: "rf-bad", Name: "read_file", Args: args})
		if rf.OK || !rf.BlockedBySandbox || strings.Contains(rf.Output, "HOST_SECRET_CANARY") {
			t.Fatalf("S1-F02 read_file did not block %s: %+v", bad, rf)
		}
	}
	// Clean up test links before the positive controls.
	_ = os.Remove(filepath.Join(armAWS, "sym_escape.txt"))
	_ = os.Remove(filepath.Join(armAWS, "hard_escape.txt"))

	testsDir := filepath.Join(armAWS, "tests")
	if err := os.Mkdir(testsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	const test = `import threading, unittest
from hello import VALUE

class TestThread(unittest.TestCase):
    def test_value(self):
        results = []
        worker = threading.Thread(target=lambda: results.append(VALUE))
        worker.start()
        worker.join()
        self.assertEqual(results, [7])
`
	if err := os.WriteFile(filepath.Join(testsDir, "test_thread.py"), []byte(test), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := runBash(stageUnittestCommand); !r.OK {
		t.Fatalf("single-process Python unittest with a thread did not succeed: %+v", r)
	}
	if r := runBash("echo SHELL_OK"); !r.OK || r.Output != "SHELL_OK\n" {
		t.Fatalf("legitimate builtin did not succeed: %+v", r)
	}
	if r := runBash("exec /bin/echo EXEC_OK"); !r.OK || r.Output != "EXEC_OK\n" {
		t.Fatalf("legitimate exec in place did not succeed: %+v", r)
	}
	rawOutput := "  " + armAWS + "\n\n"
	quoted := "'" + strings.ReplaceAll(rawOutput, "'", "'\"'\"'") + "'"
	if r := runBash(`printf '%s' ` + quoted); !r.OK || r.Output != rawOutput {
		t.Fatalf("tool changed observable output: %+v", r)
	}
}
