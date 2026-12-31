//go:build darwin || linux

package resource

import (
	"bufio"
	"context"
	"os/exec"
	"runtime"
	"syscall"
	"testing"
)

func TestObserveProcessOwnedTree(t *testing.T) {
	// A second registered handle for a tree member must not double count it.
	// The pipe handshake keeps both processes alive, without timing assumptions.
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", `/bin/sh -c 'echo ready; read line'; exit 0`)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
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
	defer func() {
		in.Close()
		cmd.Wait()
	}()
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("child handshake: %q, %v", line, err)
	}
	if got := ObserveProcess(t.Context()).Children; got.State != "available" || got.RSSBytes == nil || *got.RSSBytes != 0 || got.Roots != 0 {
		t.Fatalf("unregistered processes counted: %+v", got)
	}
	untrack := TrackChild(cmd)
	defer untrack()
	second := TrackChild(cmd)
	stats := ObserveProcess(t.Context())
	second()
	if stats.HeapAllocBytes == 0 || stats.HeapInuseBytes < stats.HeapAllocBytes || stats.SysBytes < stats.HeapInuseBytes || stats.RSSBytes == nil || *stats.RSSBytes == 0 {
		t.Fatalf("invalid process sample: %+v", stats)
	}
	if runtime.GOOS == "darwin" && (stats.PhysFootprintBytes == nil || *stats.PhysFootprintBytes == 0) {
		t.Fatalf("no Darwin physical footprint: %+v", stats)
	}
	if got := stats.Children; got.State != "available" || got.Roots != 2 || got.Count != 2 || got.RSSBytes == nil || *got.RSSBytes == 0 {
		t.Fatalf("owned process tree: %+v", got)
	}
	// The same group leader and children can also be discovered through a
	// private job group; group membership must not double-count the tree.
	pid := cmd.Process.Pid
	if count, _, ok := walkChildren(t.Context(), []childRoot{{pid: pid, group: pid}}); !ok || count != 2 {
		t.Fatalf("private process group: count=%d complete=%t", count, ok)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := ObserveProcess(ctx).Children; got.State != "unknown" || got.RSSBytes != nil {
		t.Fatalf("cancelled observation produced a total: %+v", got)
	}
}
