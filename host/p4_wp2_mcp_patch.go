package host

import (
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/mcp"
)

var (
	p4MCPServerID  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	p4MCPHeaderKey = regexp.MustCompile(`^[!#$%&'*+.^_\x60|~A-Za-z0-9-]+$`)
	p4MCPEnvKey    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// ValidP4MCPServerID reports whether id is a syntactically valid MCP server identifier.
func ValidP4MCPServerID(id string) bool {
	return p4MCPServerID.MatchString(id)
}

// patchP4MCPSecrets merges header or environment secret operations into values.
// Values are references only: config.{EnvName,SecretName} spellings, never plaintext.
func patchP4MCPSecrets(values *map[string]string, changes map[string]hostapi.MCPConfigSecretPatch, headers bool) error {
	if len(changes) == 0 {
		return nil
	}
	// HTTP field names are case-insensitive. Resolve to the spelling on disk
	// and reject ambiguous edits rather than letting map iteration decide.
	var keys map[string]string
	if headers {
		keys = make(map[string]string, len(*values))
		for key := range *values {
			keys[strings.ToLower(key)] = key
		}
	}
	seen := make(map[string]bool, len(changes))
	for key, op := range changes {
		if headers {
			if !p4MCPHeaderKey.MatchString(key) {
				return p3Invalid()
			}
			folded := strings.ToLower(key)
			if seen[folded] {
				return p3Invalid()
			}
			seen[folded] = true
			if existing, ok := keys[folded]; ok {
				key = existing
			}
		} else if !p4MCPEnvKey.MatchString(key) {
			return p3Invalid()
		}
		switch {
		case op.PreserveExisting && !op.Remove && op.Value == "":
			if _, ok := (*values)[key]; !ok {
				return p3Invalid()
			}
		case op.Remove && !op.PreserveExisting && op.Value == "":
			delete(*values, key)
		case !op.PreserveExisting && !op.Remove:
			_, env := config.EnvName(op.Value)
			_, secret := config.SecretName(op.Value)
			if !env && !secret {
				return p3Invalid()
			}
			if *values == nil {
				*values = make(map[string]string)
			}
			(*values)[key] = op.Value
		default:
			return p3Invalid()
		}
	}
	return nil
}

// ValidP4MCPConfig checks a complete stored or merged MCP record.
func ValidP4MCPConfig(c mcp.Config) bool {
	if !p4MCPServerID.MatchString(c.ID) || c.Workspace != "" || c.Scope != "" || c.BlockedByTrust ||
		(c.ProtocolMode != mcp.ModeLegacy && c.ProtocolMode != mcp.ModeModern) ||
		c.CallTimeoutSeconds > int(mcp.MaxCallTimeout/time.Second) || c.IdleTimeoutSeconds > int(mcp.MaxIdleTimeout/time.Second) ||
		mcp.ValidateConfig(c) != nil {
		return false
	}
	// These labels are exposed verbatim. Never turn a path, reference or
	// malformed label into a different (potentially valid) tool name.
	label := func(s string) bool {
		return !strings.ContainsAny(s, `/\`) && !strings.Contains(s, "{env:") && !strings.Contains(s, "{secret:") &&
			s != "[redacted]" && strings.IndexFunc(s, unicode.IsControl) < 0
	}
	if !label(c.Name) || c.Command == "[redacted]" || c.URL == "[redacted]" || c.Template == "[redacted]" {
		return false
	}
	for _, arg := range c.Args {
		if arg == "[redacted]" {
			return false
		}
	}
	headers := make(map[string]bool, len(c.Headers))
	for key, value := range c.Headers {
		folded := strings.ToLower(key)
		if !p4MCPHeaderKey.MatchString(key) || headers[folded] || value == "[redacted]" {
			return false
		}
		headers[folded] = true
	}
	for key, value := range c.Env {
		if !p4MCPEnvKey.MatchString(key) || value == "[redacted]" {
			return false
		}
	}
	for name := range c.Tools {
		if !label(name) {
			return false
		}
	}
	for _, name := range c.Include {
		if !label(name) {
			return false
		}
	}
	if s := c.Session; s != nil {
		return label(s.Argument) && label(s.StartTool) && label(s.SessionIDField) && label(s.StopTool) && label(s.StopArgument)
	}
	return true
}

// ApplyP4MCPRecordPatch merges into a private record and validates the result.
func ApplyP4MCPRecordPatch(c *mcp.Config, p *hostapi.MCPConfigRecordPatch) error {
	c.ID = p.ServerID
	if p.Name != nil {
		c.Name = strings.TrimSpace(*p.Name)
	}
	if p.Transport != nil {
		c.Transport = mcp.Transport(*p.Transport)
	}
	if p.Command != nil {
		c.Command = strings.TrimSpace(*p.Command)
	}
	if p.Args != nil {
		c.Args = *p.Args
	}
	if p.URL != nil {
		c.URL = strings.TrimSpace(*p.URL)
	}
	if err := patchP4MCPSecrets(&c.Headers, p.Headers, true); err != nil {
		return err
	}
	if err := patchP4MCPSecrets(&c.Env, p.Env, false); err != nil {
		return err
	}
	if p.ProtocolMode != nil {
		c.ProtocolMode = mcp.ProtocolMode(*p.ProtocolMode)
	}
	if c.ProtocolMode == "" {
		c.ProtocolMode = mcp.ModeLegacy
	}
	if p.Disabled != nil {
		c.Disabled = *p.Disabled
	}
	if p.HostOnly != nil {
		c.HostOnly = *p.HostOnly
	}
	if p.Tools != nil {
		c.Tools = make(map[string]mcp.ToolConfig, len(*p.Tools))
		for name, tool := range *p.Tools {
			c.Tools[name] = mcp.ToolConfig(tool)
		}
	}
	if p.Include != nil {
		c.Include = *p.Include
	}
	if p.CallTimeoutSeconds != nil {
		c.CallTimeoutSeconds = *p.CallTimeoutSeconds
	}
	if p.IdleTimeoutSeconds != nil {
		c.IdleTimeoutSeconds = *p.IdleTimeoutSeconds
	}
	if p.MaxConcurrentCalls != nil {
		c.MaxConcurrentCalls = *p.MaxConcurrentCalls
	}
	if p.MaxResultBytes != nil {
		c.MaxResultBytes = *p.MaxResultBytes
	}
	if p.RemoveSession {
		if p.Session != nil {
			return p3Invalid()
		}
		c.Session = nil
	} else if p.Session != nil {
		c.Session = (*mcp.SessionBinding)(p.Session)
	}
	if p.Template != nil {
		c.Template = *p.Template
	}
	if !ValidP4MCPConfig(*c) {
		return p3Invalid()
	}
	return nil
}

// validP4MCPRecordPatch validates only what the patch determines. Absent endpoints and preserves
// can be supplied by the old record; the real merge still runs after CAS.
func validP4MCPRecordPatch(p *hostapi.MCPConfigRecordPatch) bool {
	if !p4MCPServerID.MatchString(p.ServerID) {
		return false
	}
	var c mcp.Config
	// Find a possible transport for partial updates. An explicit empty
	// command can clear a previous stdio endpoint when switching to HTTP.
	if p.Transport == nil && ((p.URL != nil && strings.TrimSpace(*p.URL) != "") || (p.Command != nil && strings.TrimSpace(*p.Command) == "")) {
		c.Transport = mcp.TransportHTTP
	}
	if p.Transport != nil {
		c.Transport = mcp.Transport(*p.Transport)
	}
	if c.Transport == mcp.TransportHTTP || c.Transport == "http" || c.Transport == mcp.TransportSSE {
		if p.URL == nil {
			// Preflight has no disk record. Model a valid inherited endpoint;
			// the real URL is checked on the merged record after CAS.
			c.URL = "https://inherited.invalid/mcp"
		}
	} else if p.Command == nil {
		c.Command = "inherited"
	}
	// A preserve is valid on the wire regardless of whether its key exists on disk.
	preserved := func(changes map[string]hostapi.MCPConfigSecretPatch) map[string]string {
		var seeded map[string]string
		for key, op := range changes {
			if op.PreserveExisting {
				if seeded == nil {
					seeded = make(map[string]string)
				}
				seeded[key] = ""
			}
		}
		return seeded
	}
	c.Headers = preserved(p.Headers)
	c.Env = preserved(p.Env)
	return ApplyP4MCPRecordPatch(&c, p) == nil
}
