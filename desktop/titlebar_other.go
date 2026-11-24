//go:build !darwin

package main

// Other platforms draw their own title bar; there is no native toolbar style to apply.
func ensureCompactTitlebar() {}

func compactTitlebarState() int { return 0 }
