//go:build !darwin && !linux

package resource

import "os/exec"

// Never substitute peak RSS (getrusage) for current resident bytes.
const childProvider = false

func childGroup(*exec.Cmd) int                { return 0 }
func processMemory(int) (*uint64, *uint64)    { return nil, nil }
func groupMembers(int, func(int) bool) bool   { return false }
func directChildren(int, func(int) bool) bool { return false }
