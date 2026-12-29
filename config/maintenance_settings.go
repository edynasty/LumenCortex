package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/configfile"
)

// Compaction is a soft maintenance policy. Disabling it never disables the
// physical context bound, the atomic group rules or the repair floor.
type Compaction struct {
	Enabled          *bool          `json:"enabled,omitempty"`
	ThresholdPercent int            `json:"thresholdPercent,omitempty"`
	ModelThresholds  map[string]int `json:"modelThresholds,omitempty"`
	KeepRecentTokens int            `json:"keepRecentTokens,omitempty"`
	defaultKeep      bool           // distinguish the effective default from an explicit 64000
	defaultMethods   bool
	MethodOrder      []string `json:"methodOrder,omitempty"`
	Model            string   `json:"model,omitempty"`
}

type ReasoningDisplay struct {
	Persist *bool `json:"persist,omitempty"`
}
type Storage struct {
	Mode string `json:"mode,omitempty"`
	Dir  string `json:"dir,omitempty"`
}
type Title struct {
	Enabled *bool  `json:"enabled,omitempty"`
	Model   string `json:"model,omitempty"`
	Icons   string `json:"icons,omitempty"`
}

// ConfiguredKeep reports a retention target selected by the user, not the resolved default.
func (c Compaction) ConfiguredKeep() (int, bool) {
	return c.KeepRecentTokens, c.KeepRecentTokens != 0 && !c.defaultKeep
}

// ForPromptCache avoids rewriting cached receipts in automatic projections.
// A configured strategy order (including an explicit shake) always wins.
func (c Compaction) ForPromptCache(pkg, ttl string) Compaction {
	// Native Responses sends a cache key even when retention is implicit.
	cached := ttl != "off" && (ttl != "" || pkg == PackageOpenAIResponses)
	if c.defaultMethods && cached && len(c.MethodOrder) > 0 && c.MethodOrder[0] == "shake" {
		c.MethodOrder = c.MethodOrder[1:]
	}
	return c
}

// Threshold applies exact model overrides before provider-wide defaults.
func (c Compaction) Threshold(ref ModelRef) int {
	if n := c.ModelThresholds[string(ref)]; n != 0 {
		return n
	}
	if n := c.ModelThresholds[ref.Provider()+"/*"]; n != 0 {
		return n
	}
	return c.ThresholdPercent
}
func (c Compaction) clone() Compaction {
	c.Enabled = cloneFlag(c.Enabled)
	c.ModelThresholds = maps.Clone(c.ModelThresholds)
	c.MethodOrder = slices.Clone(c.MethodOrder)
	return c
}
func (c *Compaction) overlay(x *Compaction) {
	if x == nil {
		return
	}
	if x.Enabled != nil {
		c.Enabled = cloneFlag(x.Enabled)
	}
	if x.ThresholdPercent != 0 {
		c.ThresholdPercent = x.ThresholdPercent
	}
	if len(x.ModelThresholds) > 0 {
		if c.ModelThresholds == nil {
			c.ModelThresholds = maps.Clone(x.ModelThresholds)
		} else {
			maps.Copy(c.ModelThresholds, x.ModelThresholds)
		}
	}
	if x.KeepRecentTokens != 0 {
		c.KeepRecentTokens = x.KeepRecentTokens
		c.defaultKeep = false
	}
	if len(x.MethodOrder) > 0 {
		c.MethodOrder = slices.Clone(x.MethodOrder)
		c.defaultMethods = false
	}
	if x.Model != "" {
		c.Model = x.Model
	}
}
func (t *Title) overlay(x *Title) {
	if x == nil {
		return
	}
	if x.Enabled != nil {
		t.Enabled = cloneFlag(x.Enabled)
	}
	if x.Model != "" {
		t.Model = x.Model
	}
	if x.Icons != "" {
		t.Icons = x.Icons
	}
}

// StorageDir resolves a global storage.dir setting, preserving the empty default.
func StorageDir(dir string) (string, error) {
	if dir == "" {
		return "", nil
	}
	if suffix, ok := strings.CutPrefix(dir, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return "", invalid("storage.dir: no absolute home directory")
		}
		dir = filepath.Join(home, suffix)
	}
	if !filepath.IsAbs(dir) || strings.ContainsAny(dir, "\x00\r\n") {
		return "", invalid("storage.dir must be absolute or start with ~/")
	}
	return filepath.Clean(dir), nil
}

func (c *Config) storageSettings() (Storage, error) {
	var out Storage
	if g := c.global.File.Storage; g != nil {
		out = *g
		dir, err := StorageDir(g.Dir)
		if err != nil {
			return Storage{}, err
		}
		out.Dir = dir
		if dir != "" && out.Mode == "" {
			out.Mode = "central"
		}
	}
	if w := c.workspace.File.Storage; w != nil && c.eff.Trusted && w.Mode != "" {
		out.Mode = w.Mode
	}
	return out, nil
}

// ReadStorage selects a location before opening the database. Unlike Load,
// it needs neither the provider catalog nor a scan of agents or skills. Empty
// mode preserves automatic recognition of an existing legacy workspace DB.
// Dir always identifies the global central root, including when an old Core
// stored a tool policy there but the selected database is project-local.
func ReadStorage(workspace string) (Storage, error) {
	dir, err := GlobalDir()
	if err != nil {
		// A daemon without a home can still have XDG_STATE_HOME. It has
		// neither a global configuration layer nor any trusted projects.
		return Storage{}, nil
	}
	var c Config
	c.global, err = readStorageFile(dir)
	if err != nil {
		return Storage{}, err
	}
	if workspace != "" {
		root, err := canonical(workspace)
		if err != nil {
			return Storage{}, err
		}
		c.eff.Trusted = isTrusted(root, c.global.File.TrustedWorkspaces)
		if c.eff.Trusted {
			c.workspace, err = readStorageFile(root)
			if err != nil {
				return Storage{}, err
			}
		}
	}
	return c.storageSettings()
}

// Keep opening existing sessions possible if unrelated agent/provider settings
// fail validation. Never guess a location on malformed trust or storage input.
func readStorageFile(dir string) (Document, error) {
	path, err := configfile.Select(filepath.Join(dir, FileName))
	if err != nil {
		return Document{}, err
	}
	raw, err := readBounded(path)
	if errors.Is(err, os.ErrNotExist) {
		return Document{Path: path}, nil
	}
	if err != nil {
		return Document{}, err
	}
	raw, err = configfile.JSON(path, raw)
	if err != nil {
		return Document{}, invalid("%s: cannot resolve state location", path)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), &fields); err != nil || fields == nil {
		return Document{}, invalid("%s: cannot resolve state location", path)
	}
	for k := range fields {
		if k != "storage" && k != "trustedWorkspaces" {
			delete(fields, k)
		}
	}
	if len(fields) == 0 {
		return Document{Path: path}, nil
	}
	projected, err := json.Marshal(fields)
	if err != nil {
		return Document{}, err
	}
	f, err := parse(projected, configfile.IsYAML(path))
	if err != nil {
		return Document{}, err
	}
	return Document{Path: path, File: f}, nil
}

func (c *Config) mergeMaintenance(drop func(string, string)) error {
	e := &c.eff
	g, w := c.global.File, c.workspace.File
	enabled, persist, titles := true, true, true
	e.Compaction = Compaction{Enabled: &enabled, ThresholdPercent: 85, KeepRecentTokens: 64000, defaultKeep: true,
		MethodOrder: []string{"shake", "remote", "summary", "trim"}, defaultMethods: true, Model: "@smol"}
	e.Reasoning = ReasoningDisplay{Persist: &persist}
	e.Title = Title{Enabled: &titles, Model: "@smol", Icons: "none"}
	e.Compaction.overlay(g.Compaction)
	e.Title.overlay(g.Title)
	if g.Reasoning != nil && g.Reasoning.Persist != nil {
		e.Reasoning.Persist = cloneFlag(g.Reasoning.Persist)
	}
	if e.Trusted {
		e.Compaction.overlay(w.Compaction)
		e.Title.overlay(w.Title)
		if w.Reasoning != nil && w.Reasoning.Persist != nil {
			e.Reasoning.Persist = cloneFlag(w.Reasoning.Persist)
		}
	} else {
		if w.Compaction != nil {
			drop("compaction", "context maintenance policy")
		}
		if w.Title != nil {
			drop("title", "automatic titles")
		}
		if w.Reasoning != nil {
			drop("reasoning", "reasoning display policy")
		}
		if w.Storage != nil && w.Storage.Mode != "" {
			drop("storage.mode", "state storage mode")
		}
	}
	if w.Storage != nil && w.Storage.Dir != "" {
		e.Warnings = append(e.Warnings, Warning{Code: WarnGlobalOnly, Path: c.workspace.Path, Key: "storage.dir", Message: "ignored storage.dir: only the global file may select the state root"})
	}
	st, err := c.storageSettings()
	if err != nil {
		return err
	}
	if st.Mode == "" {
		st.Mode = "central"
	}
	if st.Mode == "workspace" {
		st.Dir = ""
	}
	e.Storage = st
	if _, err = e.AuxiliaryModel(e.Compaction.Model); err != nil {
		return invalid("compaction.model: %v", err)
	}
	if _, err = e.AuxiliaryModel(e.Title.Model); err != nil {
		return invalid("title.model: %v", err)
	}
	return nil
}
