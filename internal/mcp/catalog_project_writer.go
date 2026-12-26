package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/configfile"
	"github.com/edynasty/LumenCortex/internal/safefs"
)

// A fixed project document can never become a global edit, even when it is
// not enrolled. Only the workspace spelling may be an alias; never follow a
// .lumencortex directory or the document leaf through a symlink.
func pinProjectScope(path string) (*safefs.PinnedCatalogDocument, string, error) {
	root := projectRoot(path)
	ws, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, "", err
	}
	parent := ws
	if filepath.Dir(path) != root {
		r, err := safefs.Open(ws)
		if err != nil {
			return nil, "", err
		}
		defer r.Close()
		if err = r.MkdirAll(".lumencortex"); err != nil {
			return nil, "", err
		}
		parent = filepath.Join(ws, ".lumencortex")
	}
	fixed := filepath.Join(parent, filepath.Base(path))
	pin, err := safefs.PinCatalogDocument(fixed)
	if err != nil {
		return nil, "", err
	}
	gd, err := config.GlobalDir()
	if err != nil {
		pin.Close()
		return nil, "", err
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

// CAS replacement and legacy registry deltas share one physical target and
// one advisory lock, held across read, comment merge and atomic publication.
type scopeWriter struct {
	path   string
	pin    *safefs.PinnedCatalogDocument
	unlock func()
}

func openScopeWriter(path string, project bool) (*scopeWriter, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	w := new(scopeWriter)
	if project && scopeDocumentName(abs) && (runtime.GOOS == "darwin" || runtime.GOOS == "linux") {
		w.pin, w.path, err = pinProjectScope(abs)
	} else {
		w.path, err = scopeWriteTarget(abs)
	}
	if err != nil {
		return nil, err
	}
	w.unlock, err = lockMCPConfigFile(w.path)
	if err != nil {
		if w.pin != nil {
			w.pin.Close()
		}
		return nil, err
	}
	if err := checkScopeSelection(abs, project); err != nil {
		w.close()
		return nil, err
	}
	return w, nil
}

func (w *scopeWriter) close() {
	w.unlock()
	if w.pin != nil {
		w.pin.Close()
	}
}

func scopeSnapshot(path string, pin *safefs.PinnedCatalogDocument) (map[string]Config, string, error) {
	raw, digest, err := scopeBytes(path, pin)
	if err != nil {
		return nil, "", err
	}
	if digest == "" {
		return map[string]Config{}, "", nil
	}
	configs, err := ParseConfigDocument(path, raw)
	if err != nil {
		return nil, "", err
	}
	return configs, digest, nil
}

func (w *scopeWriter) publish(servers map[string]Config, expected string) (string, error) {
	p := safefs.NewPublication(w.path, expected, "")
	for _, c := range servers {
		if err := validateFileCredentials(c); err != nil {
			return "", p.Rejected("credentials", err)
		}
	}
	var data []byte
	var err error
	if configfile.IsYAML(w.path) {
		data, err = json.Marshal(ConfigFile{Servers: servers})
	} else {
		data, err = json.MarshalIndent(ConfigFile{Servers: servers}, "", "  ")
		data = append(data, '\n')
	}
	if err != nil {
		return "", p.Rejected("marshal", err)
	}
	kind := -1
	if w.pin != nil {
		kind = 1
	}
	if used, q, err := writeEnrolledScopeKind(context.Background(), w.path, data, expected, kind); used {
		if err != nil {
			return "", err
		}
		return q.Target, nil
	}
	previous, actual, err := scopeBytes(w.path, w.pin)
	if err != nil {
		return "", p.Rejected("read-current-mcp", err)
	}
	if actual != expected {
		return "", p.Conflict(ErrConfigConflict)
	}
	if w.pin != nil && actual != "" {
		if _, err := ParseConfigDocument(w.path, previous); err != nil {
			return "", p.Rejected("physical-project", err)
		}
	}
	raw, err := encodeScope(w.path, previous, data)
	if err != nil {
		return "", p.Rejected("encode-mcp", err)
	}
	p.Target = configDigest(raw)
	if w.pin != nil {
		p, err = w.pin.Publish(p, raw)
	} else {
		p, err = safefs.PublishDocument(p, raw)
	}
	if err != nil {
		return "", err
	}
	return p.Target, nil
}

func mutateScoped(scope, path string, f func(map[string]Config) error) (map[string]Config, error) {
	w, err := openScopeWriter(path, scope != ScopeGlobal)
	if err != nil {
		return nil, err
	}
	defer w.close()
	m, d, err := scopeSnapshot(w.path, w.pin)
	if err != nil {
		return nil, err
	}
	if err := f(m); err != nil {
		return nil, err
	}
	if _, err := w.publish(m, d); err != nil {
		return nil, err
	}
	return m, nil
}
