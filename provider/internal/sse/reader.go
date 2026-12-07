// Package sse implements a single bounded WHATWG Server-Sent Events framer
// shared across LumenCortex provider adapters.
package sse

import (
	"bytes"
	"errors"
	"io"
	"strconv"
	"time"
)

const (
	// DefaultMaxLineBytes bounds a single SSE line during read to prevent unbounded allocation.
	DefaultMaxLineBytes = 1 << 20 // 1 MiB
	// DefaultMaxEventDataBytes bounds the combined data payload of one multiline SSE event.
	DefaultMaxEventDataBytes = 1 << 20 // 1 MiB
	// DefaultNonSSEBodyCap bounds the captured snippet when a text/event-stream response
	// contains non-SSE body text instead of valid SSE frames.
	DefaultNonSSEBodyCap = 1024
)

var (
	// ErrLineTooLong is returned immediately when a line exceeds MaxLineBytes.
	ErrLineTooLong = errors.New("sse line exceeds maximum length")
	// ErrEventTooLarge is returned immediately when an event's accumulated data exceeds MaxEventDataBytes.
	ErrEventTooLarge = errors.New("sse event data exceeds maximum length")
	// ErrByteLimitExceeded is returned when an active phase byte cap (including framer-buffered bytes) is exceeded.
	ErrByteLimitExceeded = errors.New("sse phase byte limit exceeded")
)

// Event is a single dispatched WHATWG SSE event.
type Event struct {
	Type                    string
	Data                    string
	ID                      string
	HasID                   bool
	Retry                   time.Duration
	HasRetry                bool
	HadTerminatingBlankLine bool
}

// Config configures bounded framing limits on a Reader.
type Config struct {
	MaxLineBytes      int
	MaxEventDataBytes int
	NonSSEBodyCap     int
}

// Reader incrementally frames WHATWG Server-Sent Events from an io.Reader with
// strict read-time line/event size bounds and exact phase byte accounting
// (including bytes already buffered inside the framer).
type Reader struct {
	src               io.Reader
	maxLineBytes      int
	maxEventDataBytes int
	nonSSEBodyCap     int

	buf        [4096]byte
	r, w       int
	bomChecked bool
	bomBuf     [3]byte
	bomLen     int
	skipNextLF bool
	eof        bool

	lineBuf []byte
	dataBuf []byte

	dataLines   int
	eventType   string
	eventID     string
	hasID       bool
	retry       time.Duration
	hasRetry    bool
	sawSSEField bool
	nonSSEBody  []byte

	byteLimitActive bool
	byteLimitLeft   int64
}

// NewReader creates a bounded WHATWG SSE framer over r.
func NewReader(r io.Reader, cfg Config) *Reader {
	maxLine := cfg.MaxLineBytes
	if maxLine <= 0 {
		maxLine = DefaultMaxLineBytes
	}
	maxEvent := cfg.MaxEventDataBytes
	if maxEvent <= 0 {
		maxEvent = DefaultMaxEventDataBytes
	}
	nonSSECap := cfg.NonSSEBodyCap
	if nonSSECap <= 0 {
		nonSSECap = DefaultNonSSEBodyCap
	}
	return &Reader{
		src:               r,
		maxLineBytes:      maxLine,
		maxEventDataBytes: maxEvent,
		nonSSEBodyCap:     nonSSECap,
		lineBuf:           make([]byte, 0, 256),
		dataBuf:           make([]byte, 0, 256),
	}
}

// SetByteLimit activates a hard cap on all subsequent bytes consumed by the
// framer, including bytes already buffered inside Reader.buf from earlier reads.
func (rd *Reader) SetByteLimit(limit int64) {
	rd.byteLimitActive = true
	rd.byteLimitLeft = limit
}

// BufferedBytes returns the number of unread bytes currently buffered inside the framer.
func (rd *Reader) BufferedBytes() int {
	return rd.w - rd.r
}

// NonSSEBody returns a bounded copy of non-SSE text observed before any valid SSE
// field appeared (used to classify mislabeled text/event-stream error bodies).
func (rd *Reader) NonSSEBody() string {
	return string(rd.nonSSEBody)
}

// SawSSEField reports whether at least one standard SSE field (data, event, id, retry)
// was observed on the stream.
func (rd *Reader) SawSSEField() bool {
	return rd.sawSSEField
}

// Drain reads and discards remaining bytes up to maxBytes (counting bytes already
// buffered inside the framer first). It returns (nil) on clean EOF within cap,
// ErrByteLimitExceeded if more than maxBytes remain, or the underlying read error.
func (rd *Reader) Drain(maxBytes int64) error {
	if rd.eof {
		return nil
	}
	var consumed int64
	if buffered := int64(rd.w - rd.r); buffered > 0 {
		if buffered > maxBytes {
			rd.r += int(maxBytes)
			return ErrByteLimitExceeded
		}
		consumed += buffered
		rd.r = rd.w
	}
	for {
		n, err := rd.src.Read(rd.buf[:])
		if n > 0 {
			consumed += int64(n)
			if consumed > maxBytes {
				return ErrByteLimitExceeded
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				rd.eof = true
				return nil
			}
			return err
		}
	}
}

// Next reads and returns the next complete WHATWG SSE event. On EOF without a
// trailing blank line, any buffered event data is emitted once with
// HadTerminatingBlankLine == false, and the subsequent Next returns io.EOF.
// Non-EOF read errors (including timeouts, cancellations, and byte caps) return
// immediately and never emit a partial buffered frame.
func (rd *Reader) Next() (Event, error) {
	if rd.eof {
		return Event{}, io.EOF
	}
	for {
		line, eof, err := rd.readLine()
		if err != nil {
			return Event{}, err
		}
		if eof {
			rd.eof = true
			if len(line) > 0 {
				if err := rd.processLine(line); err != nil {
					return Event{}, err
				}
			}
			if ev, ok := rd.flushEvent(false); ok {
				return ev, nil
			}
			return Event{}, io.EOF
		}
		if len(line) == 0 {
			if ev, ok := rd.flushEvent(true); ok {
				return ev, nil
			}
			continue
		}
		if err := rd.processLine(line); err != nil {
			return Event{}, err
		}
	}
}

func (rd *Reader) consumeByteBudget(n int64) error {
	if !rd.byteLimitActive || n <= 0 {
		return nil
	}
	rd.byteLimitLeft -= n
	if rd.byteLimitLeft < 0 {
		return ErrByteLimitExceeded
	}
	return nil
}

func (rd *Reader) fill() error {
	rd.r, rd.w = 0, 0
	for {
		n, err := rd.src.Read(rd.buf[:])
		if n > 0 {
			rd.w = n
			if err != nil && errors.Is(err, io.EOF) {
				// Deliver bytes first; next fill will see EOF.
				return nil
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (rd *Reader) stripLeadingBOM() error {
	if rd.bomChecked {
		return nil
	}
	for rd.bomLen < 3 {
		if rd.r == rd.w {
			err := rd.fill()
			if err != nil {
				if errors.Is(err, io.EOF) {
					rd.bomChecked = true
					return nil
				}
				return err
			}
		}
		b := rd.buf[rd.r]
		expected := byte(0xEF)
		if rd.bomLen == 1 {
			expected = 0xBB
		} else if rd.bomLen == 2 {
			expected = 0xBF
		}
		if b != expected {
			// Not a UTF-8 BOM: push back any previously matched BOM prefix bytes.
			if rd.bomLen > 0 {
				if err := rd.appendLineBytes(rd.bomBuf[:rd.bomLen]); err != nil {
					return err
				}
				rd.bomLen = 0
			}
			rd.bomChecked = true
			return nil
		}
		if err := rd.consumeByteBudget(1); err != nil {
			return err
		}
		rd.bomBuf[rd.bomLen] = b
		rd.bomLen++
		rd.r++
	}
	// Matched exact 3-byte UTF-8 BOM once; discard it.
	rd.bomLen = 0
	rd.bomChecked = true
	return nil
}

func (rd *Reader) appendLineBytes(p []byte) error {
	if len(rd.lineBuf)+len(p) > rd.maxLineBytes {
		return ErrLineTooLong
	}
	rd.lineBuf = append(rd.lineBuf, p...)
	return nil
}

func (rd *Reader) readLine() ([]byte, bool, error) {
	rd.lineBuf = rd.lineBuf[:0]
	if !rd.bomChecked {
		if err := rd.stripLeadingBOM(); err != nil {
			return nil, false, err
		}
		if rd.bomLen > 0 {
			// Stream ended with 1-2 bytes that matched a BOM prefix.
			if err := rd.appendLineBytes(rd.bomBuf[:rd.bomLen]); err != nil {
				return nil, false, err
			}
			rd.bomLen = 0
			return rd.lineBuf, true, nil
		}
	}

	for {
		if rd.r == rd.w {
			err := rd.fill()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return rd.lineBuf, true, nil
				}
				return nil, false, err
			}
		}

		if rd.skipNextLF {
			rd.skipNextLF = false
			if rd.buf[rd.r] == '\n' {
				if err := rd.consumeByteBudget(1); err != nil {
					return nil, false, err
				}
				rd.r++
				continue
			}
		}

		chunk := rd.buf[rd.r:rd.w]
		idx := bytes.IndexAny(chunk, "\r\n")
		if idx >= 0 {
			// Consume content + line terminator toward phase byte budget.
			if err := rd.consumeByteBudget(int64(idx + 1)); err != nil {
				return nil, false, err
			}
			if idx > 0 {
				if err := rd.appendLineBytes(chunk[:idx]); err != nil {
					return nil, false, err
				}
			}
			term := chunk[idx]
			rd.r += idx + 1
			if term == '\r' {
				if rd.r < rd.w && rd.buf[rd.r] == '\n' {
					if err := rd.consumeByteBudget(1); err != nil {
						return nil, false, err
					}
					rd.r++
				} else if rd.r == rd.w {
					// Defer LF check across read boundary without blocking on peek.
					rd.skipNextLF = true
				}
			}
			return rd.lineBuf, false, nil
		}

		if err := rd.consumeByteBudget(int64(len(chunk))); err != nil {
			return nil, false, err
		}
		if err := rd.appendLineBytes(chunk); err != nil {
			return nil, false, err
		}
		rd.r = rd.w
	}
}

func (rd *Reader) recordNonSSE(line []byte) {
	if rd.sawSSEField || len(rd.nonSSEBody) >= rd.nonSSEBodyCap {
		return
	}
	if len(rd.nonSSEBody) > 0 {
		rd.nonSSEBody = append(rd.nonSSEBody, '\n')
	}
	rem := rd.nonSSEBodyCap - len(rd.nonSSEBody)
	if rem <= 0 {
		return
	}
	if len(line) > rem {
		line = line[:rem]
	}
	rd.nonSSEBody = append(rd.nonSSEBody, line...)
}

func (rd *Reader) processLine(line []byte) error {
	if len(line) == 0 {
		return nil
	}
	if line[0] == ':' {
		// Comment line; ignored per WHATWG.
		return nil
	}
	var field, value []byte
	if idx := bytes.IndexByte(line, ':'); idx >= 0 {
		field = line[:idx]
		value = line[idx+1:]
		// Strip at most one leading U+0020 space.
		if len(value) > 0 && value[0] == ' ' {
			value = value[1:]
		}
	} else {
		field = line
	}

	switch string(field) {
	case "data":
		rd.sawSSEField = true
		extra := len(value)
		if rd.dataLines > 0 {
			extra++
		}
		if len(rd.dataBuf)+extra > rd.maxEventDataBytes {
			return ErrEventTooLarge
		}
		if rd.dataLines > 0 {
			rd.dataBuf = append(rd.dataBuf, '\n')
		}
		rd.dataBuf = append(rd.dataBuf, value...)
		rd.dataLines++
	case "event":
		rd.sawSSEField = true
		rd.eventType = string(value)
	case "id":
		rd.sawSSEField = true
		if !bytes.ContainsRune(value, 0) {
			rd.eventID = string(value)
			rd.hasID = true
		}
	case "retry":
		rd.sawSSEField = true
		if len(value) > 0 && isASCIIDigits(value) {
			if ms, err := strconv.ParseInt(string(value), 10, 64); err == nil && ms >= 0 {
				rd.retry = time.Duration(ms) * time.Millisecond
				rd.hasRetry = true
			}
		}
	default:
		// Unknown field: ignore per WHATWG, but retain bounded snippet if no SSE
		// fields have been observed yet (for mislabeled SSE body classification).
		rd.recordNonSSE(line)
	}
	return nil
}

func (rd *Reader) flushEvent(hadBlankLine bool) (Event, bool) {
	defer func() {
		rd.dataBuf = rd.dataBuf[:0]
		rd.dataLines = 0
		rd.eventType = ""
	}()
	if len(rd.dataBuf) == 0 {
		return Event{}, false
	}
	ev := Event{
		Type:                    rd.eventType,
		Data:                    string(rd.dataBuf),
		ID:                      rd.eventID,
		HasID:                   rd.hasID,
		Retry:                   rd.retry,
		HasRetry:                rd.hasRetry,
		HadTerminatingBlankLine: hadBlankLine,
	}
	return ev, true
}

func isASCIIDigits(p []byte) bool {
	for _, b := range p {
		if b < '0' || b > '9' {
			return false
		}
	}
	return true
}
