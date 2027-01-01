//go:build !darwin && !linux

package repository

import (
	"errors"
	"os"
)

// Publication requires an open-file-description lock inherited by update-ref.
func lockDelivery(*os.File) error { return errors.ErrUnsupported }
