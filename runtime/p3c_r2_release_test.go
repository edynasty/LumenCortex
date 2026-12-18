package runtime

import (
	"errors"
	"testing"
)

func TestP3CR2RecoveryReleaseErrors(t *testing.T) {
	operation := errors.New("operation")
	release := errors.New("release")
	for _, op := range []error{nil, operation} {
		for _, rel := range []error{nil, release} {
			n := 0
			err := func() (e error) { defer finishRecoveryRelease(&e, func() error { n++; return rel }); return op }()
			if n != 1 || (op == nil && rel == nil) != (err == nil) || (op != nil && !errors.Is(err, op)) || (rel != nil && !errors.Is(err, rel)) {
				t.Fatal(n, op, rel, err)
			}
		}
	}
}
