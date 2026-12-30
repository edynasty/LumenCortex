//go:build darwin || linux

package appswap

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

const (
	bundle     = "LumenCortex Desktop.app"
	mainBinary = "Contents/MacOS/LumenCortex"
	companion  = "Contents/MacOS/lcx"

	stageDir    = 0
	originalDir = 1
	incomingDir = 4
	parentDir   = 7
)

// Keep the exact directories and both executables pinned across exec and
// shutdown. Reopening a path after the wait could act on a different update.
type plan struct {
	target, stage string
	files         [parentDir + 1]*os.File // stage, installed and incoming bundles + executables, common parent
}

func (p *plan) close() {
	for _, f := range p.files {
		if f != nil {
			_ = f.Close()
		}
	}
}

func prepare(target, stage, exe string) (*plan, error) {
	if !filepath.IsAbs(target) || filepath.Base(target) != bundle || filepath.Clean(target) != target ||
		filepath.Join(target, mainBinary) != exe || filepath.Dir(stage) != filepath.Dir(target) ||
		filepath.Clean(stage) != stage || !privateName(filepath.Base(stage), ".lcx-update-") {
		return nil, errors.New("expected the running Desktop bundle and its private sibling staging directory")
	}
	p := &plan{target: target, stage: stage}
	if err := p.pin(); err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}

func (p *plan) pin() error {
	next := filepath.Join(p.stage, bundle)
	paths := [...]string{p.stage, p.target, filepath.Join(p.target, mainBinary), filepath.Join(p.target, companion),
		next, filepath.Join(next, mainBinary), filepath.Join(next, companion), filepath.Dir(p.target)}
	var device uint64
	for i, path := range paths {
		fi, err := os.Lstat(path)
		if err != nil {
			return err
		}
		stat := fi.Sys().(*syscall.Stat_t)
		if i == stageDir {
			if fi.Mode().Perm() != 0700 || stat.Uid != uint32(os.Geteuid()) {
				return errors.New("Desktop staging directory is not private")
			}
			device = uint64(stat.Dev)
		}
		dir := i == stageDir || i == originalDir || i == incomingDir || i == parentDir
		if uint64(stat.Dev) != device || (dir && !fi.IsDir()) ||
			(!dir && (!fi.Mode().IsRegular() || fi.Mode().Perm()&0111 == 0 || stat.Nlink != 1)) {
			return fmt.Errorf("invalid Desktop update entry: %s", path)
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		p.files[i] = f
		if !matches(f, path) {
			return fmt.Errorf("Desktop update path changed or contains a symlink: %s", path)
		}
	}
	entries, err := p.files[stageDir].Readdirnames(2)
	if err != nil || len(entries) != 1 || entries[0] != bundle {
		return errors.New("unexpected Desktop staging contents")
	}
	return nil
}

func matches(f *os.File, path string) bool {
	real, err := filepath.EvalSymlinks(path)
	if err != nil || real != path {
		return false
	}
	want, err := f.Stat()
	if err != nil {
		return false
	}
	got, err := os.Lstat(path)
	return err == nil && os.SameFile(want, got)
}

func (p *plan) installed(path string, incoming bool) bool {
	i := originalDir
	if incoming {
		i = incomingDir
	}
	return matches(p.files[i], path) && matches(p.files[i+1], filepath.Join(path, mainBinary)) &&
		matches(p.files[i+2], filepath.Join(path, companion))
}

// Both names always exist. An exchange reverses which pinned bundle each names.
func (p *plan) intact(updated bool) bool {
	stage, err := p.files[stageDir].Stat()
	return err == nil && stage.Mode().Perm() == 0700 && stage.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid()) &&
		matches(p.files[parentDir], filepath.Dir(p.target)) && matches(p.files[stageDir], p.stage) &&
		p.installed(p.target, updated) && p.installed(filepath.Join(p.stage, bundle), !updated)
}

// After exchange the staging slot is the only backup. Never clean it on a
// failed rollback or if either side changed during startup.
func (p *plan) discard(updated bool) error {
	root, err := os.OpenRoot(p.stage)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Stat(".")
	want, statErr := p.files[stageDir].Stat()
	if err != nil || statErr != nil || !os.SameFile(info, want) || !p.intact(updated) {
		return errors.New("refusing to remove a changed Desktop update")
	}
	if err := root.RemoveAll(bundle); err != nil {
		return err
	}
	if matches(p.files[stageDir], p.stage) {
		_ = os.Remove(p.stage) // only if empty; preserve unexpected entries
	}
	return nil
}

func (p *plan) swap(exchange, launch, reopen func() error) error {
	restart := func(cause error) error {
		if !p.installed(p.target, false) {
			return errors.Join(cause, errors.New("original Desktop bundle is no longer installed"))
		}
		return errors.Join(cause, reopen())
	}
	if !p.intact(false) {
		return restart(errors.New("Desktop update changed before installation"))
	}
	if err := exchange(); err != nil {
		return restart(errors.Join(err, p.discard(false)))
	}
	if !p.intact(true) {
		return fmt.Errorf("Desktop update changed during exchange; inspect %s", p.stage)
	}
	err := launch()
	if err == nil {
		return p.discard(true)
	}
	if !p.intact(true) {
		return errors.Join(err, fmt.Errorf("Desktop update changed before rollback; inspect %s", p.stage))
	}
	if rollbackErr := exchange(); rollbackErr != nil {
		return errors.Join(err, fmt.Errorf("restore Desktop from %s: %w", filepath.Join(p.stage, bundle), rollbackErr))
	}
	return restart(errors.Join(err, p.discard(false)))
}
