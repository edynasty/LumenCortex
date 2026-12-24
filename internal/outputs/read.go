package outputs

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

const (
	// DefaultPage and MaxPage bound the bytes of the stream one page holds.
	DefaultPage = 16 << 10
	MaxPage     = 32 << 10
	// MaxFind bounds the literal a page can be searched by.
	MaxFind = 256
	// findLead is how far before a match a page may begin, to show the line the match is on.
	findLead = 512
	scanStep = 64 << 10
)

var (
	// ErrUnavailable: the handle names nothing the caller may read. It is one answer for a handle that was
	// never issued, that another session holds, or whose source was withdrawn, so it confirms none of them.
	ErrUnavailable = errors.New("no kept output with this handle is available to this session")
	// ErrGone: the copy a result of this session named has been deleted.
	ErrGone = errors.New("the kept output was removed (its age, or the limit on kept output); run the command again if the bytes are still needed")
	// ErrRange: the offset is not in the kept bytes.
	ErrRange = errors.New("offset is past the kept bytes")
)

// Query selects a page: Limit bytes from Offset or, when Find is set, from the line of the first match
// at or after Offset.
type Query struct {
	Offset int64
	Limit  int
	Find   string
}

// Page is part of a kept stream. Offsets count the stream's own bytes, whatever the encoding.
type Page struct {
	Offset int64 // of the first byte returned
	Next   int64 // of the byte after the last one returned
	Match  int64 // of the match; -1 when Find was not found, and the page is then empty
	Kept   int64
	Total  int64
	// Data is text, or base64 when Binary. In text every run of Invalid bytes is one U+FFFD.
	Data    string
	Binary  bool
	Invalid int
}

// Read returns a page of a copy the session holds.
func (s *Store) Read(session, handle string, q Query) (Page, error) {
	if !sessionRE.MatchString(session) || !handleRE.MatchString(handle) {
		return Page{}, ErrUnavailable
	}
	entries, err := s.list(session)
	if err != nil {
		return Page{}, err
	}
	for _, e := range entries {
		if e.handle != handle || e.total < 0 {
			continue
		}
		f, err := os.Open(e.path)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return Page{}, err
		}
		defer f.Close()
		return readPage(f, e.size, e.total, q)
	}
	return Page{}, ErrGone
}

func readPage(f io.ReaderAt, kept, total int64, q Query) (Page, error) {
	if q.Offset < 0 || q.Offset >= kept {
		return Page{}, fmt.Errorf("%w: %d of %d bytes were kept", ErrRange, kept, total)
	}
	page := Page{Offset: q.Offset, Next: q.Offset, Match: -1, Kept: kept, Total: total}
	limit := max(1, min(q.Limit, MaxPage))
	if q.Find == "" {
		return fill(f, page, limit)
	}
	match, err := find(f, q.Offset, kept, []byte(q.Find))
	if err != nil || match < 0 {
		return page, err
	}
	page.Match = match
	lead := make([]byte, min(findLead, int64(limit/2), match-q.Offset))
	if _, err := readAt(f, lead, match-int64(len(lead))); err != nil {
		return page, err
	}
	page.Offset = match - int64(len(lead)-1-bytes.LastIndexByte(lead, '\n'))
	if found, err := fill(f, page, limit); err != nil || found.Next > match {
		return found, err
	}
	page.Offset = match // The line's start left no room for the match.
	return fill(f, page, limit)
}

// fill reads the page that starts at page.Offset.
func fill(f io.ReaderAt, page Page, limit int) (Page, error) {
	// Enough around the page to see the characters its two ends could split.
	before := min(page.Offset, utf8.UTFMax-1)
	buf := make([]byte, min(before+int64(limit)+utf8.UTFMax, page.Kept-page.Offset+before))
	if _, err := readAt(f, buf, page.Offset-before); err != nil {
		return page, err
	}
	at := int(before)
	if raw := buf[at:min(at+limit, len(buf))]; bytes.IndexByte(raw, 0) >= 0 {
		// The next page may be text. Leave it a whole rune; the NUL itself always fits.
		raw = buf[at:runeStart(buf, at+len(raw))]
		page.Binary, page.Data = true, base64.StdEncoding.EncodeToString(raw)
		page.Next = page.Offset + int64(len(raw))
		return page, nil
	}
	// A page that would begin inside a character begins at its first byte instead: no byte is skipped.
	start := runeStart(buf, at)
	page.Offset -= int64(at - start)
	text := buf[start:]
	end := 0
	// Text that JSON escapes heavily (control bytes) ends the page early: it takes at most twice limit.
	for cost := 0; end < len(text); {
		r, size := utf8.DecodeRune(text[end:])
		cost += jsonSize(r, size)
		if end > 0 && (end+size > limit || cost > 2*limit) {
			break
		}
		if r == utf8.RuneError && size == 1 {
			page.Invalid++
		}
		end += size
	}
	page.Data = strings.ToValidUTF8(string(text[:end]), string(utf8.RuneError))
	page.Next = page.Offset + int64(end)
	return page, nil
}

// runeStart backs up only when at is strictly inside a valid UTF-8 character.
func runeStart(buf []byte, at int) int {
	for back := 1; back <= min(at, utf8.UTFMax-1); back++ {
		if _, size := utf8.DecodeRune(buf[at-back:]); size > back {
			return at - back
		}
	}
	return at
}

// jsonSize is what a character of size bytes takes inside a JSON string.
func jsonSize(r rune, size int) int {
	switch {
	case r == '"' || r == '\\' || r == '\n' || r == '\r' || r == '\t':
		return 2
	case r < 0x20 || r == '\u2028' || r == '\u2029':
		return 6
	case r == utf8.RuneError:
		return 3
	default:
		return size
	}
}

// find returns the offset of the first needle in [from, end), or -1.
func find(f io.ReaderAt, from, end int64, needle []byte) (int64, error) {
	buf := make([]byte, min(scanStep+int64(len(needle)), end-from))
	for end-from >= int64(len(needle)) {
		n, err := readAt(f, buf[:min(int64(len(buf)), end-from)], from)
		if err != nil {
			return -1, err
		}
		if i := bytes.Index(buf[:n], needle); i >= 0 {
			return from + int64(i), nil
		}
		// The last bytes read may begin a match the next step completes.
		from += int64(n - len(needle) + 1)
	}
	return -1, nil
}

// readAt fills p. The caller asks only for bytes the copy holds, so a short read is an error.
func readAt(f io.ReaderAt, p []byte, off int64) (int, error) {
	n, err := f.ReadAt(p, off)
	if n == len(p) {
		return n, nil
	}
	return n, err
}
