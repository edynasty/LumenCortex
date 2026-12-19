package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestP4WP1R2LSPRootError proves a missing checkout root surfaces as a typed not-exist error
// instead of silently creating a manager on an unresolved path.
func TestP4WP1R2LSPRootError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	e := &Engine{workspace: missing}
	_, _, err := e.HostLSPService(context.Background(), "")
	if err == nil {
		t.Fatal("missing root produced a service")
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("err = %v, want errors.Is os.ErrNotExist", err)
	}
	e.lspMu.Lock()
	created := len(e.lspManagers)
	e.lspMu.Unlock()
	if created != 0 {
		t.Fatal("manager created for a missing root")
	}
}
