package repository

import (
	"fmt"
	"path"
	"strings"
)

// Each alternative is a list of slash-separated path.Match patterns. Only a
// whole ** segment crosses a directory boundary. Bound expansion before walking.
type fileGlob [][]string

func compileFileGlob(pattern string) (fileGlob, error) {
	pattern = strings.TrimPrefix(strings.TrimSpace(pattern), "./")
	if pattern == "" || pattern == "*" {
		return nil, nil
	}
	if len(pattern) > 512 {
		return nil, fmt.Errorf("glob exceeds 512 bytes")
	}
	alternatives := []string{pattern}
	for i := 0; i < len(alternatives); {
		prefix, rest, ok := strings.Cut(alternatives[i], "{")
		if !ok {
			if strings.Contains(prefix, "}") {
				return nil, fmt.Errorf("unmatched } in glob")
			}
			i++
			continue
		}
		group, suffix, closed := strings.Cut(rest, "}")
		if !closed || strings.Contains(group, "{") || !strings.Contains(group, ",") {
			return nil, fmt.Errorf("invalid glob alternatives")
		}
		choices := strings.Split(group, ",")
		if len(alternatives)+len(choices)-1 > 32 {
			return nil, fmt.Errorf("glob exceeds 32 alternatives")
		}
		alternatives[i] = prefix + choices[0] + suffix
		for _, choice := range choices[1:] {
			alternatives = append(alternatives, prefix+choice+suffix)
		}
	}
	var g fileGlob
	for _, alt := range alternatives {
		parts, err := globParts(alt)
		if err != nil {
			return nil, err
		}
		g = append(g, parts)
	}
	return g, nil
}

func globParts(pattern string) ([]string, error) {
	parts := strings.Split(pattern, "/")
	for _, p := range parts {
		if _, err := path.Match(p, ""); err != nil || p == "" || p == ".." {
			return nil, fmt.Errorf("invalid glob %q", pattern)
		}
	}
	return parts, nil
}

func (g fileGlob) matches(rel, scope string) bool {
	if len(g) == 0 {
		return true
	}
	for _, parts := range g {
		if len(parts) == 1 {
			if ok, _ := path.Match(parts[0], path.Base(rel)); ok {
				return true
			}
		} else if matchPath(parts, rel) || (scope != "" && matchPath(parts, strings.TrimPrefix(rel, scope+"/"))) {
			return true
		}
	}
	return false
}

// Retry only the most recent **, never recursively enumerate all partitions.
func matchPath(parts []string, name string) bool {
	star, retry := -1, ""
	for i := 0; ; {
		if i < len(parts) && parts[i] == "**" {
			star, retry = i, name
			i++
			continue
		}
		if name == "" {
			return i == len(parts)
		}
		if i < len(parts) {
			part, rest, _ := strings.Cut(name, "/")
			if ok, _ := path.Match(parts[i], part); ok {
				name = rest
				i++
				continue
			}
		}
		if star < 0 {
			return false
		}
		_, retry, _ = strings.Cut(retry, "/")
		name, i = retry, star+1
	}
}

// Ignore rules are local to their containing directory. A slash anchors a
// pattern there; bare names apply at any depth. Last matching rule wins.
type ignoreRule struct {
	base                         string
	parts                        []string
	directory, anchored, include bool
}

// Git wildmatch allows ! negation, a leading ] and a literal first or last
// hyphen in a class. path.Match needs ^ and explicit escapes instead.
func ignoreClasses(pattern string) string {
	if !strings.Contains(pattern, "[") {
		return pattern
	}
	var out strings.Builder
	out.Grow(len(pattern))
	inClass, first := false, false
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		switch {
		case c == '\\' && i+1 < len(pattern):
			out.WriteByte(c)
			i++
			c = pattern[i]
		case !inClass && c == '[':
			out.WriteByte(c)
			inClass, first = true, true
			if i+1 < len(pattern) && (pattern[i+1] == '!' || pattern[i+1] == '^') {
				out.WriteByte('^')
				i++
			}
			continue
		case inClass && c == ']' && !first:
			inClass = false
		case inClass && (c == ']' || c == '-' && (first || i+1 < len(pattern) && pattern[i+1] == ']')):
			out.WriteByte('\\')
		}
		out.WriteByte(c)
		first = false
	}
	return out.String()
}

func addIgnoreRules(rules []ignoreRule, base string, data []byte) ([]ignoreRule, error) {
	for line := range strings.Lines(string(data)) {
		line = strings.TrimRight(line, " \r\n")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(line) > 512 || len(rules) >= 1024 {
			return nil, fmt.Errorf("ignore rules exceed search limits")
		}
		pattern, include := strings.CutPrefix(line, "!")
		pattern, directory := strings.CutSuffix(pattern, "/")
		anchored := strings.Contains(pattern, "/")
		pattern = strings.TrimPrefix(pattern, "/")
		if pattern == "" {
			continue
		}
		parts, err := globParts(ignoreClasses(pattern))
		if err != nil {
			return nil, err
		}
		// Trailing /** excludes descendants, not the directory itself: a
		// subsequent negation can still re-include one of its children.
		if len(parts) > 1 && parts[len(parts)-1] == "**" {
			parts = append(parts, "*")
		}
		rules = append(rules, ignoreRule{base: base, parts: parts, directory: directory, anchored: anchored, include: include})
	}
	return rules, nil
}

func ignoredBy(rules []ignoreRule, rel string, dir bool) bool {
	for i := len(rules) - 1; i >= 0; i-- {
		r := &rules[i]
		if r.directory && !dir {
			continue
		}
		name := path.Base(rel)
		if r.anchored {
			name = rel[len(r.base):]
		}
		if matchPath(r.parts, name) {
			return !r.include
		}
	}
	return false
}
