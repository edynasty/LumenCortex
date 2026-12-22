package main

import (
	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	"github.com/edynasty/LumenCortex/hostapi"
)

func (a *App) PluginDeclarativeCatalog() (hostapi.PluginsDeclarativeCatalogView, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.PluginDeclarativeCatalog(ctx)
}

func (a *App) PluginDeclarativeData(target backend.PluginContributionTarget, cursor string) (hostapi.PluginsDeclarativeDataView, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.PluginDeclarativeData(ctx, target, cursor)
}

func (a *App) PluginDeclarativeAction(target backend.PluginContributionTarget, params map[string]string) (hostapi.PluginsDeclarativeActionResult, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.PluginDeclarativeAction(ctx, target, params)
}
