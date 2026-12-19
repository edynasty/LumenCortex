package daemon

import (
	"strings"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/mcp"
)

type p4MCPRecordEdit struct {
	id    string
	patch *hostapi.MCPConfigRecordPatch // nil deletes only this layer's record
}

func invalidP4MCPConfig() error {
	// Runtime validation errors can include document paths and field values.
	return hostapi.NewError(hostapi.CodeInvalidArgument, "invalid MCP configuration")
}

func (e p4MCPRecordEdit) apply(path, kind, expected string) (map[string]mcp.Config, error) {
	if !host.ValidP4MCPServerID(e.id) {
		return nil, invalidP4MCPConfig()
	}
	servers, _, err := readP4MCPConfig(path, kind, &expected)
	if err != nil {
		return nil, err
	}
	if err := e.edit(servers); err != nil {
		return nil, err
	}
	// SaveConfigCAS trims these fields on every entry. Do not silently
	// normalize an unedited value from a hand-written document.
	for _, c := range servers {
		if c.Name != strings.TrimSpace(c.Name) || c.Command != strings.TrimSpace(c.Command) || c.URL != strings.TrimSpace(c.URL) {
			return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "MCP configuration requires normalization")
		}
	}
	return servers, nil
}

func (e p4MCPRecordEdit) edit(servers map[string]mcp.Config) error {
	c, exists := servers[e.id]
	p := e.patch
	if p == nil {
		if !exists {
			return hostapi.NewError(hostapi.CodeNotFound, "")
		}
		delete(servers, e.id)
		return nil
	}

	if err := host.ApplyP4MCPRecordPatch(&c, p); err != nil {
		return invalidP4MCPConfig()
	}
	servers[e.id] = c
	return nil
}
