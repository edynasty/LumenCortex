package mcp

import (
	"context"
	"errors"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"os"
	"path/filepath"
	"runtime"
)

// Resolve legacy compatibility aliases only when the original physically named
// scope is not enrolled. Existing enrolled files are always descriptor-read.
var scopeVolatile safefs.CatalogProcessFences

func fenceScope(l lockedScope) error {
	l.t.quarantine = 1
	e := l.persist()
	if e != nil {
		scopeVolatile.Remember(l.t.key, l.t.inc)
	}
	return errors.Join(errAuthorityUnknown, e)
}

func scopeWriteTarget(abs string) (string, error) {
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		parent, e := filepath.EvalSymlinks(filepath.Dir(abs))
		if e == nil {
			fixed := filepath.Join(parent, filepath.Base(abs))
			meta, _, e := safefs.CatalogDocumentAddress(fixed, "scope")
			if e != nil {
				return "", e
			}
			found, e := safefs.CatalogParticipantExists(meta)
			if e != nil {
				return "", e
			}
			if found {
				return fixed, nil
			}
			if resolved, er := filepath.EvalSymlinks(fixed); er == nil {
				return resolved, nil
			}
			return fixed, nil // absent leaf, but its physical parent is already known
		}
		if e != nil && !os.IsNotExist(e) {
			return "", e
		}
	}
	if resolved, e := filepath.EvalSymlinks(abs); e == nil {
		return resolved, nil
	}
	return abs, nil
}

// This route coordinates already-authorized document writes. A sidecar requires
// participation or refusal; discovering one does NOT admit a cold reader or enroll.
func writeEnrolledScope(ctx context.Context, path string, target []byte, expected string) (bool, safefs.Publication, error) {
	return writeEnrolledScopeKind(ctx, path, target, expected, -1)
}
func writeEnrolledScopeKind(ctx context.Context, path string, target []byte, expected string, wantKind int) (bool, safefs.Publication, error) {
	p := safefs.NewPublication(path, expected, configDigest(target))
	rej := func(s string, e error) (bool, safefs.Publication, error) { return true, p, p.Rejected(s, e) }
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return false, p, nil
	}
	if _, e := os.Stat(filepath.Dir(path)); os.IsNotExist(e) {
		return false, p, nil
	}
	meta, key, e := safefs.CatalogDocumentAddress(path, "scope")
	if os.IsNotExist(e) {
		return false, p, nil
	}
	if e != nil {
		return rej("scope-document-key", e)
	}
	yes, e := safefs.CatalogParticipantExists(meta)
	if e != nil {
		return rej("scope-namespace", e)
	}
	if !yes {
		return false, p, nil
	}
	fs, e := safefs.Open(meta)
	if e != nil {
		return rej("scope-parent", e)
	}
	defer fs.Close()
	l, e := fs.TryCatalogLease("scope.lock", false, false)
	if e != nil {
		return rej("scope-document-lock", e)
	}
	defer l.Close()
	raw, e := l.ReadAuthority("scope.v2")
	if e != nil {
		return rej("read-enrolled-scope", e)
	}
	s, e := readScopeV2(raw, key)
	if e != nil {
		return rej("incompatible-or-unverified-scope", e)
	}
	if filepath.Base(path) != "mcp.json" || (wantKind >= 0 && s.kind != wantKind) || s.quarantine != 0 || scopeVolatile.Denied(s.key, s.inc) {
		return rej("unknown-scope", errAuthorityUnknown)
	}
	f, e := safefs.PinCatalogDocument(path)
	if e != nil {
		return rej("pin-scope-document", e)
	}
	defer f.Close()
	old, present, e := f.Read(MaxConfigBytes)
	if e != nil {
		return rej("read-current-mcp", e)
	}
	actual := ""
	prev := chash([]byte("lc.catalog.config.v2\x00\x00"))
	oldEntries := map[string]Config{}
	if present {
		actual = configDigest(old)
		prev = chash(append([]byte("lc.catalog.config.v2\x00\x01"), old...))
	}
	if (s.prep == nil && prev != s.current) || (s.prep != nil && prev != s.prep.prev && prev != s.prep.target) {
		return rej("observed-scope-drift", fenceScope(lockedScope{l, s}))
	}
	if s.prep != nil {
		return rej("pending-scope", errAuthorityUnknown)
	}
	if present {
		oldEntries, e = parseConfigBytes(old)
		if e != nil {
			return rej("old-config", e)
		}
	}
	if actual != expected {
		return true, p, p.Conflict(ErrConfigConflict)
	}
	next, e := parseConfigBytes(target)
	if e != nil {
		return rej("target-mcp", e)
	}
	dest := chash(append([]byte("lc.catalog.config.v2\x00\x01"), target...))
	if e = s.prepare(prev, dest, oldEntries, next); e != nil {
		return rej("scope-prepare", e)
	}
	txn := s.prep.txn
	p.Transaction = s.inc + ":" + txn
	ls := lockedScope{l, s}
	if e = ls.persist(); e != nil {
		return rej("persist-intent", e)
	}
	if e = ctx.Err(); e != nil {
		return rej("canceled-prearmed", e)
	}
	if e = s.advance(txn, 1, 2); e != nil {
		return rej("tag-start", e)
	}
	if e = ls.persist(); e != nil {
		return rej("sync-start", e)
	}
	p, e = f.Publish(p, target)
	if e != nil {
		var pe *safefs.PublicationError
		var se error
		if errors.Is(e, safefs.ErrSaveUnpublished) && errors.As(e, &pe) && pe.Evidence.NoEffect && pe.Evidence.Transaction == p.Transaction {
			s.prep = nil
			s.state = 4
		} else {
			se = s.advance(txn, 2, 5)
		}
		if se == nil {
			se = ls.persist()
		}
		return true, p, safefs.WithPublicationDiagnostic(e, se)
	}
	if e = s.advance(txn, 2, 3); e == nil {
		e = ls.persist()
	}
	if e == nil {
		e = s.fold(txn)
	}
	if e == nil {
		e = ls.persist()
	}
	if e != nil {
		return true, p, p.FinalizationFailed(e)
	}
	return true, p, nil
}
