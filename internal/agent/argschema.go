package agent

import "github.com/edynasty/LumenCortex/protocol"

// toolSpecOf returns the spec named name.
func toolSpecOf(specs []protocol.ToolSpec, name string) (protocol.ToolSpec, bool) {
	for _, spec := range specs {
		if spec.Name == name {
			return spec, true
		}
	}
	return protocol.ToolSpec{}, false
}
