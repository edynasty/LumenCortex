package skills

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/safefs"
)

const ScopeBot = "bot"

// BotPrompt captures the only skill documents a Home Turn can read. Unlike
// ordinary registry roots, shared installations, linked directories, mutable
// state files and supplemental resources are not sources of Bot instructions.
func BotPrompt(ctx context.Context, dir string) (PromptResult, error) {
	root, err := safefs.Open(dir)
	if err != nil {
		return PromptResult{}, err
	}
	defer root.Close()
	entries, err := root.Entries(".", MaxSkills)
	if err != nil {
		return PromptResult{}, err
	}
	slices.SortFunc(entries, func(a, b safefs.Entry) int { return strings.Compare(a.Name, b.Name) })
	var result PromptResult
	var catalog strings.Builder
	const preamble = "Private skills: use read_skill(id) for matching instructions. Only SKILL.md is available. Browse omitted skills with query or offset.\n"
	remaining := int64(1 << 20)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return PromptResult{}, err
		}
		id := entry.Name
		if !entry.IsDir() || !skillIDPattern.MatchString(id) || strings.HasPrefix(id, ".") {
			continue
		}
		raw, err := root.ReadFile(id+"/SKILL.md", min(MaxSkillBytes, remaining))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return PromptResult{}, fmt.Errorf("read private skill %s: %w", id, err)
		}
		if !utf8.Valid(raw) {
			return PromptResult{}, fmt.Errorf("invalid private skill %s", id)
		}
		remaining -= int64(len(raw))
		text := string(raw)
		name, desc := parseMetadata(id, text)
		s := Skill{ID: id, Name: name, Description: desc, Source: ScopeBot, Scope: ScopeBot, Enabled: true, ReadOnly: true, Bytes: int64(len(raw))}
		if len(result.Included) == len(result.Eligible) {
			line := compactCatalogLine(s)
			if len(preamble)+catalog.Len()+len(line)+128 <= MaxCompactCatalogBytes {
				catalog.WriteString(line)
				result.Included = append(result.Included, s)
			}
		}
		result.Eligible = append(result.Eligible, SnapshottedSkill{Skill: s, Content: text})
	}
	if len(result.Eligible) != 0 {
		if n := len(result.Eligible) - len(result.Included); n > 0 {
			fmt.Fprintf(&catalog, catalogFooter, n, len(result.Included))
		}
		result.Text = preamble + catalog.String()
	}
	return result, nil
}
