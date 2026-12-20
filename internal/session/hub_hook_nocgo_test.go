//go:build !cgo

package session

import (
	"context"
	"errors"
)

func setLeaseUpdateHook(context.Context, *Store, func()) error {
	return errors.New("SQLite lease update hooks require CGO_ENABLED=1")
}
