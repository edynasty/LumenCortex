//go:build unix

package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

const crashGrantEnv = "LCX_TEST_RECOVERY_GRANT_CRASH"

type crashGrantSpec struct {
	Root    string
	Command ChildRecoveryCommand
}

// Crash after an answered envelope and a durably committed read. Q16 therefore
// has a verifiable route without replaying a request whose delivery is unknown.
func TestHelperChildRecoveryGrantCrash(t *testing.T) {
	raw := os.Getenv(crashGrantEnv)
	if raw == "" {
		t.Skip("helper process only")
	}
	var spec crashGrantSpec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		t.Fatal(err)
	}
	e, s := openTaskEngine(t, spec.Root)
	c := spec.Command
	p := &executionRetryProvider{responses: []protocol.ProviderResponse{toolCallResponse(fmt.Sprintf("read-%d", c.Epoch), "list_dir", `{"path":"."}`)}}
	bindRef(e, "b0", p)
	settled := make(chan struct{})
	testHookAfterToolCommit = func() { close(settled); select {} } // parent reaps this helper with SIGKILL
	id := c.ChildID
	debit := false
	if id == "" {
		id = recoveryReadChild(t, &subagentController{supervisor: s, parentID: c.ParentID}, "inspect files")
	} else {
		r, err := s.RecoverNativeChild(context.Background(), c)
		if err != nil {
			t.Fatal(err)
		}
		debit = r.FaultDebit
	}
	<-settled
	row, err := e.store.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(ChildRecoveryResult{SessionID: id, RunID: row.CurrentRunID, Epoch: row.RunEpoch, FaultDebit: debit}); err != nil {
		t.Fatal(err)
	}
	select {} // never return before the parent observes the handshake
}

func crashAuthorizedRun(t *testing.T, root string, c ChildRecoveryCommand) ChildRecoveryResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHelperChildRecoveryGrantCrash$", "-test.count=1")
	raw, err := json.Marshal(crashGrantSpec{root, c})
	if err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(os.Environ(), crashGrantEnv+"="+string(raw))
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	reaped := false
	defer func() {
		if !reaped {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatalf("helper handshake: %q %v", line, err)
	}
	var r ChildRecoveryResult
	if err := json.Unmarshal([]byte(line), &r); err != nil {
		t.Fatalf("helper handshake %q: %v", line, err)
	}
	if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	reaped = true
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("expected SIGKILL, got %v", err)
	}
	return r
}

func TestHostChildGrantAfterFiveCrashRecoveries(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	t.Cleanup(func() { s.Close(); _ = e.Close() })
	parent := newParentSession(t, e, &recordingProvider{})
	c := ChildRecoveryCommand{ParentID: parent, Action: ChildResume}
	for i := 0; i <= session.DefaultChildFaultRecoveries; i++ {
		r := crashAuthorizedRun(t, root, c)
		if r.Epoch != int64(i+1) || r.FaultDebit != (i > 0) || r.SessionID == "" || r.RunID == c.RunID {
			t.Fatalf("crash %d %+v", i, r)
		}
		c.ChildID, c.RunID, c.Epoch, c.CommandID = r.SessionID, r.RunID, r.Epoch, fmt.Sprintf("resume-%d", i+1)
	}
	const requests = 1 + session.DefaultChildFaultRecoveries
	if _, err := s.RecoverNativeChild(ctx, c); !errors.Is(err, session.ErrRecoveryLimit) {
		t.Fatalf("unapproved sixth: %v", err)
	}
	if n := len(envelopeRows(t, e, c.ChildID)); n != requests {
		t.Fatalf("denial admitted request %d", n)
	}
	if err := s.AuthorizeNativeChildRecovery(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.AuthorizeNativeChildRecovery(ctx, c); err != nil {
		t.Fatal(err)
	}
	if s.Active(c.ChildID) || len(envelopeRows(t, e, c.ChildID)) != requests {
		t.Fatal("grant started the child")
	}
	s.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	peer, other := openTaskEngine(t, root)
	defer peer.Close()
	defer other.Close()
	p := &recordingProvider{final: "done"}
	bindRef(peer, "b0", p)
	wrong := c
	wrong.CommandID = "not-approved"
	if _, err := other.RecoverNativeChild(ctx, wrong); !errors.Is(err, session.ErrRecoveryLimit) {
		t.Fatalf("transferred grant: %v", err)
	}
	if _, err := other.recoverNativeChild(ctx, c); !errors.Is(err, session.ErrRecoveryLimit) {
		t.Fatalf("model path spent Host grant: %v", err)
	}
	r, err := other.RecoverNativeChild(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, other, c.ChildID)
	again, err := other.RecoverNativeChild(ctx, c)
	if err != nil || r != again || !r.FaultDebit || r.Epoch != c.Epoch+1 || len(p.requests) != 1 {
		t.Fatalf("sixth/replay: %+v %+v calls=%d err=%v", r, again, len(p.requests), err)
	}
	if err := other.AuthorizeNativeChildRecovery(ctx, c); err != nil {
		t.Fatalf("lost grant ACK after expenditure: %v", err)
	}
	row, err := peer.store.Get(ctx, c.ChildID)
	if err != nil || row.Status != "completed" || len(envelopeRows(t, peer, c.ChildID)) != requests+1 {
		t.Fatalf("final status=%s err=%v", row.Status, err)
	}
}
