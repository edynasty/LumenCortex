package streambuf

import "sync"

// HeadTail keeps a bounded prefix and suffix while counting every byte written.
// It is designed for unbounded tool output: retained memory is O(head+tail), not O(total output).
type HeadTail struct {
	mu        sync.Mutex
	headLimit int
	head      []byte
	tail      Tail
	total     int64
}

type Snapshot struct {
	Head      []byte `json:"head"`
	Tail      []byte `json:"tail"`
	Total     int64  `json:"total"`
	Truncated bool   `json:"truncated"`
}

func New(headLimit, tailLimit int) *HeadTail {
	return &HeadTail{headLimit: max(0, headLimit), tail: NewTail(tailLimit, nil)}
}

func (b *HeadTail) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.total += int64(len(p))
	// Store each byte once. While the ends overlap, the prefix already
	// contains the older part of the suffix.
	take := min(b.headLimit-len(b.head), len(p))
	if take != 0 {
		b.head = appendBounded(b.head, p[:take], b.headLimit)
	}
	b.tail.Append(p[take:])
	return len(p), nil
}

func (b *HeadTail) Snapshot() Snapshot {
	return b.SnapshotLimit(b.headLimit, b.tail.Limit())
}

// SnapshotLimit copies only the requested ends, capped independently by the
// capture limits. Like Snapshot, both ends include any overlap and are owned
// by the caller. Empty ends remain nil on the wire.
func (b *HeadTail) SnapshotLimit(headLimit, tailLimit int) Snapshot {
	b.mu.Lock()
	defer b.mu.Unlock()

	h := min(max(0, headLimit), len(b.head))
	t := min(max(0, tailLimit), b.tail.Limit(), len(b.head)+b.tail.Len())
	s := Snapshot{Total: b.total, Truncated: b.total > int64(h)+int64(t)}
	if h > 0 {
		s.Head = make([]byte, h)
		copy(s.Head, b.head)
	}
	if t > 0 {
		s.Tail = make([]byte, t)
		first, second := b.tail.Segments(t)
		overlap := t - len(first) - len(second)
		copy(s.Tail, b.head[len(b.head)-overlap:])
		copy(s.Tail[overlap:], first)
		copy(s.Tail[overlap+len(first):], second)
	}
	return s
}
