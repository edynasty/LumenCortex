package main

import "github.com/edynasty/LumenCortex/hostapi"

func (a *App) GetSessionContextWindow(id string) (hostapi.ContextWindowView, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.GetSessionContextWindow(ctx, id)
}

func (a *App) GetVerification(id string) (hostapi.VerificationView, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.GetVerification(ctx, id)
}
