//go:build unix

package toolset

import "syscall"

const wp8Nonblock = syscall.O_NONBLOCK
