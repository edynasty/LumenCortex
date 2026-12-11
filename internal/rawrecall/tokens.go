// Package rawrecall provides bounded, rebuildable, in-memory lexical retrieval over authorized
// visible session messages. It operates strictly on decoded protocol.Message payloads (excluding
// hidden reasoning/echo fields, cognitive hints, removed tombstones, and note_write records) and
// introduces no second database or schema migration.
package rawrecall

import (
	"strings"
	"unicode"
)

// Tokenizer selects token extraction rules for lexical retrieval.
type Tokenizer int

const (
	// TokensLC matches internal/threadctx.Tokens: lower-cased words (>=2 letters/digits),
	// camelCase sub-parts, simple singulars for trailing 's', CJK bigrams, stopwords dropped.
	TokensLC Tokenizer = iota
	// TokensCode extends TokensLC with compound code/error/path/ID spans (joiners _ . / - : @ #),
	// path basenames, and 7-char hex object prefixes (#h:...).
	TokensCode
)

func (t Tokenizer) String() string {
	if t == TokensCode {
		return "code"
	}
	return "lc"
}

// stopwords mirrors internal/threadctx.stopwords.
var stopwords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "this": true, "that": true, "from": true,
	"into": true, "are": true, "was": true, "were": true, "has": true, "have": true, "had": true,
	"not": true, "but": true, "you": true, "your": true, "our": true, "its": true, "can": true,
	"will": true, "what": true, "which": true, "when": true, "where": true, "how": true, "why": true,
	"all": true, "any": true, "use": true, "used": true, "using": true, "also": true, "then": true,
	"than": true, "there": true, "their": true, "them": true, "they": true, "been": true, "being": true,
	"does": true, "did": true, "out": true, "about": true, "over": true, "only": true,
	"one": true, "some": true, "more": true, "most": true, "other": true, "such": true, "each": true,
	"should": true, "would": true, "could": true, "may": true, "might": true, "must": true, "is": true,
	"in": true, "on": true, "of": true, "to": true, "it": true, "be": true, "as": true, "at": true,
	"by": true, "or": true, "an": true, "if": true, "do": true, "so": true, "we": true, "no": true,
}

// Stream calls emit for every token occurrence in s in text order (preserving duplicates for TF).
func Stream(s string, t Tokenizer, emit func(string)) {
	StreamSpans(s, t, func(tok string, _, _ int) { emit(tok) })
}

// StreamSpans calls emit for every token occurrence with its [start, end) byte span in s.
func StreamSpans(s string, t Tokenizer, emit func(tok string, start, end int)) {
	add := func(tok string, start, end int) {
		if tok != "" && !stopwords[tok] {
			emit(tok, start, end)
		}
	}
	var word, cjk []rune
	var wordAt, cjkAt []int
	flushWord := func(end int) {
		if len(word) >= 2 {
			wStart := wordAt[0]
			lower := strings.ToLower(string(word))
			add(lower, wStart, end)
			if len(lower) >= 4 && strings.HasSuffix(lower, "s") && !strings.HasSuffix(lower, "ss") {
				add(lower[:len(lower)-1], wStart, wordAt[len(word)-1])
			}
			if parts := camelParts(word); len(parts) > 1 {
				wordAt = append(wordAt, end)
				ri := 0
				for _, p := range parts {
					pStart := wordAt[ri]
					pEnd := wordAt[ri+len(p)]
					ri += len(p)
					if len(p) >= 2 {
						add(strings.ToLower(string(p)), pStart, pEnd)
					}
				}
			}
		}
		word, wordAt = word[:0], wordAt[:0]
	}
	flushCJK := func(end int) {
		switch {
		case len(cjk) == 1:
			add(string(cjk), cjkAt[0], end)
		case len(cjk) > 1:
			cjkAt = append(cjkAt, end)
			for i := 0; i+1 < len(cjk); i++ {
				add(string(cjk[i:i+2]), cjkAt[i], cjkAt[i+2])
			}
		}
		cjk, cjkAt = cjk[:0], cjkAt[:0]
	}
	for i, r := range s {
		switch {
		case isCJK(r):
			flushWord(i)
			cjk, cjkAt = append(cjk, r), append(cjkAt, i)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK(i)
			word, wordAt = append(word, r), append(wordAt, i)
		default:
			flushWord(i)
			flushCJK(i)
		}
	}
	flushWord(len(s))
	flushCJK(len(s))
	if t == TokensCode {
		codeSpans(s, emit)
	}
}

// Distinct returns the distinct tokens of s in first-occurrence order.
func Distinct(s string, t Tokenizer) []string {
	seen := map[string]bool{}
	var out []string
	Stream(s, t, func(tok string) {
		if !seen[tok] {
			seen[tok] = true
			out = append(out, tok)
		}
	})
	return out
}

func codeSpans(s string, emit func(tok string, start, end int)) {
	start := -1
	flush := func(end int) {
		if start < 0 {
			return
		}
		raw := s[start:end]
		trimmedLeft := strings.TrimLeft(raw, "_./-:@#")
		ts := start + len(raw) - len(trimmedLeft)
		span := strings.TrimRight(trimmedLeft, "_./-:@#")
		start = -1
		if len(span) < 3 {
			return
		}
		te := ts + len(span)
		lower := strings.ToLower(span)
		if strings.ContainsAny(lower, "_./-:@#") {
			emit(lower, ts, te)
			if i := strings.LastIndexByte(lower, '/'); i >= 0 && len(lower)-i-1 >= 3 {
				base := lower[i+1:]
				if strings.ContainsAny(base, "_.-") {
					emit(base, ts+i+1, te)
				}
			}
		}
		for a := 0; a < len(lower); {
			b := a
			for b < len(lower) && strings.IndexByte("_./-:@#", lower[b]) < 0 {
				b++
			}
			if isHexName(lower[a:b]) {
				emit("#h:"+lower[a:a+7], ts+a, ts+a+7)
			}
			a = b + 1
		}
	}
	for i := range len(s) {
		if isSpanByte(s[i]) {
			if start < 0 {
				start = i
			}
			continue
		}
		flush(i)
	}
	flush(len(s))
}

func isSpanByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("_./-:@#", c) >= 0
}

func isHexName(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	digit, letter := false, false
	for i := range len(s) {
		switch c := s[i]; {
		case c >= '0' && c <= '9':
			digit = true
		case c >= 'a' && c <= 'f':
			letter = true
		default:
			return false
		}
	}
	return digit && letter
}

func camelParts(word []rune) [][]rune {
	var parts [][]rune
	start := 0
	for i := 1; i < len(word); i++ {
		prev, cur := word[i-1], word[i]
		boundary := unicode.IsLower(prev) && unicode.IsUpper(cur) ||
			unicode.IsLetter(prev) && unicode.IsDigit(cur) ||
			unicode.IsDigit(prev) && unicode.IsLetter(cur) ||
			i+1 < len(word) && unicode.IsUpper(prev) && unicode.IsUpper(cur) && unicode.IsLower(word[i+1])
		if boundary {
			parts = append(parts, word[start:i])
			start = i
		}
	}
	return append(parts, word[start:])
}

func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r)
}
