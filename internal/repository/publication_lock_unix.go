//go:build darwin || linux

package repository

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func lockDelivery(f *os.File) error {
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return ErrDeliveryBusy
	}
	return err
}
