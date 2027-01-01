//go:build unix

package backend

import "syscall"

// A FIFO with no writer must not block Open before we can fstat it.
const notebookOpenFlags = syscall.O_NONBLOCK | syscall.O_NOCTTY
