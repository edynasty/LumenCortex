//go:build !uiprobe

package main

import "context"

// probeBuild is false in every build without the uiprobe tag; --version reports it only when true.
const probeBuild = false

// startUIProbe is a no-op outside probe builds: the default binary has no probe code at all.
func (a *App) startUIProbe(context.Context) {}
