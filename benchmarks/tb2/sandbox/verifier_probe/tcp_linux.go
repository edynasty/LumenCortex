package main

import (
	"syscall"
	"unsafe"
)

func tcpState(fd int) string {
	var info [256]byte
	n := uint32(len(info))
	_, _, err := syscall.Syscall6(syscall.SYS_GETSOCKOPT, uintptr(fd), syscall.IPPROTO_TCP,
		syscall.TCP_INFO, uintptr(unsafe.Pointer(&info[0])), uintptr(unsafe.Pointer(&n)), 0)
	if err != 0 || n == 0 {
		return "unknown"
	}
	switch info[0] {
	case 1:
		return "established"
	case 2:
		return "syn_sent"
	case 7:
		return "closed"
	default:
		return "unknown"
	}
}
