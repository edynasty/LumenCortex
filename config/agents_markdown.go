package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/configfile"
)

// Visit roots in descending priority. An ID (including a disabled definition)
// shadows the entire lower-priority file, not just its nonempty fields.
func (c *Config) markdownAgents() (map[string]agentDefinition, map[string]string, error) {
	defs := make(map[string]agentDefinition)
	sources := make(map[string]string)
	var roots []struct{ base, dir, source string }
	add := func(base, dir, source string) {
		roots = append(roots, struct{ base, dir, source string }{base, dir, source})
	}
	if c.eff.Trusted && c.eff.Workspace != "" {
		add(c.eff.Workspace, ".lumencortex/agents", "workspace")
		add(c.eff.Workspace, ".agents/agents", "workspace")
	}
	if c.eff.GlobalDir != "" {
		add(c.eff.GlobalDir, "agents", "global")
		if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
			add(home, ".agents/agents", "global")
		}
	}
	for _, r := range roots {
		if err := scanAgentRoot(r.base, r.dir, r.source, defs, sources); err != nil {
			return nil, nil, err
		}
	}
	return defs, sources, nil
}

func scanAgentRoot(base, dir, source string, defs map[string]agentDefinition, sources map[string]string) error {
	// In particular, a project cannot symlink its agents directory to a
	// location outside the workspace and feed unrelated files to the model.
	root, err := os.OpenRoot(base)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("agents %s: %w", base, err)
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("agents %s: %w", filepath.Join(base, dir), err)
	}
	for _, entry := range entries {
		id, md := strings.CutSuffix(entry.Name(), ".md")
		if !md || !entry.Type().IsRegular() {
			continue
		}
		if _, shadowed := defs[id]; shadowed {
			continue
		}
		if len(defs) >= MaxCustomAgents+len(builtinAgents) {
			return invalid("agents: at most %d custom agents across all layers", MaxCustomAgents)
		}
		path := filepath.Join(dir, entry.Name())
		a, err := readMarkdownAgent(root, path, id)
		if err != nil {
			return fmt.Errorf("agent %s: %w", filepath.Join(base, path), err)
		}
		defs[id] = agentDefinition{Agent: a, custom: !IsBuiltinAgent(id), markdown: true}
		sources[id] = source
	}
	return nil
}

func readMarkdownAgent(root *os.Root, path, id string) (Agent, error) {
	file, err := root.Open(path)
	if err != nil {
		return Agent{}, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil {
		return Agent{}, err
	}
	if len(raw) > maxFileBytes || !utf8.Valid(raw) {
		return Agent{}, invalid("expected UTF-8 Markdown of at most %d bytes", maxFileBytes)
	}
	return parseMarkdownAgent(id, bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")))
}

func parseMarkdownAgent(id string, raw []byte) (Agent, error) {
	line, header, ok := bytes.Cut(raw, []byte("\n"))
	if !ok || !bytes.Equal(bytes.TrimSuffix(line, []byte("\r")), []byte("---")) {
		return Agent{}, invalid("expected YAML frontmatter starting with ---")
	}
	body := header
	for {
		line, rest, more := bytes.Cut(body, []byte("\n"))
		if bytes.Equal(bytes.TrimSuffix(line, []byte("\r")), []byte("---")) {
			header = header[:len(header)-len(body)]
			body = bytes.Trim(rest, "\r\n")
			break
		}
		if !more {
			return Agent{}, invalid("unterminated YAML frontmatter")
		}
		body = rest
	}
	data, err := configfile.JSON("frontmatter.yaml", header)
	if err != nil {
		return Agent{}, fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}
	v, err := decodeGeneric(data)
	if err != nil {
		return Agent{}, err
	}
	// Reuse the schema's ID, chain, enum and metadata rules. The three
	// JSON-only fields below are never legal in a Markdown header.
	for key := range v.(map[string]any) {
		switch key {
		case "name", "description", "use", "policy", "model", "effort", "serviceTier", "enabled":
		default:
			return Agent{}, invalid("agents.%s: unknown frontmatter field %q", id, key)
		}
	}
	if err := validateAgainst(map[string]any{"agents": map[string]any{id: v}}, false); err != nil {
		return Agent{}, err
	}
	var a Agent
	if err := json.Unmarshal(data, &a); err != nil {
		return Agent{}, decodeError(err)
	}
	a.Instructions = string(body)
	for _, b := range builtinAgents {
		if b.ID != id {
			continue
		}
		if (a.Use != "" && a.Use != b.Use) || (a.Policy != "" && a.Policy != b.Policy) {
			return Agent{}, invalid("agents.%s: built-in use and policy are fixed", id)
		}
		a.Use, a.Policy = b.Use, b.Policy
		if a.Description == "" {
			a.Description = b.Description
		}
		break
	}
	if a.Model == nil {
		a.Model = RoleChain{"@" + defaultAgentRole(id)}
	}
	agents := map[string]Agent{id: a}
	if err := validateRoles(File{Agents: agents}); err != nil {
		return Agent{}, err
	}
	if err := validateAgentDefinitions(agents, true); err != nil {
		return Agent{}, err
	}
	return a, nil
}
