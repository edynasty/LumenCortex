//go:build linux

package resource

import (
	"bytes"
	"io"
	"os"
	"strconv"
)

func processMemory(pid int) (*uint64, *uint64) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/statm")
	if err != nil {
		return nil, nil
	}
	fields := bytes.Fields(data)
	if len(fields) < 2 {
		return nil, nil
	}
	pages, err := strconv.ParseUint(string(fields[1]), 10, 64)
	if err != nil {
		return nil, nil
	}
	rss := pages * uint64(os.Getpagesize())
	return &rss, nil
}

// Linux exposes children per thread, not per process group. The pinned guard
// and the launched shell are siblings; traverse both without reading other PIDs.
func groupMembers(group int, add func(int) bool) bool { return add(group) }

func directChildren(pid int, add func(int) bool) bool {
	path := "/proc/" + strconv.Itoa(pid) + "/task"
	dir, err := os.Open(path)
	if err != nil {
		return false
	}
	defer dir.Close()
	threads, err := dir.Readdirnames(maxChildProcesses + 1)
	if err != nil || len(threads) == 0 || len(threads) > maxChildProcesses {
		return false
	}
	for _, thread := range threads {
		f, err := os.Open(path + "/" + thread + "/children")
		if err != nil {
			return false
		}
		// A decimal pid_t fits ten digits plus a space.
		const limit = maxChildProcesses*11 + 1
		data, err := io.ReadAll(io.LimitReader(f, limit))
		f.Close()
		if err != nil || len(data) == limit {
			return false
		}
		for _, field := range bytes.Fields(data) {
			child, err := strconv.Atoi(string(field))
			if err != nil || !add(child) {
				return false
			}
		}
	}
	return true
}
