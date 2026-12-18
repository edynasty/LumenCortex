package runtime

import "github.com/edynasty/LumenCortex/internal/skills"

func (e *Engine) InspectSkillsWP8(scope string) (skills.WP8Catalog, error) {
	if e.skillRegistry == nil {
		return skills.WP8Catalog{}, skills.ErrWP8CatalogUnavailable
	}
	return e.skillRegistry.InspectWP8(scope)
}
