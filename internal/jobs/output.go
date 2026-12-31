package jobs

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/internal/streambuf"
)

// Stream is one output stream of a job as a reader sees it: a bounded head, a bounded tail, the byte
// total the command produced, and whether anything between them was cut.
type Stream struct {
	Head      string `json:"head"`
	Tail      string `json:"tail"`
	Total     int64  `json:"total"`
	Truncated bool   `json:"truncated"`
	// Omitted is how many bytes between the returned head and tail were cut: the marker that tells a
	// reader the two parts are not the whole stream.
	Omitted int64 `json:"omitted"`
}

// Output is a job's stdout and stderr as they are now: a running job's partial output is readable
// before it ends.
type Output struct {
	Job    `json:"-"` // the exact snapshot used to read and acknowledge these streams
	Stdout Stream     `json:"stdout"`
	Stderr Stream     `json:"stderr"`
}

// jobOutput writes one job's stdout and stderr to <dir>/stdout.head, stdout.tail, stderr.head and
// stderr.tail. Each stream retains at most headLimit+tailLimit bytes in memory and on disk;
// publishing a replacement briefly needs space for one more tail in the same directory. The
// head is flushed on every write and the tail whenever flushEvery more bytes arrive, so another reader
// sees progress while the job runs. Writes never block the command on a slow reader: the buffers are
// fixed size and the middle of a stream is dropped once they are full.
type jobOutput struct {
	stdout    *outStream
	stderr    *outStream
	closeOnce sync.Once
	closeErr  error
}

type outStream struct {
	mu        sync.Mutex
	headLimit int
	head      []byte
	tail      streambuf.Tail
	total     int64
	recent    *shell.OutputActivity
	pending   int
	headFile  *os.File
	tailPath  string
	truncated bool
}

// newJobOutput creates (or reopens) a job's output files. limit is the per-stream budget; a limit
// smaller than two bytes is raised to the schema's minimum.
func newJobOutput(dir string, limit int) (*jobOutput, error) {
	if limit < 1024 {
		limit = 1024
	}
	// Keep the same one-to-three head/tail ratio as the foreground shell.
	head := limit / 4
	tail := limit - head
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	out := &jobOutput{}
	for i, name := range [...]string{"stdout", "stderr"} {
		headFile, err := os.OpenFile(filepath.Join(dir, name+".head"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			out.Close()
			return nil, err
		}
		tailPath := filepath.Join(dir, name+".tail")
		if err := os.WriteFile(tailPath, nil, 0o600); err != nil {
			_ = headFile.Close()
			out.Close()
			return nil, err
		}
		s := &outStream{headLimit: head, tail: streambuf.NewTail(tail, nil), headFile: headFile, tailPath: tailPath}
		if i == 0 {
			out.stdout = s
		} else {
			out.stderr = s
		}
	}
	return out, nil
}

// seed restores a bounded foreground capture without inventing bytes for the
// omitted middle or counting the overlap of head and tail twice.
func (s *outStream) seed(pre streambuf.Snapshot) error {
	head, tail := pre.Head, pre.Tail
	// A capture may use a larger head/tail than today's job retention limit.
	if !pre.Truncated && len(head) < min(int(pre.Total), s.headLimit) {
		n := min(int(pre.Total), s.headLimit) - len(head)
		overlap := len(head) + len(tail) - int(pre.Total)
		head = append(head, tail[overlap:overlap+n]...)
	}
	if !pre.Truncated && len(tail) < min(int(pre.Total), s.tail.Limit()) {
		n := min(int(pre.Total), s.tail.Limit()) - len(tail)
		end := int(pre.Total) - len(tail)
		tail = append(slices.Clone(head[end-n:end]), tail...)
	}
	if len(head) > s.headLimit {
		head = slices.Clone(head[:s.headLimit])
	}
	s.head = head
	s.tail = streambuf.NewTail(s.tail.Limit(), tail)
	s.pending = s.tail.Len()
	s.total = pre.Total
	s.truncated = s.total > int64(len(s.head)+s.tail.Len())
	if s.truncated {
		s.headLimit = len(s.head)
	} // no subsequent bytes belong in a prefix with a gap
	if _, err := s.headFile.Write(s.head); err != nil {
		return err
	}
	return s.flushTail()
}

// Write keeps one stream's bounded head and tail; it never fails, so a command's own output handling is
// never disturbed by the job's retention limit.
func (s *outStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(p)
	s.total += int64(n)
	if s.recent != nil {
		s.recent.Add(time.Now(), n)
	}
	if missing := s.headLimit - len(s.head); missing > 0 {
		take := min(missing, len(p))
		if _, err := s.headFile.Write(p[:take]); err != nil {
			return n, nil
		}
		s.head = append(s.head, p[:take]...)
	}
	if s.tail.Limit() == 0 || n == 0 {
		return n, nil
	}
	if n >= s.tail.Limit() || n > s.tail.Limit()-s.tail.Len() {
		s.truncated = true
	}
	s.tail.Append(p)
	s.pending += n
	if s.pending >= flushEvery {
		if err := s.flushTail(); err != nil {
			return n, nil
		}
	}
	return n, nil
}

// A peer Engine reads by path without s.mu. Publish both segments together
// so even a reader spanning a flush keeps one complete generation.
func (s *outStream) flushTail() error {
	if s.pending == 0 {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(s.tailPath), ".tail-*")
	if err != nil {
		return err
	}
	first, second := s.tail.Segments(s.tail.Limit())
	if _, err = f.Write(first); err == nil && len(second) > 0 {
		_, err = f.Write(second)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), s.tailPath)
	}
	if err != nil {
		return errors.Join(err, os.Remove(f.Name()))
	}
	s.pending = 0
	return nil
}

// Read returns the retained head and tail of both streams, each bounded by maxBytes.
func (o *jobOutput) Read(maxBytes int) (Stream, Stream) {
	return o.stdout.read(maxBytes), o.stderr.read(maxBytes)
}

func (s *outStream) read(maxBytes int) Stream {
	s.mu.Lock()
	defer s.mu.Unlock()
	headLimit := maxBytes / 4
	tailLimit := maxBytes - headLimit
	head := s.head
	if len(head) > headLimit {
		head = head[:headLimit]
	}
	tail := s.tailText(tailLimit)
	return Stream{
		Head:      string(head),
		Tail:      tail,
		Total:     s.total,
		Truncated: s.truncated || s.total > int64(len(head)+len(tail)),
		Omitted:   max(0, s.total-int64(len(head)+len(tail))),
	}
}

// Caller holds s.mu until both borrowed segments have been copied.
func (s *outStream) tailText(limit int) string {
	first, second := s.tail.Segments(limit)
	return string(first) + string(second)
}

// Totals returns the byte totals of both streams and whether either lost its middle.
func (o *jobOutput) Totals() (stdout, stderr int64, truncated bool) {
	o.stdout.mu.Lock()
	stdout, stdoutCut := o.stdout.total, o.stdout.truncated
	o.stdout.mu.Unlock()
	o.stderr.mu.Lock()
	stderr, stderrCut := o.stderr.total, o.stderr.truncated
	o.stderr.mu.Unlock()
	return stdout, stderr, stdoutCut || stderrCut
}

// Close flushes the tails and closes the files. It is safe to call more than once.
func (o *jobOutput) Close() error {
	o.closeOnce.Do(func() {
		for _, s := range []*outStream{o.stdout, o.stderr} {
			if s == nil {
				continue
			}
			s.mu.Lock()
			if s.headFile != nil {
				o.closeErr = errors.Join(o.closeErr, s.flushTail(), s.headFile.Close())
				s.headFile = nil
			}
			s.mu.Unlock()
		}
	})
	return o.closeErr
}

// readStream reads a finished or peer-owned job's files, bounded by maxBytes per stream.
func readStream(dir, name string, maxBytes int, total int64, truncated bool) (Stream, error) {
	headLimit := maxBytes / 4
	tailLimit := maxBytes - headLimit
	read := func(ext string, limit int) ([]byte, error) {
		f, err := os.Open(filepath.Join(dir, name+ext))
		// A queued or never-started job may have no files. A nonempty stream
		// cannot be acknowledged when retention is missing or unreadable.
		if total == 0 && errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return readStreamRange(f, limit, ext == ".tail")
	}
	head, err := read(".head", headLimit)
	if err != nil {
		return Stream{}, errors.New("retained job output is unavailable")
	}
	tail, err := read(".tail", tailLimit)
	if err != nil {
		return Stream{}, errors.New("retained job output is unavailable")
	}
	// Match the live reader byte for byte, even when a cut splits a UTF-8 rune.
	return Stream{
		Head:      string(head),
		Tail:      string(tail),
		Total:     total,
		Truncated: truncated || total > int64(len(head)+len(tail)),
		Omitted:   max(0, total-int64(len(head)+len(tail))),
	}, nil
}

// flushTail replaces the path atomically. Derive the offset from the same
// open generation we read, even if a peer publishes a different-sized tail.
func readStreamRange(f *os.File, limit int, tail bool) ([]byte, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	size := info.Size()
	if size == 0 || limit == 0 {
		return nil, nil
	}
	if !tail {
		return io.ReadAll(io.LimitReader(f, int64(limit)))
	}
	offset := max(0, size-int64(limit))
	buf := make([]byte, size-offset)
	if _, err := f.ReadAt(buf, offset); err != nil {
		return nil, err
	}
	return buf, nil
}
