package runtime

import (
	"context"
	"errors"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"os"
	"path/filepath"
)

// InspectCurrentMCPCatalogAuthority is local and read-only. Only the existing
// machine-local state for the current workspace can be selected; there is no
// arbitrary path, capability token, DB open/migration, or provider startup.
func InspectCurrentMCPCatalogAuthority(ctx context.Context) (mcp.CatalogInspection, error) {
	if e := ctx.Err(); e != nil {
		return mcp.CatalogInspection{}, e
	}
	wd, e := os.Getwd()
	if e != nil {
		return mcp.CatalogInspection{}, e
	}
	ws, e := canonicalPath(wd)
	if e != nil {
		return mcp.CatalogInspection{}, e
	}
	state, e := externalStateDir(ws)
	if e != nil {
		return mcp.CatalogInspection{}, e
	}
	rel, e := filepath.Rel(ws, state)
	if e != nil || rel == "." || !filepath.IsAbs(state) || !(rel == ".." || len(rel) > 3 && rel[:3] == ".."+string(filepath.Separator)) {
		return mcp.CatalogInspection{}, errors.New("refusing a catalog root inside the workspace")
	}
	return mcp.InspectCatalogAuthority(ctx, filepath.Join(state, "mcp-catalog")), nil
}
