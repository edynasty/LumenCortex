//go:build cgo

package runtime

import (
	"errors"
	"fmt"
	"testing"

	"github.com/mattn/go-sqlite3"
)

func TestFirstChildRunErrorOnlyClassifiesSQLiteTriggerRefusal(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"trigger", sqlite3.Error{Code: sqlite3.ErrConstraint, ExtendedCode: sqlite3.ErrConstraintTrigger}, true},
		{"unique", sqlite3.Error{Code: sqlite3.ErrConstraint, ExtendedCode: sqlite3.ErrConstraintUnique}, false},
		{"busy", sqlite3.Error{Code: sqlite3.ErrBusy}, false},
		{"io", sqlite3.Error{Code: sqlite3.ErrIoErr}, false},
		{"untyped", errors.New("constraint failed"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cause := fmt.Errorf("begin first Run: %w", tc.err)
			got := firstChildRunError(cause)
			if !errors.Is(got, cause) || definiteChildLaunchRefusal(got) != tc.want {
				t.Fatalf("firstChildRunError(%v) = %v; want original cause and definite refusal = %t", cause, got, tc.want)
			}
		})
	}
}
