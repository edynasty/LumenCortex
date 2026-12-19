package host

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/procrt"
	"github.com/edynasty/LumenCortex/runtime"
)

// Run a real, pipe-held child without depending on a shell or eval opt-in.
func TestP4WP3CensusChild(t *testing.T) {
	if os.Getenv("LCX_TEST_CENSUS_CHILD") != "1" {
		return
	}
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		t.Fatal(err)
	}
}

// Exercise registry measurements that a bare CmdHandle cannot provide, and
// allow a test to withdraw a session after admission, while List samples it.
type p4CensusMeasured struct {
	*procrt.CmdHandle
	onRead func()
}

func (p *p4CensusMeasured) TreePIDs() []int { return []int{42, 43} }
func (p *p4CensusMeasured) Usage() procrt.Usage {
	if p.onRead != nil {
		p.onRead()
	}
	return procrt.Usage{CPUMs: 17, RSSBytes: 289, MemoryPeakBytes: 373}
}
func (p *p4CensusMeasured) Enforcement() procrt.Enforcement {
	return procrt.Enforcement{Memory: procrt.Supervised, CPU: procrt.Hard, Disk: procrt.None,
		MemoryLimitBytes: 8192, MemoryRuntimeCapBytes: 4096, MemoryPollMS: 75,
		Notes: []string{"private-launcher-detail"}}
}

func TestP4WP3CensusSessionFiltering(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	f := newP4Fixture(t, false)
	newSession := func() string {
		t.Helper()
		s, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "census"})
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	owner, other := newSession(), newSession()
	call := func(id string) (json.RawMessage, error) {
		scope := f.scope()
		scope.SessionID = id
		return f.facade.Call(ctx, f.cc(""), hostapi.MethodProcessesCensus, p4MustJSON(t, hostapi.ProcessesCensusRequest{
			Scope: scope, AttachmentID: f.attachment,
		}))
	}
	list := func(id string) []hostapi.ProcessView {
		t.Helper()
		raw, err := call(id)
		if err != nil {
			t.Fatal(err)
		}
		var v hostapi.ProcessesCensusView
		if err := json.Unmarshal(raw, &v); err != nil || v.Processes == nil || bytes.Contains(raw, []byte("private-launcher-detail")) {
			t.Fatalf("invalid census: %s, err=%v", raw, err)
		}
		return v.Processes
	}
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestP4WP3CensusChild$")
	cmd.Env = append(os.Environ(), "LCX_TEST_CENSUS_CHILD=1")
	pipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = pipe.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	measured := &p4CensusMeasured{CmdHandle: procrt.NewCmdHandle(cmd)}
	remove := procrt.Default().Register(procrt.Owner{SessionID: owner, Component: procrt.ComponentJob, RunID: "r1", ObjectID: "j1"}, measured)
	defer remove()
	defer procrt.RegisterCommand(procrt.Owner{SessionID: other, Component: procrt.ComponentHook, ObjectID: "other"}, cmd)()
	defer procrt.RegisterCommand(procrt.Owner{Component: procrt.ComponentBash}, cmd)()
	rows := list(owner)
	if len(rows) != 1 {
		t.Fatalf("expected only the authorized registration, got %+v", rows)
	}
	if _, err := time.Parse(time.RFC3339, rows[0].StartedAt); err != nil {
		t.Fatal(err)
	}
	want := hostapi.ProcessView{
		Owner: hostapi.ProcessOwner{SessionID: owner, RunID: "r1", Component: "job", ObjectID: "j1"},
		PID:   cmd.Process.Pid, TreePIDs: []int{42, 43}, State: procrt.StateRunning, StartedAt: rows[0].StartedAt,
		CPUMS: 17, RSSBytes: 289, MemoryPeakBytes: 373,
		MemoryEnforcement: procrt.Supervised, CPUEnforcement: procrt.Hard, DiskEnforcement: procrt.None,
		MemoryLimitBytes: 8192, MemoryRuntimeCapBytes: 4096, MemoryPollMS: 75,
	}
	if !reflect.DeepEqual(rows[0], want) {
		t.Fatalf("process = %+v, want %+v", rows[0], want)
	}
	if got := list(other); len(got) != 1 || got[0].Owner.ObjectID != "other" || got[0].TreePIDs == nil || len(got[0].TreePIDs) != 0 || got[0].CPUMS != 0 {
		t.Fatalf("unmeasured command = %+v", got)
	}
	remove()
	if got := list(owner); len(got) != 0 {
		t.Fatalf("unregistered process remained visible: %+v", got)
	}
	// Revocation while a handle is sampled must suppress even the result that
	// was already authorized at admission. A fenced owner then looks missing.
	var fenceErr error
	measured.onRead = func() {
		_, fenceErr = f.engine.RevokeSource(ctx, runtime.SourceSession, owner, "census_test")
	}
	defer procrt.Default().Register(procrt.Owner{SessionID: owner}, measured)()
	grants := slices.DeleteFunc(slices.Clone(hostapi.SupportedCapabilities()), func(c string) bool { return c == hostapi.CapProcessesCensusRead })
	f.gate.SetGrants(grants)
	if raw, err := call(owner); len(raw) != 0 || hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("without census grant: %s, %v", raw, err)
	}
	f.gate.SetGrants(hostapi.SupportedCapabilities())
	raw, err := call(owner)
	if fenceErr != nil || len(raw) != 0 || hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("fence at delivery: %s, %v, revoke=%v", raw, err, fenceErr)
	}
	_, fenced := call(owner)
	_, missing := call("missing-session")
	if hostapi.CodeOf(fenced) != hostapi.CodeNotFound || hostapi.CodeOf(missing) != hostapi.CodeNotFound || !bytes.Equal(p4MustJSON(t, fenced), p4MustJSON(t, missing)) {
		t.Fatalf("fenced session distinguished from missing: %v vs %v", fenced, missing)
	}
}
