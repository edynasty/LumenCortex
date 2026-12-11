package rawrecall

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// QueryClass selects the primary lane in two-lane summary + raw-history retrieval.
// Classification is purely syntactic, transparent, and deterministic (zero tuned weights).
type QueryClass string

const (
	// QueryTopic favors summary recall (goals, briefs, notes, resolutions) while keeping
	// complementary raw-history hits in the secondary budget.
	QueryTopic QueryClass = "topic"
	// QueryTechnical favors raw message BM25 (errors, commands, file paths, identifiers, hashes,
	// flags) while keeping complementary summary hits in the secondary budget.
	QueryTechnical QueryClass = "technical"
)

var technicalCueWords = map[string]bool{
	"error": true, "err": true, "panic": true, "exception": true, "traceback": true,
	"errno": true, "enoent": true, "eacces": true, "econnrefused": true, "etimedout": true,
	"segfault": true, "sigsegv": true, "exit": true, "stderr": true, "stdout": true,
	"stacktrace": true, "fatal": true, "failed": true, "failure": true, "cmd": true,
	"command": true, "kubectl": true, "pytest": true, "cargo": true, "docker": true,
	"sqlite3": true, "sqlite": true, "git": true, "curl": true, "grep": true,
	"go": true, "npm": true, "pnpm": true, "pip": true, "make": true,
}

// ClassifyQuery determines whether query carries explicit technical/code/error/command markers
// (QueryTechnical) or natural-language topic/goal wording (QueryTopic).
func ClassifyQuery(query string) QueryClass {
	q := strings.TrimSpace(query)
	if q == "" {
		return QueryTopic
	}
	// Backticks or CLI flags (--flag or short -x flag) are direct code/command cues.
	if strings.ContainsRune(q, '`') || strings.Contains(q, " --") || strings.HasPrefix(q, "--") || hasShortFlag(q) {
		return QueryTechnical
	}
	// Compound code/path/error/ID spans or hex object names produced by TokensCode.
	// Plain lowercase English hyphenated compounds (e.g. "multi-region", "zero-downtime",
	// "read-only") are NOT treated as technical spans unless they also include another code
	// joiner (_ . / : @ #), a digit, or uppercase letters in the original query span.
	hasCodeSpan := false
	codeSpans(q, func(tok string, start, end int) {
		if strings.HasPrefix(tok, "#h:") || strings.ContainsAny(tok, "_./:@#") {
			hasCodeSpan = true
			return
		}
		// Pure '-' joiner span: technical only if original span has a digit or uppercase letter
		// (e.g. OPUS-RC2-N02, BENCH-001, alpha-7, UTF-8).
		orig := q[start:end]
		for _, r := range orig {
			if unicode.IsDigit(r) || unicode.IsUpper(r) {
				hasCodeSpan = true
				return
			}
		}
	})
	if hasCodeSpan {
		return QueryTechnical
	}
	// Multi-part camelCase identifiers (e.g. LedgerCompactor, cacheMu) or ALL_CAPS error symbols.
	var word []rune
	foundIdent := false
	flush := func() {
		if len(word) >= 2 {
			if len(camelParts(word)) > 1 {
				foundIdent = true
				return
			}
			// Explicit 3+ letter ALL-CAPS token with at least one letter (e.g. ENOENT, OOM, SIGKILL).
			if len(word) >= 3 {
				allUpper := true
				hasLetter := false
				for _, r := range word {
					if unicode.IsLetter(r) {
						hasLetter = true
						if !unicode.IsUpper(r) {
							allUpper = false
							break
						}
					}
				}
				if allUpper && hasLetter {
					foundIdent = true
					return
				}
			}
			if technicalCueWords[strings.ToLower(string(word))] {
				foundIdent = true
				return
			}
		}
		word = word[:0]
	}
	for _, r := range q {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			word = append(word, r)
		} else {
			flush()
			if foundIdent {
				return QueryTechnical
			}
		}
	}
	flush()
	if foundIdent {
		return QueryTechnical
	}
	return QueryTopic
}

// hasShortFlag detects CLI short flags such as "-race", "-cf", "-fsS", or "-k" preceded by
// start-of-string or Unicode whitespace.
func hasShortFlag(q string) bool {
	for i := 0; i < len(q); i++ {
		if q[i] != '-' {
			continue
		}
		if i > 0 {
			prev, _ := utf8.DecodeLastRuneInString(q[:i])
			if !unicode.IsSpace(prev) {
				continue
			}
		}
		if i+1 < len(q) {
			c := q[i+1]
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
				return true
			}
		}
	}
	return false
}

// LaneBudgets splits a bounded result limit between primary and secondary lanes without losing
// primary rank-1 or starving secondary matches when both lanes are non-empty.
//
// Invariants:
//   - primaryBudget + secondaryBudget <= limit
//   - if secondaryCount == 0: primaryBudget = min(limit, primaryCount), secondaryBudget = 0
//   - if primaryCount == 0: primaryBudget = 0, secondaryBudget = min(limit, secondaryCount)
//   - if both > 0 and limit >= 2: secondary receives min(secondaryCount, limit/2) slots and primary
//     receives the remaining slots (at least ceil(limit/2)), preserving primary top-1 (top-3 for
//     limit=5, top-4 for limit=8) while ensuring complementary hits surface.
func LaneBudgets(limit, primaryCount, secondaryCount int) (primaryBudget, secondaryBudget int) {
	if limit <= 0 {
		return 0, 0
	}
	if primaryCount <= 0 {
		return 0, min(limit, max(0, secondaryCount))
	}
	if secondaryCount <= 0 || limit == 1 {
		return min(limit, primaryCount), 0
	}
	secReserve := min(secondaryCount, limit/2)
	primWant := limit - secReserve
	primaryBudget = min(primaryCount, primWant)
	secondaryBudget = min(secondaryCount, limit-primaryBudget)
	return primaryBudget, secondaryBudget
}
