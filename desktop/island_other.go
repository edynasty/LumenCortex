//go:build !darwin

package main

// openIslandPanel is nil where the top of the screen has no island.
var openIslandPanel func(report func(islandEvent)) islandPanel
