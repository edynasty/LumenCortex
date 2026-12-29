//go:build darwin || linux

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

func TestCLIExternalHarnessPastedApprovals(t *testing.T) {
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer slave.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	choose := harnessApprover(ctx, slave)
	if _, err := master.Write([]byte("2\n1\n\n")); err != nil {
		t.Fatal(err)
	}
	p := lcx.HarnessPermission{Options: []lcx.HarnessPermissionOption{
		{OptionID: "yes", Kind: "allow_once"}, {OptionID: "no", Kind: "reject_once"},
	}}
	for i, want := range []string{"no", "yes", ""} {
		if got := choose(ctx, p); got != want || ctx.Err() != nil {
			t.Fatalf("approval %d: %q want %q, %v", i, got, want, ctx.Err())
		}
	}
}

// Make EOF happen after the CLI is actually waiting at the terminal, not
// while the protocol reader is still delivering the callback.
func TestHarnessCLIApprovalPeer(t *testing.T) {
	if os.Args[len(os.Args)-1] != "approval-peer" {
		return
	}
	decoder := json.NewDecoder(os.Stdin)
	for _, reply := range []string{`{"protocolVersion":1}`, `{"sessionId":"cli"}`} {
		var frame struct{ ID int }
		if decoder.Decode(&frame) != nil {
			os.Exit(2)
		}
		fmt.Printf("{\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":%s}\n", frame.ID, reply)
	}
	var frame struct{ Method string }
	if decoder.Decode(&frame) != nil || frame.Method != "session/prompt" {
		os.Exit(3)
	}
	fmt.Println(`{"jsonrpc":"2.0","id":"p","method":"session/request_permission","params":{"sessionId":"cli","toolCall":{"title":"Edit file?"},"options":[{"optionId":"y","kind":"allow_once","name":"Yes"}]}}`)
	for until := time.Now().Add(8 * time.Second); time.Now().Before(until); {
		if _, err := os.Stat("awaiting-input"); err == nil {
			os.Exit(4)
		}
		time.Sleep(10 * time.Millisecond)
	}
	os.Exit(5)
}

func TestCLIExternalHarnessPeerDeathDuringApprovalIsFailure(t *testing.T) {
	file, ws := isolatedCLIEnv(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	writeConfig(t, file, fmt.Sprintf(`{"trustedWorkspaces":[%q],"harnesses":{"agy":{"path":%q,"args":["-test.run=^TestHarnessCLIApprovalPeer$","--","approval-peer"]}}}`, ws, exe))
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer slave.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "harness", "agy", "task")
	var out bytes.Buffer
	cmd.Dir, cmd.Stdin, cmd.Stdout = ws, slave, &out
	cmd.Env = append(os.Environ(), "LCX_TEST_RUN_MAIN=1")
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	prompted := false
	reader := bufio.NewReader(stderr)
	for {
		line, err := reader.ReadString(':')
		if strings.Contains(line, "Choose a number") {
			prompted = true
			if err := os.WriteFile(filepath.Join(ws, "awaiting-input"), nil, 0600); err != nil {
				t.Error(err)
				cancel()
			}
		}
		if err != nil {
			break
		}
	}
	var result struct{ Status, ExitKind string }
	if err := cmd.Wait(); !prompted || err == nil || ctx.Err() != nil || json.Unmarshal(out.Bytes(), &result) != nil || result.Status != "failed" || result.ExitKind != "protocol_error" {
		t.Fatalf("approval=%v exit=%v output=%s", prompted, err, out.String())
	}
}
