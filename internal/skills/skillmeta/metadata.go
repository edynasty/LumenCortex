// Package skillmeta decodes SKILL.md frontmatter independently of the registry and Home.
package skillmeta

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// Decode reads name and description from the YAML frontmatter of a SKILL.md (quoted,
// folded and block scalars all work); without a description, the first prose line stands in.
func Decode(id, content string) (string, string) {
	name, description := id, ""
	normalized := strings.ReplaceAll(strings.TrimPrefix(content, "\ufeff"), "\r\n", "\n")
	body := normalized
	if strings.HasPrefix(normalized, "---\n") {
		rest := normalized[4:]
		end := strings.Index(rest, "\n---")
		if strings.HasPrefix(rest, "---") {
			end = -1
			body = rest[3:]
		}
		if end >= 0 {
			front := rest[:end]
			body = rest[end+4:]
			var meta struct {
				Name        any `yaml:"name"`
				Description any `yaml:"description"`
			}
			if yaml.Unmarshal([]byte(front), &meta) == nil {
				if v, ok := meta.Name.(string); ok && strings.TrimSpace(v) != "" {
					name = strings.TrimSpace(v)
				}
				if v, ok := meta.Description.(string); ok {
					description = strings.TrimSpace(v)
				}
			} else {
				name, description = lineMetadata(id, front)
			}
		}
	}
	if description == "" {
		for _, line := range strings.Split(body, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || line == "---" {
				continue
			}
			description = line
			break
		}
	}
	return name, description
}

// lineMetadata is the fallback for frontmatter YAML cannot parse: single-line key: value pairs.
func lineMetadata(id, front string) (string, string) {
	name, description := id, ""
	for _, line := range strings.Split(front, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.Trim(strings.TrimSpace(value), "`'\"")
		switch strings.TrimSpace(key) {
		case "name":
			if value != "" {
				name = value
			}
		case "description":
			description = value
		}
	}
	return name, description
}
