package streambuf

import "bytes"

// Tail retains the last limit bytes. The owner serializes access, including
// any use of the borrowed segments (e.g. while flushing a job's output).
type Tail struct {
	data  []byte
	start int // oldest byte; zero until the first overwrite
	limit int
}

// NewTail takes ownership of a chronological seed. A smaller budget after
// promotion must not pin the larger foreground capture.
func NewTail(limit int, seed []byte) Tail {
	limit = max(0, limit)
	if len(seed) > limit {
		seed = bytes.Clone(seed[len(seed)-limit:])
	}
	return Tail{data: seed, limit: limit}
}

func (t *Tail) Limit() int { return t.limit }
func (t *Tail) Len() int   { return len(t.data) }

// Grow only on demand, without letting append over-allocate past a large
// retention budget. The caller has already limited the bytes to keep.
func appendBounded(dst, p []byte, limit int) []byte {
	if need := len(dst) + len(p); need > cap(dst) {
		grown := make([]byte, len(dst), min(limit, max(need, 2*cap(dst))))
		copy(grown, dst)
		dst = grown
	}
	return append(dst, p...)
}

func (t *Tail) Append(p []byte) {
	if t.limit == 0 || len(p) == 0 {
		return
	}
	if len(p) >= t.limit {
		t.data = appendBounded(t.data[:0], p[len(p)-t.limit:], t.limit)
		t.start = 0
		return
	}
	if room := t.limit - len(t.data); room > 0 {
		n := min(room, len(p))
		t.data = appendBounded(t.data, p[:n], t.limit)
		p = p[n:]
		if len(p) == 0 {
			return
		}
	}
	n := copy(t.data[t.start:], p)
	t.start += n
	if t.start == t.limit {
		t.start = copy(t.data, p[n:])
	}
}

// Segments returns up to n newest bytes, oldest first, valid until Append.
func (t *Tail) Segments(n int) (first, second []byte) {
	n = min(n, len(t.data))
	if n <= 0 {
		return nil, nil
	}
	if n <= t.start {
		return t.data[t.start-n : t.start], nil
	}
	return t.data[len(t.data)-(n-t.start):], t.data[:t.start]
}
