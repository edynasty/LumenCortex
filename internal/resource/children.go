package resource

import (
	"context"
	"os/exec"
	"sync"
)

// ChildStats covers only live LSP, ACP and background-job registrations in this
// process. An incomplete walk never presents a partial sum as the total.
type ChildStats struct {
	State    string  `json:"state"`
	Roots    int     `json:"roots"`
	Count    int     `json:"count,omitempty"`
	RSSBytes *uint64 `json:"rssBytes"`
}

const maxChildProcesses = 512

type childRoot struct{ pid, group int }

var children = struct {
	sync.Mutex
	roots map[*childRoot]struct{}
	epoch uint64
}{roots: make(map[*childRoot]struct{})}

// TrackChild records only a successfully started command. The sole waiter
// unregisters it after reaping. This registry never signals a numeric PID.
func TrackChild(cmd *exec.Cmd) func() {
	root := &childRoot{pid: cmd.Process.Pid, group: childGroup(cmd)}
	children.Lock()
	children.roots[root] = struct{}{}
	children.epoch++
	children.Unlock()
	return func() {
		children.Lock()
		delete(children.roots, root)
		children.epoch++
		children.Unlock()
	}
}

func observeChildren(ctx context.Context) ChildStats {
	children.Lock()
	out := ChildStats{Roots: len(children.roots), State: "unknown"}
	if !childProvider || out.Roots > maxChildProcesses {
		children.Unlock()
		if !childProvider {
			out.State = "unavailable"
		}
		return out
	}
	if out.Roots == 0 {
		children.Unlock()
		return ChildStats{State: "available", RSSBytes: new(uint64)}
	}
	epoch := children.epoch
	roots := make([]childRoot, 0, out.Roots)
	for root := range children.roots {
		roots = append(roots, *root)
	}
	children.Unlock()
	count, rss, ok := walkChildren(ctx, roots)
	children.Lock()
	unchanged := epoch == children.epoch
	children.Unlock()
	if ok && unchanged {
		out.State, out.Count, out.RSSBytes = "available", count, &rss
	}
	return out
}

func walkChildren(ctx context.Context, roots []childRoot) (int, uint64, bool) {
	seen := make(map[int]struct{}, len(roots))
	queue := make([]int, 0, len(roots))
	add := func(pid int) bool {
		if _, found := seen[pid]; found {
			return true
		}
		if pid <= 0 || len(seen) >= maxChildProcesses {
			return false
		}
		seen[pid] = struct{}{}
		queue = append(queue, pid)
		return true
	}
	for _, root := range roots {
		if ctx.Err() != nil || !add(root.pid) || (root.group > 0 && !groupMembers(root.group, add)) {
			return 0, 0, false
		}
	}
	var sum uint64
	for i := 0; i < len(queue); i++ {
		if ctx.Err() != nil {
			return 0, 0, false
		}
		pid := queue[i]
		rss, _ := processMemory(pid)
		if rss == nil || !directChildren(pid, add) {
			return 0, 0, false
		}
		sum += *rss
	}
	return len(seen), sum, true
}
