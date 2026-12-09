package mcp

import (
	"context"
	"errors"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"os"
	"path/filepath"
	"runtime"
)

type CatalogInspection struct {
	RootState                          string `json:"rootState"`
	MetadataValid                      bool   `json:"metadataValid"`
	ManagedColdEnabled                 bool   `json:"managedColdEnabled"`
	MutatingRepairEnabled              bool   `json:"mutatingRepairEnabled"`
	Slots, Claims, Reservations, Stale int
	Reason                             string `json:"reason"`
}

// Namespace presence is a reason to SUPPRESS fallback. It is never proof of
// permission to admit, migrate, overwrite or interpret an unknown authority.
func legacyCatalogBlocked(dir string) (bool, string) {
	// An unsupported OS cannot admit v2. In the absence of any managed
	// residue it keeps its separate pre-upgrade legacy behavior.
	for _, name := range []string{"v2", ".v1-quarantine"} {
		if _, e := os.Lstat(filepath.Join(dir, name)); e == nil {
			return true, "v2 or preserved-state namespace present"
		} else if !errors.Is(e, os.ErrNotExist) {
			return true, "namespace identity unavailable"
		}
	}
	return false, ""
}
func catalogRootIdentity(dir string) (string, error) {
	k, e := safefs.PhysicalCatalogDirectory(dir)
	if e != nil {
		return "", e
	}
	return chash([]byte("lc.catalog.root.v2\x00" + k)), nil
}

// InspectCatalogAuthority reads only one fixed metadata location. It needs no
// Engine, database connection, credentials, network, or mutable owner grant.
func InspectCatalogAuthority(ctx context.Context, dir string) CatalogInspection {
	out := CatalogInspection{RootState: "R_UNKNOWN_CORRUPT", Reason: "unverified catalog root"}
	if ctx.Err() != nil {
		out.Reason = "inspection cancelled"
		return out
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		out.RootState, out.Reason = "R_UNSUPPORTED_FS", "managed cold persistence is not qualified on this platform"
		return out
	}
	blocked, _ := legacyCatalogBlocked(dir)
	if !blocked {
		out.RootState, out.Reason = "R_UNINIT", "no v2 namespace observed; this does not authorize bootstrap"
		return out
	}
	fs, e := safefs.Open(dir)
	if e != nil {
		return out
	}
	defer fs.Close()
	key, e := catalogRootIdentity(dir)
	if e != nil {
		return out
	}
	raw, e := fs.ReadCatalogManifestForInspection()
	if e != nil {
		out.Reason = "v2 state exists but a complete readable manifest is unavailable"
		return out
	}
	r, e := readRootV2(raw, key)
	if e != nil {
		out.Reason = "invalid catalog authority identity, encoding or checksum"
		return out
	}
	out.MetadataValid = true
	for _, item := range r.slots {
		if item == nil {
			continue
		}
		a := item.([]any)
		out.Slots++
		if a[5] != nil {
			out.Reservations++
		}
		if a[6] != nil {
			out.Claims++
		}
		if a[7] != nil {
			out.Claims++
		}
		if a[8] != nil {
			out.Stale++
		}
	}
	if r.quarantine != 0 {
		out.Reason = "sealed authority is quarantined"
		return out
	}
	out.RootState = "R_HEALTHY"
	if out.Slots == 256 {
		out.RootState = "R_CAPACITY_FULL"
	}
	out.Reason = "valid metadata snapshot; no external deployment/owner broker or per-volume durability admission"
	return out
}
