package safefs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRegularReadPinsIdentityAndLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "entry")
	if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRegular(path, nil, 4); !errors.Is(err, ErrLimit) {
		t.Fatalf("oversize file: %v", err)
	}
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if data, err := ReadRegular(path, info, 5); err == nil || data != nil {
		t.Fatal("replaced file returned under stale identity")
	}
	if data, err := ReadRegular(path, nil, 5); err != nil || string(data) != "other" {
		t.Fatalf("exact limit: %q, %v", data, err)
	}
}
