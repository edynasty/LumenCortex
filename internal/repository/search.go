package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
)

const (
	MaxSearchContext = 5
	maxRegexLine     = 64 << 10
	maxRegexCost     = 512
	maxRegexWork     = 512 << 20
)

type SearchOptions struct {
	Regex, IgnoreCase bool
	Glob              string
	Context           int
}

// SearchMatch and SearchResult are also frozen Desktop bindings. Context is a
// tool-only extension; collect directly into the caller's wire shape.
type ToolSearchMatch struct {
	SearchMatch
	Before []string `json:"before,omitempty"`
	After  []string `json:"after,omitempty"`
}

type ToolSearchResult struct {
	Matches   []ToolSearchMatch `json:"matches"`
	Truncated bool              `json:"truncated"`
	Engine    string            `json:"engine"`
}

func (s *Service) SearchText(ctx context.Context, query, relative string, limit int) (SearchResult, error) {
	limit = normalizeLimit(limit)
	matches := make([]SearchMatch, 0, min(limit, 32))
	cut, err := s.searchText(ctx, query, relative, limit, SearchOptions{}, func(m ToolSearchMatch) {
		matches = append(matches, m.SearchMatch)
	})
	if err != nil {
		return SearchResult{}, err
	}
	return SearchResult{Engine: "go", Matches: matches, Truncated: cut}, nil
}

func (s *Service) SearchTextWithOptions(ctx context.Context, query, relative string, limit int, opts SearchOptions) (ToolSearchResult, error) {
	limit = normalizeLimit(limit)
	matches := make([]ToolSearchMatch, 0, min(limit, 32))
	cut, err := s.searchText(ctx, query, relative, limit, opts, func(m ToolSearchMatch) {
		matches = append(matches, m)
	})
	if err != nil {
		return ToolSearchResult{}, err
	}
	return ToolSearchResult{Engine: "go", Matches: matches, Truncated: cut}, nil
}

func (s *Service) searchText(ctx context.Context, query, relative string, limit int, opts SearchOptions, add func(ToolSearchMatch)) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if strings.TrimSpace(query) == "" {
		return false, errors.New("search query is required")
	}
	if opts.Context < 0 || opts.Context > MaxSearchContext {
		return false, fmt.Errorf("context must be between 0 and %d", MaxSearchContext)
	}
	matcher, err := compileQuery(query, opts)
	if err != nil {
		return false, err
	}
	skipped := false
	// Reserve the envelope once. Count encoded rows, not just source bytes:
	// tabs, quotes and other escapes can expand significantly in a tool result.
	remaining := s.resultLimit() - len(`{"matches":[],"truncated":false,"engine":"go"}`)
	cut, err := s.walkSearch(ctx, relative, opts.Glob, true, func(rel string, data []byte) error {
		if bytes.IndexByte(data, 0) >= 0 {
			return nil
		}
		offset, number := 0, 0
		for raw := range bytes.Lines(data) {
			if err := ctx.Err(); err != nil {
				return err
			}
			number++
			start := offset
			offset += len(raw)
			line := lineBody(raw)
			if matcher.re != nil && len(line) > maxRegexLine {
				skipped = true
				continue
			}
			if !matcher.admit(len(line)) {
				return fs.SkipAll
			}
			column := matcher.index(line)
			if column < 0 {
				continue
			}
			if len(line) > remaining {
				return fs.SkipAll
			}
			match := ToolSearchMatch{SearchMatch: SearchMatch{Path: rel, Line: number, Column: column + 1, Text: string(line)}}
			if opts.Context != 0 {
				var fits bool
				match.Before, match.After, fits = surrounding(data[:start], data[offset:], opts.Context, remaining-len(line))
				if !fits {
					return fs.SkipAll
				}
			}
			row, _ := json.Marshal(match)
			remaining -= len(row) + 1
			if remaining < 0 {
				return fs.SkipAll
			}
			add(match)
			limit--
			if limit == 0 {
				return fs.SkipAll
			}
		}
		return nil
	})
	return skipped || cut, err
}

func lineBody(line []byte) []byte {
	return bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
}

// JSON strings never encode in fewer bytes than their raw contents (even
// invalid UTF-8 is replaced with a non-shorter encoding). A raw over-budget
// context cannot fit the later exact row encoding, so avoid its allocation.
func surrounding(prefix, suffix []byte, n, rawBudget int) (before, after []string, fits bool) {
	for len(prefix) > 0 && len(before) < n {
		start := bytes.LastIndexByte(prefix[:len(prefix)-1], '\n') + 1
		line := lineBody(prefix[start:])
		rawBudget -= len(line)
		if rawBudget < 0 {
			return nil, nil, false
		}
		before = append(before, string(line))
		prefix = prefix[:start]
	}
	slices.Reverse(before)
	for raw := range bytes.Lines(suffix) {
		line := lineBody(raw)
		rawBudget -= len(line)
		if rawBudget < 0 {
			return nil, nil, false
		}
		after = append(after, string(line))
		if len(after) == n {
			break
		}
	}
	return before, after, true
}

type queryMatcher struct {
	literal    []byte
	re         *regexp.Regexp
	cost, work int
}

func compileQuery(query string, opts SearchOptions) (queryMatcher, error) {
	if len(query) > 4096 {
		return queryMatcher{}, errors.New("search query exceeds 4096 bytes")
	}
	if !opts.Regex && !opts.IgnoreCase {
		return queryMatcher{literal: []byte(query)}, nil
	}
	if !opts.Regex {
		query = regexp.QuoteMeta(query)
	}
	if opts.IgnoreCase {
		query = "(?i)" + query
	}
	tree, err := syntax.Parse(query, syntax.Perl)
	if err != nil {
		return queryMatcher{}, fmt.Errorf("invalid search regex: %w", err)
	}
	cost := regexCost(tree)
	if cost > maxRegexCost {
		return queryMatcher{}, errors.New("search regex exceeds complexity limit")
	}
	re, err := regexp.Compile(query)
	return queryMatcher{re: re, cost: cost, work: maxRegexWork}, err
}

// RE2 avoids exponential backtracking. Count repeated subexpressions before
// compilation as well, then budget scanning by expression size times input.
func regexCost(r *syntax.Regexp) int {
	cost := 1
	if r.Op == syntax.OpLiteral {
		cost += len(r.Rune)
	}
	for _, sub := range r.Sub {
		cost += regexCost(sub)
		if cost > maxRegexCost {
			return cost
		}
	}
	if r.Op == syntax.OpRepeat {
		cost *= max(1, r.Min, r.Max)
	}
	return cost
}

func (m *queryMatcher) admit(n int) bool {
	m.work -= (n + 1) * m.cost
	return m.work >= 0
}

func (m *queryMatcher) index(line []byte) int {
	if m.re == nil {
		return bytes.Index(line, m.literal)
	}
	if loc := m.re.FindIndex(line); loc != nil {
		return loc[0]
	}
	return -1
}

func (s *Service) FindFiles(ctx context.Context, pattern, relative string, limit int) (FileResult, error) {
	limit = normalizeLimit(limit)
	out := make([]string, 0, min(limit, 32))
	remaining := s.resultLimit() - len(`{"paths":[],"truncated":false}`)
	cut, err := s.walkSearch(ctx, relative, pattern, false, func(rel string, _ []byte) error {
		encoded, _ := json.Marshal(rel)
		remaining -= len(encoded) + 1
		if remaining < 0 {
			return fs.SkipAll
		}
		out = append(out, rel)
		if len(out) == limit {
			return fs.SkipAll
		}
		return nil
	})
	return FileResult{Paths: out, Truncated: cut}, err
}
