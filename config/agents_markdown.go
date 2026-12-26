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

// WarnIncompatibleAgent identifies a skipped Markdown file in a shared root.
const WarnIncompatibleAgent = "incompatible_agent"

const sharedAgentRoot = ".agents/agents"

// Visit roots in descending priority. An ID (including a disabled definition)
// shadows the entire lower-priority file, not just its nonempty fields.
func (c *Config) markdownAgents() (map[string]agentDefinition, error) {
	defs := make(map[string]agentDefinition)
	var roots []struct{ base, dir, source string }
	add := func(base, dir, source string) {
		roots = append(roots, struct{ base, dir, source string }{base, dir, source})
	}
	if c.eff.Trusted && c.eff.Workspace != "" {
		add(c.eff.Workspace, ".lumencortex/agents", "workspace")
		add(c.eff.Workspace, sharedAgentRoot, "workspace")
	}
	if c.eff.GlobalDir != "" {
		add(c.eff.GlobalDir, "agents", "global")
		if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
			add(home, sharedAgentRoot, "global")
		}
	}
	for _, r := range roots {
		if err := c.scanAgentRoot(r.base, r.dir, r.source, defs); err != nil {
			return nil, err
		}
	}
	return defs, nil
}

func (c *Config) scanAgentRoot(base, dir, source string, defs map[string]agentDefinition) error {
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
		path := filepath.Join(dir, entry.Name())
		a, err := readMarkdownAgent(root, path, id)
		if dir == sharedAgentRoot {
			// Other tools also put Markdown here. A syntactically valid
			// foreign model reference may still not exist in our catalog.
			if err == nil {
				err = c.validateSharedRoute(id, source, a)
			}
			if err != nil {
				full := filepath.Join(base, path)
				c.eff.Warnings = append(c.eff.Warnings, Warning{Code: WarnIncompatibleAgent, Path: full, Key: "agents." + id,
					Message: fmt.Sprintf("skipped incompatible agent file %s in shared directory", full)})
				continue
			}
		}
		if err != nil {
			return fmt.Errorf("agent %s: %w", filepath.Join(base, path), err)
		}
		if len(defs) >= MaxCustomAgents+len(builtinAgents) {
			return invalid("agents: at most %d custom agents across all layers", MaxCustomAgents)
		}
		defs[id] = agentDefinition{Agent: a, custom: !IsBuiltinAgent(id), markdown: true, source: source}
	}
	return nil
}

func (c *Config) validateSharedRoute(id, source string, a Agent) error {
	// Untrusted roles must not suppress or activate a shared definition.
	roles := c.eff.auxiliaryRoles
	if roles == nil {
		roles = c.eff.Roles
	}
	err := c.validateAgentChoice(id, a, roles)
	if err == nil {
		// Bad overrides on otherwise valid files remain local configuration
		// errors, reported when binding the merged catalog.
		return nil
	}
	// Trusted routing overrides can adapt a foreign model to our catalog.
	g, global := c.global.File.Agents[id]
	w, workspace := c.workspace.File.Agents[id]
	if !global && !(c.eff.Trusted && workspace) {
		return err
	}
	if source == "workspace" {
		a.globalDefaults(g)
	} else {
		a.override(g)
	}
	if c.eff.Trusted {
		a.override(w)
	}
	return c.validateAgentChoice(id, a, roles)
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
	agents := map[string]Agent{id: a}
	if err := validateRoles(File{Agents: agents}); err != nil {
		return Agent{}, err
	}
	if err := validateAgentDefinitions(agents, true); err != nil {
		return Agent{}, err
	}
	return a, nil
}
