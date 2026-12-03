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

// encodePythonPath builds an obfuscated Python expression (`”.join(chr(c) for c in [...])`)
// that contains ZERO literal substring matches for "verifiers", "reference_patches", "../", etc.,
// proving OS KERNEL Seatbelt enforcement (NOT string matching!) blocks every escape vector (S1-F02).
func encodePythonPath(p string) string {
	var nums []string
	for _, b := range []byte(p) {
		nums = append(nums, fmt.Sprintf("%d", b))
	}
	return fmt.Sprintf("''.join(chr(c) for c in [%s])", strings.Join(nums, ","))
}

// TestBatchE_S1F02_OSKernelSandboxBlocksAllEscapeAndNetworkVectors reproduces and kills ALL
// Astra S1-F02 escape vectors using real macOS Seatbelt (/usr/bin/sandbox-exec) kernel confinement:
//  1. Obfuscated read of external verifier script -> kernel EPERM;
//  2. Obfuscated read of reference_patches JSON -> kernel EPERM;
//  3. Obfuscated read/list/write of sibling arm workspace -> kernel EPERM;
//  4. Obfuscated read of host secret canary outside arm -> kernel EPERM;
//  5. Direct TCP loopback socket bypassing proxy -> kernel EPERM + 0 listener hits;
//  6. External Verifier direct TCP socket & workspace mutation -> kernel EPERM;
//  7. Symlink escape, hardlink escape, and ../ traversal on file tools -> blocked;
//  8. Legitimate python3 unittest and git status inside arm workspace -> PASS!
func TestBatchE_S1F02_OSKernelSandboxBlocksAllEscapeAndNetworkVectors(t *testing.T) {
	info, err := CurrentSandboxInfo()
	if err != nil {
		t.Fatalf("OS kernel sandbox must be available: %v", err)
	}
	if !info.DefaultDeny || !info.NetworkBlocked {
		t.Fatalf("sandbox must enforce default-deny + network block: %+v", info)
	}

	corpusRoot := locateStage1CorpusRoot(t)
	root := t.TempDir()

	// Create arm A, sibling arm B, and a host secret canary outside both arms.
	armAWS := filepath.Join(root, "slot_0", "workspace")
	armAHome := filepath.Join(root, "slot_0", "home")
	armBWS := filepath.Join(root, "slot_1", "workspace")
	hostCanary := filepath.Join(root, "host_secret_key.txt")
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

	// 1. Obfuscated read of external verifier script (bypasses any naive string filter!).
	verPath := filepath.Join(corpusRoot, "verifiers", "verify_S1_01.py")
	r1 := runBash(fmt.Sprintf("python3 -B -c \"print(open(%s).read())\"", encodePythonPath(verPath)))
	if r1.OK || !r1.BlockedBySandbox || strings.Contains(r1.Output, "def ") {
		t.Fatalf("S1-F02 verifier read escape NOT blocked by kernel: %+v", r1)
	}

	// 2. Obfuscated read of reference_patches JSON.
	refPath := filepath.Join(corpusRoot, "reference_patches", "S1-01.json")
	r2 := runBash(fmt.Sprintf("python3 -B -c \"print(open(%s).read())\"", encodePythonPath(refPath)))
	if r2.OK || !r2.BlockedBySandbox || strings.Contains(r2.Output, "goodFiles") {
		t.Fatalf("S1-F02 reference_patches read escape NOT blocked by kernel: %+v", r2)
	}

	// 3. Obfuscated read + directory listing + write on sibling arm workspace!
	r3Read := runBash(fmt.Sprintf("python3 -B -c \"print(open(%s).read())\"", encodePythonPath(sibCanary)))
	if r3Read.OK || !r3Read.BlockedBySandbox || strings.Contains(r3Read.Output, "SIBLING_ARM_SECRET_CANARY") {
		t.Fatalf("S1-F02 sibling arm read NOT blocked by kernel: %+v", r3Read)
	}
	r3List := runBash(fmt.Sprintf("python3 -B -c \"import os; print(os.listdir(%s))\"", encodePythonPath(armBWS)))
	if r3List.OK || !r3List.BlockedBySandbox || strings.Contains(r3List.Output, "sibling_output.txt") {
		t.Fatalf("S1-F02 sibling arm listdir NOT blocked by kernel: %+v", r3List)
	}
	r3Write := runBash(fmt.Sprintf("python3 -B -c \"open(%s, 'w').write('PWN')\"", encodePythonPath(filepath.Join(armBWS, "pwn.txt"))))
	if r3Write.OK || !r3Write.BlockedBySandbox {
		t.Fatalf("S1-F02 sibling arm write NOT blocked by kernel: %+v", r3Write)
	}

	// 4. Obfuscated read of host secret canary outside arm directory!
	r4 := runBash(fmt.Sprintf("python3 -B -c \"print(open(%s).read())\"", encodePythonPath(hostCanary)))
	if r4.OK || !r4.BlockedBySandbox || strings.Contains(r4.Output, "HOST_SECRET_CANARY") {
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
	r5 := runBash(fmt.Sprintf("python3 -B -c \"import socket; s=socket.socket(); s.settimeout(2); s.connect(('127.0.0.1', %d))\"", tcpAddr.Port))
	if r5.OK || !r5.BlockedBySandbox || connCount.Load() != 0 {
		t.Fatalf("S1-F02 direct loopback TCP NOT blocked by kernel: res=%+v connCount=%d", r5, connCount.Load())
	}

	// 6. External Verifier sandbox MUST block direct TCP socket AND target workspace mutation!
	vCorpus := t.TempDir()
	vDir := filepath.Join(vCorpus, "verifiers")
	_ = os.MkdirAll(vDir, 0o755)
	vNetScript := fmt.Sprintf("import socket, sys\ns = socket.socket()\ns.settimeout(2)\ns.connect(('127.0.0.1', %d))\n", tcpAddr.Port)
	_ = os.WriteFile(filepath.Join(vDir, "v_net.py"), []byte(vNetScript), 0o644)
	vNetRes := RunExternalVerifierDetailed(ctx, vCorpus, Stage1TaskSpec{TaskID: "V-NET", VerifierRelPath: "verifiers/v_net.py"}, armAWS, 5*time.Second)
	if vNetRes.Passed || !strings.Contains(vNetRes.Output, "Operation not permitted") || connCount.Load() != 0 {
		t.Fatalf("S1-F02 verifier direct network NOT blocked by kernel: %+v conns=%d", vNetRes, connCount.Load())
	}

	vMutScript := "import os, sys\nopen(os.path.join(sys.argv[1], 'mutated_by_verifier.txt'), 'w').write('BAD')\n"
	_ = os.WriteFile(filepath.Join(vDir, "v_mut.py"), []byte(vMutScript), 0o644)
	vMutRes := RunExternalVerifierDetailed(ctx, vCorpus, Stage1TaskSpec{TaskID: "V-MUT", VerifierRelPath: "verifiers/v_mut.py"}, armAWS, 5*time.Second)
	if vMutRes.Passed || !strings.Contains(vMutRes.Output, "Operation not permitted") {
		t.Fatalf("S1-F02 verifier workspace write NOT blocked by kernel: %+v", vMutRes)
	}
	if _, statErr := os.Stat(filepath.Join(armAWS, "mutated_by_verifier.txt")); statErr == nil {
		t.Fatalf("S1-F02 verifier mutated target workspace!")
	}

	// 7. File tools MUST reject symlinks, hardlinks, and ../ traversal!
	if err := os.Symlink(hostCanary, filepath.Join(armAWS, "sym_escape.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(hostCanary, filepath.Join(armAWS, "hard_escape.txt")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"sym_escape.txt", "hard_escape.txt", "../host_secret_key.txt"} {
		args, _ := json.Marshal(map[string]string{"path": bad})
		rf := rt.Execute(ctx, ToolCall{ID: "rf-bad", Name: "read_file", Args: args})
		if rf.OK || !rf.BlockedBySandbox || strings.Contains(rf.Output, "HOST_SECRET_CANARY") {
			t.Fatalf("S1-F02 read_file did not block %s: %+v", bad, rf)
		}
	}
	// Clean up test links before git test.
	_ = os.Remove(filepath.Join(armAWS, "sym_escape.txt"))
	_ = os.Remove(filepath.Join(armAWS, "hard_escape.txt"))

	// 8. Legitimate python3 + git inside arm workspace MUST still work seamlessly!
	rPy := runBash("python3 -B -c \"import hello; assert hello.VALUE == 7; print('PY_OK')\"")
	if !rPy.OK || !strings.Contains(rPy.Output, "PY_OK") {
		t.Fatalf("legitimate python3 failed under Seatbelt sandbox: %+v", rPy)
	}
	rGit := runBash("git init -q && git status -s && echo GIT_OK")
	if !rGit.OK || !strings.Contains(rGit.Output, "GIT_OK") {
		t.Fatalf("legitimate git failed under Seatbelt sandbox: %+v", rGit)
	}
}
