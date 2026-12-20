//go:build !darwin && !linux

package repository

import (
	"context"
	"os"
	"path/filepath"

	"github.com/edynasty/LumenCortex/internal/commandeffect"
)

// The daemon's Git mutation surface is unavailable on these platforms. Retain
// the local Engine's existing removal behavior.
func removeUntrackedGitFile(ctx context.Context, root, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(path))); err != nil {
		return err
	}
	commandeffect.Mark(ctx)
	return nil
}
