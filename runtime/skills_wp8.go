package runtime

import "github.com/edynasty/LumenCortex/internal/skills"

func (e *Engine) InspectSkillsWP8(scope string) (skills.WP8Catalog, error) {
	r, err := e.currentSkillRegistry()
	if err != nil {
		return skills.WP8Catalog{}, skills.ErrWP8CatalogUnavailable
	}
	return r.InspectWP8(scope)
}
