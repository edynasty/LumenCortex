//go:build darwin

package resource

import (
	"syscall"
	"unsafe"
)

// Darwin's proc_pid_rusage and proc_listpids are wrappers around __proc_info.
// Keep the ABI boundary here: no extra cgo dependency or access to driver internals.
const (
	procListPIDs  = 1
	procPIDRusage = 9
	procPgrpOnly  = 2
	procPPIDOnly  = 6
)

func processMemory(pid int) (*uint64, *uint64) {
	// sys/resource.h: rusage_info_v0, flavor RUSAGE_INFO_V0 (0).
	var usage struct {
		UUID                  [16]byte
		TimesWakeupsPageins   [5]uint64
		Wired, RSS, Footprint uint64
		Start, Exit           uint64
	}
	_, _, errno := syscall.Syscall6(syscall.SYS_PROC_INFO, procPIDRusage, uintptr(pid), 0, 0,
		uintptr(unsafe.Pointer(&usage)), unsafe.Sizeof(usage))
	if errno != 0 {
		return nil, nil
	}
	return &usage.RSS, &usage.Footprint
}

func groupMembers(group int, add func(int) bool) bool { return listPIDs(procPgrpOnly, group, add) }
func directChildren(pid int, add func(int) bool) bool { return listPIDs(procPPIDOnly, pid, add) }

func listPIDs(kind uintptr, id int, add func(int) bool) bool {
	// One extra entry distinguishes a complete page from arbitrary truncation.
	var pids [maxChildProcesses + 1]int32
	n, _, errno := syscall.Syscall6(syscall.SYS_PROC_INFO, procListPIDs, kind, uintptr(id), 0,
		uintptr(unsafe.Pointer(&pids[0])), unsafe.Sizeof(pids))
	if errno != 0 || n >= unsafe.Sizeof(pids) || n%4 != 0 {
		return false
	}
	for _, pid := range pids[:n/4] {
		if !add(int(pid)) {
			return false
		}
	}
	return true
}
