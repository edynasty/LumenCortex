//go:build !darwin

package appswap

import "errors"

// Launch is only available on macOS.
func Launch(target, stage string) error { return errors.ErrUnsupported }

func runHelper() error { return errors.ErrUnsupported }
