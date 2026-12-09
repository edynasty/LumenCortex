package main

import (
	"context"
	"errors"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// No native consent broker is available in this build. A flag, UID, terminal,
// environment, CGO availability or generic shell is not a mutation capability.
func runCatalogMaintenance(ctx context.Context, args []string) error {
	if len(args) == 2 && args[0] == "repair" && args[1] == "--confirm" {
		return errors.New("mutating catalog repair disabled: no verified native owner-consent broker")
	}
	if len(args) != 1 || (args[0] != "inspect" && args[0] != "repair") {
		return errors.New("usage: lcx-go mcp catalog inspect | repair [--confirm]")
	}
	view, e := lcx.InspectCurrentMCPCatalogAuthority(ctx)
	if e != nil {
		return e
	}
	return printJSON(view)
}
