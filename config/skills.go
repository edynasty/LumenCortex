package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Skills adds read-only global directories and a deny list independent of the editable registry state.
type Skills struct {
	Roots    []string `json:"roots,omitempty"`
	Disabled []string `json:"disabled,omitempty"`
}

func (s Skills) clone() Skills {
	return Skills{Roots: slices.Clone(s.Roots), Disabled: slices.Clone(s.Disabled)}
}

func validateSkills(s *Skills) error {
	if s == nil {
		return nil
	}
	for i, path := range s.Roots {
		if (!filepath.IsAbs(path) && !strings.HasPrefix(path, "~/")) || strings.IndexByte(path, 0) >= 0 {
			return invalid("skills.roots[%d] must be absolute or start with ~/", i)
		}
	}
	for i, id := range s.Disabled {
		if id == "." || id == ".." || strings.TrimSpace(id) == "" || strings.ContainsAny(id, "/\\\x00") {
			return invalid("skills.disabled[%d] must be a skill ID", i)
		}
	}
	return nil
}

func (c *Config) mergeSkills() error {
	var s Skills
	if g := c.global.File.Skills; g != nil {
		s = g.clone()
		for i, path := range s.Roots {
			if rest, ok := strings.CutPrefix(path, "~/"); ok {
				home, err := os.UserHomeDir()
				if err != nil || !filepath.IsAbs(home) {
					return invalid("skills.roots[%d]: no absolute home directory", i)
				}
				path = filepath.Join(home, rest)
			}
			s.Roots[i] = filepath.Clean(path)
		}
	}
	if w := c.workspace.File.Skills; w != nil {
		if len(w.Roots) > 0 {
			c.eff.Warnings = append(c.eff.Warnings, Warning{Code: WarnGlobalOnly, Path: c.workspace.Path, Key: "skills.roots", Message: "ignored skills.roots: only the global configuration may add skill directories"})
		}
		s.Disabled = append(s.Disabled, w.Disabled...)
	}
	slices.Sort(s.Disabled)
	s.Disabled = slices.Compact(s.Disabled)
	c.eff.Skills = s
	return nil
}
