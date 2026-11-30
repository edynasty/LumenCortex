package config

import "slices"

// MinEffort intersects two optional concrete effort ceilings; omission imposes no limit.
// Callers validate policy inputs before intersection. Auto is a request, not a ceiling.
func MinEffort(a, b Effort) Effort {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	if slices.Index(effortLevels, b) < slices.Index(effortLevels, a) {
		return b
	}
	return a
}
