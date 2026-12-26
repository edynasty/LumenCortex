package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/configfile"
	"github.com/edynasty/LumenCortex/internal/safefs"
)

func scopeDocumentName(path string) bool {
	switch filepath.Base(path) {
	case config.MCPFileName, "mcp.yaml", "mcp.yml":
		return true
	}
	return false
}

// ProjectConfigPath selects one project layer. Retain the historical creation
// path when absent, so an older client and a new one share a single CAS file.
func ProjectConfigPath(workspace string) (string, error) {
	if strings.TrimSpace(workspace) == "" {
		return "", errors.New("mcp registry workspace is required")
	}
	root, err := filepath.Abs(workspace)
	if err != nil {
		return "", err
	}
	return projectDocument(root, filepath.Join(root, ".lumencortex", config.MCPFileName))
}

func projectDocument(root, requested string) (string, error) {
	legacy := filepath.Join(root, ".lumencortex")
	if !scopeDocumentName(requested) || (filepath.Dir(requested) != root && filepath.Dir(requested) != legacy) {
		return configfile.Select(requested)
	}
	var selected string
	for _, dir := range []string{root, legacy} {
		candidate, err := configfile.Select(filepath.Join(dir, config.MCPFileName))
		if err != nil {
			return "", err
		}
		st, err := os.Lstat(candidate)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !st.Mode().IsRegular() {
			return "", fmt.Errorf("project MCP configuration must be a regular file: %s", candidate)
		}
		if dir == legacy {
			parent, err := os.Lstat(legacy)
			if err != nil || !parent.IsDir() {
				return "", fmt.Errorf("project MCP configuration requires a physical directory: %s", legacy)
			}
		}
		if selected != "" {
			return "", fmt.Errorf("ambiguous project MCP configuration: found both %s and %s; keep only one", selected, candidate)
		}
		selected = candidate
	}
	if selected == "" {
		return requested, nil
	}
	return selected, nil
}

func projectRoot(path string) string {
	dir := filepath.Dir(path)
	if filepath.Base(dir) == ".lumencortex" {
		return filepath.Dir(dir)
	}
	return dir
}

// A registry or participant is already bound to a particular leaf. A format
// migration must not turn a subsequent edit into a second configuration file.
func checkScopeSelection(path string, project bool) error {
	if !scopeDocumentName(path) {
		return nil
	}
	var current string
	var err error
	if project {
		current, err = projectDocument(projectRoot(path), path)
	} else {
		current, err = configfile.Select(path)
	}
	if err != nil {
		return err
	}
	if current != path {
		return fmt.Errorf("%w: selected MCP file is now %s", ErrConfigConflict, current)
	}
	return nil
}

func checkLayerSeparation(global, project string) error {
	if global == "" || !scopeDocumentName(project) {
		return nil
	}
	if global == project {
		return errAuthorityUnknown
	}
	g, err := os.Stat(global)
	if err == nil {
		if p, err := os.Stat(project); err == nil && os.SameFile(g, p) {
			return errAuthorityUnknown
		}
	}
	return nil
}

// The validated map has expanded server IDs, protocol defaults and transport
// aliases. Keep the user's equivalent YAML spelling so a comment attached to
// e.g. "type: http" is not discarded as a deleted key during a sibling edit.
func preserveScopeSpelling(path string, previous, data []byte) ([]byte, error) {
	oldJSON, err := configfile.JSON(path, previous)
	if err != nil {
		return nil, err
	}
	type document struct {
		Servers map[string]map[string]json.RawMessage `json:"servers"`
	}
	var old, next document
	if json.Unmarshal(oldJSON, &old) != nil || json.Unmarshal(data, &next) != nil {
		return nil, errors.New("invalid MCP configuration document")
	}
	for id, fields := range next.Servers {
		prior := old.Servers[id]
		if prior == nil {
			continue
		}
		if prior["id"] == nil {
			delete(fields, "id")
		}
		if prior["protocolMode"] == nil && string(fields["protocolMode"]) == `"legacy"` {
			delete(fields, "protocolMode")
		}
		if prior["type"] != nil {
			switch string(fields["transport"]) {
			case `"streamable-http"`, `"http"`:
				fields["type"] = json.RawMessage(`"http"`)
			case `"sse"`:
				fields["type"] = json.RawMessage(`"sse"`)
			default:
				fields["type"] = json.RawMessage(`"stdio"`)
			}
			if prior["transport"] == nil {
				delete(fields, "transport")
			}
		}
	}
	return json.Marshal(next)
}

func encodeScope(path string, previous, jsonBytes []byte) ([]byte, error) {
	if previous != nil && configfile.IsYAML(path) {
		var err error
		jsonBytes, err = preserveScopeSpelling(path, previous, jsonBytes)
		if err != nil {
			return nil, err
		}
	}
	raw, err := configfile.Encode(path, previous, jsonBytes)
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxConfigBytes {
		return nil, errors.New("mcp configuration exceeds runtime limit")
	}
	return raw, nil
}

// Raw bytes, not normalized JSON, identify a document for CAS and catalog
// recovery. A missing leaf has no digest, including on its first publication.
func scopeBytes(path string, pin *safefs.PinnedCatalogDocument) ([]byte, string, error) {
	var raw []byte
	var present bool
	var err error
	if pin != nil {
		raw, present, err = pin.Read(MaxConfigBytes)
	} else {
		raw, present, err = boundedScopeBytes(path)
	}
	if err != nil || !present {
		return nil, "", err
	}
	return raw, configDigest(raw), nil
}
