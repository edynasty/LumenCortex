package skills

import (
	"context"
	"fmt"
	"strings"

	"github.com/edynasty/LumenCortex/internal/bot"
)

const ScopeBot = "bot"

// BotPrompt captures the only skill documents a Home Turn can read. Unlike
// ordinary registry roots, shared installations, linked directories, mutable
// state files and supplemental resources are not sources of Bot instructions.
func BotPrompt(ctx context.Context, home *bot.Home) (PromptResult, error) {
	var result PromptResult
	var catalog strings.Builder
	const preamble = "Private skills: use read_skill(id) for matching instructions. Only SKILL.md is available. Browse omitted skills with query or offset.\n"
	err := home.WalkSkills(ctx, func(snapshot bot.SkillSnapshot) error {
		name, desc := boundedMetadata(snapshot.Name, snapshot.Description)
		s := Skill{ID: snapshot.ID, Name: name, Description: desc, Source: ScopeBot, Scope: ScopeBot, Enabled: true, ReadOnly: true, Bytes: int64(len(snapshot.Content))}
		if len(result.Included) == len(result.Eligible) {
			line := compactCatalogLine(s)
			if len(preamble)+catalog.Len()+len(line)+128 <= MaxCompactCatalogBytes {
				catalog.WriteString(line)
				result.Included = append(result.Included, s)
			}
		}
		result.Eligible = append(result.Eligible, SnapshottedSkill{Skill: s, Content: snapshot.Content})
		return nil
	})
	if err != nil {
		return PromptResult{}, err
	}
	if len(result.Eligible) != 0 {
		if n := len(result.Eligible) - len(result.Included); n > 0 {
			fmt.Fprintf(&catalog, catalogFooter, n, len(result.Included))
		}
		result.Text = preamble + catalog.String()
	}
	return result, nil
}
