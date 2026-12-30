package toolset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/skills"
	"github.com/edynasty/LumenCortex/protocol"
)

const (
	// MaxSkillCatalogPage bounds the number of skill entries returned in a single ListSkills page.
	MaxSkillCatalogPage = 50
	// MaxSkillCatalogResponseBytes bounds the marshaled JSON byte length of SkillCatalogPage (16 KiB).
	MaxSkillCatalogResponseBytes = 16 << 10
)

type skillResultLimitKey struct{}

// WithSkillResultLimit requests a bounded JSON view of a private skill or
// catalog. Other readers retain their normal full-resource-or-error contract.
func WithSkillResultLimit(ctx context.Context, maxBytes int) context.Context {
	return context.WithValue(ctx, skillResultLimitKey{}, max(0, min(maxBytes, MaxSkillCatalogResponseBytes)))
}

// SkillCatalogLimit lets the snapshot paginate before encoding the response.
func SkillCatalogLimit(ctx context.Context) int {
	if limit, ok := ctx.Value(skillResultLimitKey{}).(int); ok {
		return limit
	}
	return MaxSkillCatalogResponseBytes
}

// fitSkillResource keeps a UTF-8 prefix of the original snapshot, not a cut
// through serialized JSON. Both the encoded bytes and the step's token share
// must fit. Stop if even the metadata alone cannot be returned.
func fitSkillResource(file skills.Resource, limit, tokens int) (protocol.ToolResult, error) {
	for n := min(len(file.Content), limit); ; n = len(file.Content) / 2 {
		if n < len(file.Content) {
			for n > 0 && !utf8.RuneStart(file.Content[n]) {
				n--
			}
			file.Content, file.Truncated = file.Content[:n], true
		}
		body, err := jsonResult(file)
		if err != nil {
			return protocol.ToolResult{}, err
		}
		if len(body.Content) <= limit && fitsResult(body.Content, tokens) {
			return body, nil
		}
		if len(file.Content) == 0 {
			return protocol.ToolResult{}, errResultBudget
		}
	}
}

// SkillCatalogEntry is one skill summary returned by read_skill in catalog mode.
type SkillCatalogEntry struct {
	ID                   string `json:"id"`
	Name                 string `json:"name,omitempty"`
	Scope                string `json:"scope"`
	Description          string `json:"description"`
	DescriptionTruncated bool   `json:"descriptionTruncated,omitempty"`
}

// SkillCatalogPage is one bounded page of the run's immutable eligible skill snapshot.
type SkillCatalogPage struct {
	TotalEligible int                 `json:"totalEligible"`
	Matched       int                 `json:"matched"`
	Offset        int                 `json:"offset"`
	NextOffset    int                 `json:"nextOffset,omitempty"`
	HasMore       bool                `json:"hasMore"`
	Skills        []SkillCatalogEntry `json:"skills"`
}

// SkillReader loads the skills a run's catalog offers. The runtime builds it from the skills the
// run's system prompt snapshot captured, so read_skill reads only eligible skills and nothing a
// disabled, withheld or shadowed skill provides.
type SkillReader interface {
	ReadSkill(ctx context.Context, id, path string) (any, error)
}

// SkillCataloger extends SkillReader with paginated search over the run's eligible skill snapshot.
type SkillCataloger interface {
	SkillReader
	ListSkills(ctx context.Context, query string, offset int) (SkillCatalogPage, error)
}

func (s *Set) registerSkillTools() {
	if s.skills == nil {
		return
	}
	const description = "Call read_skill(id) for matches to the task domain and deliverable intent across languages before probing or writing. " +
		"The id alone loads SKILL.md; add path only for a needed file or directory relative to the skill."
	if _, ok := s.skills.(SkillCataloger); ok {
		s.add(protocol.ToolSpec{
			Name:        "read_skill",
			Description: description + " Only to find a missing match, omit id and use optional query and/or 0-based offset to browse eligible skills.",
			Permission:  "read",
			Parameters: obj(map[string]any{
				"id":     map[string]any{"type": "string", "description": "skill id to load; omit when browsing or searching the catalog"},
				"path":   map[string]any{"type": "string", "description": "optional file or directory inside the skill (only valid with id), e.g. references/api.md"},
				"query":  map[string]any{"type": "string", "description": "optional case-insensitive filter over skill id, name and description (catalog mode only; omit id)"},
				"offset": map[string]any{"type": "integer", "minimum": 0, "description": "0-based pagination offset for catalog mode (omit id)"},
			}),
		}, s.readSkill)
		return
	}
	s.add(protocol.ToolSpec{
		Name:        "read_skill",
		Description: description,
		Permission:  "read",
		Parameters: obj(map[string]any{
			"id":   map[string]any{"type": "string", "description": "the skill id from the catalog"},
			"path": map[string]any{"type": "string", "description": "optional file or directory inside the skill, e.g. references/api.md"},
		}, "id"),
	}, s.readSkill)
}

func (s *Set) readSkill(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	rawID, hasID := args["id"]
	rawPath, hasPath := args["path"]
	rawQuery, hasQuery := args["query"]
	rawOffset, hasOffset := args["offset"]

	if hasID && rawID != nil {
		id, ok := rawID.(string)
		if !ok {
			return protocol.ToolResult{}, errors.New("read_skill id must be a string")
		}
		if strings.TrimSpace(id) == "" {
			return protocol.ToolResult{}, errors.New("read_skill id must not be empty; omit id to list skills")
		}
		if (hasQuery && rawQuery != nil) || (hasOffset && rawOffset != nil) {
			return protocol.ToolResult{}, errors.New("read_skill cannot combine id with query or offset")
		}
		var path string
		if hasPath && rawPath != nil {
			p, ok := rawPath.(string)
			if !ok {
				return protocol.ToolResult{}, errors.New("read_skill path must be a string")
			}
			path = p
		}
		result, err := s.skills.ReadSkill(ctx, id, path)
		if err != nil {
			return protocol.ToolResult{}, err
		}
		if limit, bounded := ctx.Value(skillResultLimitKey{}).(int); bounded {
			file, ok := result.(skills.Resource)
			if !ok {
				return protocol.ToolResult{}, errResultBudget
			}
			return fitSkillResource(file, limit, resultBudget(ctx))
		}
		body, err := jsonResult(result)
		if err == nil && !fitsResult(body.Content, resultBudget(ctx)) {
			return protocol.ToolResult{}, errors.New("skill exceeds the step result budget; request it alone or use a larger context")
		}
		return body, err
	}

	cataloger, ok := s.skills.(SkillCataloger)
	if !ok {
		return protocol.ToolResult{}, errors.New("read_skill requires id")
	}
	if hasPath && rawPath != nil {
		return protocol.ToolResult{}, errors.New("read_skill path requires id")
	}
	var query string
	if hasQuery && rawQuery != nil {
		q, ok := rawQuery.(string)
		if !ok {
			return protocol.ToolResult{}, errors.New("read_skill query must be a string")
		}
		query = q
	}
	offset := 0
	if hasOffset && rawOffset != nil {
		parsed, err := parseNonNegativeIntArg(rawOffset)
		if err != nil {
			return protocol.ToolResult{}, fmt.Errorf("read_skill offset: %w", err)
		}
		offset = parsed
	}
	page, err := cataloger.ListSkills(ctx, query, offset)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	body, err := jsonResult(page)
	if limit, bounded := ctx.Value(skillResultLimitKey{}).(int); bounded && err == nil && (len(body.Content) > limit || !fitsResult(body.Content, resultBudget(ctx))) {
		return protocol.ToolResult{}, errResultBudget
	}
	return body, err
}

func parseNonNegativeIntArg(v any) (int, error) {
	switch n := v.(type) {
	case int:
		if n < 0 {
			return 0, errors.New("must be >= 0")
		}
		return n, nil
	case int64:
		if n < 0 || n > int64(math.MaxInt) {
			return 0, errors.New("must be >= 0")
		}
		return int(n), nil
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || math.Trunc(n) != n || n > float64(math.MaxInt32) {
			return 0, errors.New("must be a non-negative integer")
		}
		return int(n), nil
	case json.Number:
		i, err := n.Int64()
		if err != nil || i < 0 || i > int64(math.MaxInt32) {
			return 0, errors.New("must be a non-negative integer")
		}
		return int(i), nil
	default:
		return 0, errors.New("must be an integer")
	}
}
