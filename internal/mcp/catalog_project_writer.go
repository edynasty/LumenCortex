package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"os"
	"path/filepath"
	"runtime"
)

func typedProjectScope(path string) bool {
	return (runtime.GOOS == "darwin" || runtime.GOOS == "linux") && filepath.Base(filepath.Dir(path)) == ".lumencortex" && filepath.Base(path) == config.MCPFileName
}

// The caller already owns a specific workspace. Its fixed project document
// can never become a Global document edit, even when it is not yet enrolled.
func pinProjectScope(path string) (*safefs.PinnedCatalogDocument, string, error) {
	if !typedProjectScope(path) {
		return nil, "", errAuthorityUnknown
	}
	ws, e := filepath.EvalSymlinks(filepath.Dir(filepath.Dir(path)))
	if e != nil {
		return nil, "", e
	}
	ws, e = filepath.Abs(ws)
	if e != nil {
		return nil, "", e
	}
	root, e := safefs.Open(ws)
	if e != nil {
		return nil, "", e
	}
	defer root.Close()
	if e = root.MkdirAll(".lumencortex"); e != nil {
		return nil, "", e
	}
	fixed := filepath.Join(ws, ".lumencortex", config.MCPFileName)
	pin, e := safefs.PinCatalogDocument(fixed)
	if e != nil {
		return nil, "", e
	}
	gd, e := config.GlobalDir()
	if e != nil {
		pin.Close()
		return nil, "", e
	}
	if gp, er := filepath.EvalSymlinks(gd); er == nil {
		g, er := safefs.PhysicalCatalogDirectory(gp)
		if er != nil || g == pin.ParentID() {
			pin.Close()
			if er != nil {
				return nil, "", er
			}
			return nil, "", errAuthorityUnknown
		}
	} else if !os.IsNotExist(er) {
		pin.Close()
		return nil, "", er
	}
	return pin, fixed, nil
}
func fixedScopeSnapshot(pin *safefs.PinnedCatalogDocument) (map[string]Config, string, error) {
	b, there, e := pin.Read(MaxConfigBytes)
	if e != nil {
		return nil, "", e
	}
	if !there {
		return map[string]Config{}, "", nil
	}
	c, e := parseConfigBytes(b)
	return c, configDigest(b), e
}
func fixedProjectPublish(pin *safefs.PinnedCatalogDocument, fixed string, raw []byte, expected string) (string, error) {
	p := safefs.NewPublication(fixed, expected, configDigest(raw))
	_, actual, e := fixedScopeSnapshot(pin)
	if e != nil {
		return "", p.Rejected("physical-project", e)
	}
	if actual != expected {
		return "", p.Conflict(ErrConfigConflict)
	}
	if used, q, e := writeEnrolledScopeKind(context.Background(), fixed, raw, expected, 1); used {
		if e != nil {
			return "", e
		}
		return q.Target, nil
	}
	q, e := pin.Publish(p, raw)
	if e != nil {
		return "", e
	}
	return q.Target, nil
}
func projectCASBytes(path string, raw []byte, expected string) (string, error) {
	p := safefs.NewPublication(path, expected, configDigest(raw))
	pin, fixed, e := pinProjectScope(path)
	if e != nil {
		return "", p.Rejected("project-document", e)
	}
	defer pin.Close()
	unlock, e := lockMCPConfigFile(fixed)
	if e != nil {
		return "", p.Rejected("legacy-cooperative-lock", e)
	}
	defer unlock()
	return fixedProjectPublish(pin, fixed, raw, expected)
}
func mutateScoped(scope, path string, f func(map[string]Config) error) (map[string]Config, error) {
	if scope == ScopeGlobal || !typedProjectScope(path) {
		return mutateConfigFileLocked(path, f)
	}
	pin, fixed, e := pinProjectScope(path)
	if e != nil {
		return nil, e
	}
	defer pin.Close()
	u, e := lockMCPConfigFile(fixed)
	if e != nil {
		return nil, e
	}
	defer u()
	m, d, e := fixedScopeSnapshot(pin)
	if e != nil {
		return nil, e
	}
	if e = f(m); e != nil {
		return nil, e
	}
	clean := map[string]Config{}
	for id, c := range m {
		c.Scope, c.Workspace, c.BlockedByTrust = "", "", false
		clean[id] = c
	}
	raw, e := json.MarshalIndent(ConfigFile{Servers: clean}, "", "  ")
	if e != nil {
		return nil, e
	}
	raw = append(raw, '\n')
	if len(raw) > MaxConfigBytes {
		return nil, errors.New("mcp configuration exceeds runtime limit")
	}
	if _, e = fixedProjectPublish(pin, fixed, raw, d); e != nil {
		return nil, e
	}
	return m, nil
}
