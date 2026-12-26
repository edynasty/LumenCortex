// Package configfile handles the on-disk formats shared by Core and MCP.
// The callers own schema validation, bounded reads and publication.
package configfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// IsYAML reports whether the selected file uses YAML syntax.
func IsYAML(path string) bool {
	ext := filepath.Ext(path)
	return ext == ".yaml" || ext == ".yml"
}

// Select resolves a config basename without opening or following the entries.
// An absent document retains the caller's requested format for creation.
func Select(path string) (string, error) {
	ext := filepath.Ext(path)
	if ext != ".json" && !IsYAML(path) {
		return path, nil
	}
	stem := strings.TrimSuffix(path, ext)
	var selected string
	for _, suffix := range []string{".yaml", ".yml", ".json"} {
		if selected != "" && suffix == ".yml" {
			continue
		}
		candidate := stem + suffix
		if _, err := os.Lstat(candidate); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return "", err
		}
		if selected != "" {
			return "", fmt.Errorf("ambiguous configuration: found both %s and %s; keep only one format (YAML or JSON)", selected, candidate)
		}
		selected = candidate
	}
	if selected == "" {
		return path, nil
	}
	return selected, nil
}
