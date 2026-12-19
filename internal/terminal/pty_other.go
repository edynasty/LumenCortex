//go:build !darwin && !linux

package terminal

import "errors"

type terminalFile interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	Close() error
	SetSize(cols, rows int) error
}

type processHandle interface {
	Wait() error
	KillGroup()
}

type spawner func(cwd string, cols, rows int) (terminalFile, processHandle, error)

func exitCodeOf(err error) (int, bool) { return 0, false }

func defaultSpawn(cwd string, cols, rows int) (terminalFile, processHandle, error) {
	return nil, nil, ErrUnavailable
}

var _ = errors.New
