package main

import (
	"context"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
)

// GetLSPDiagnosticsStatus returns the classified shared-disk diagnostics view
// (not-running, not-published, stale, clean, or published) without starting a language server.
// When syncDisk is true and the mapped server is already live and ready in daemon mode, it
// explicitly synchronizes the file from disk before reading diagnostics.
func (a *App) GetLSPDiagnosticsStatus(sessionID, path, language string, syncDisk bool) (backend.LSPDiagnosticsResult, error) {
	return a.backend.LSPDiagnosticsStatus(context.Background(), sessionID, path, language, syncDisk)
}
