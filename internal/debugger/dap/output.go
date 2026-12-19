package dap

import (
	"errors"
	"sync"
)

const (
	outputCapacity = 256 << 10
	outputFrame    = 32 << 10 // leaves room for base64 and the envelope
)

var ErrFutureOffset = errors.New("DAP output offset is beyond the current tail")

// Output is a live-only, byte-addressed ring shared by a session's transports.
// Readers keep only their own offset; neither delivery nor a slow reader can
// block the adapter's response and control-event processing.
type Output struct {
	mu      sync.Mutex
	buf     []byte
	next    uint64
	end     string
	changed chan struct{}
}

type OutputFrame struct {
	Kind, State        string
	Offset, NextOffset uint64
	Data               []byte
}

func (o *Output) offsets() (uint64, uint64) {
	return o.next - min(o.next, outputCapacity), o.next
}

func (o *Output) Offsets() (uint64, uint64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.offsets()
}

func (o *Output) signal() {
	if o.changed != nil {
		close(o.changed)
		o.changed = nil
	}
}

// Wake invalidates a pending read on a change of control epoch.
func (o *Output) Wake() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.signal()
}

func (o *Output) append(text string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.end != "" || text == "" {
		return false
	}
	if o.buf == nil {
		o.buf = make([]byte, outputCapacity)
	}
	first, _ := o.offsets()
	o.next += uint64(len(text))
	text = text[max(0, len(text)-outputCapacity):]
	pos := (o.next - uint64(len(text))) % outputCapacity
	n := copy(o.buf[pos:], text)
	copy(o.buf, text[n:])
	o.signal()
	now, _ := o.offsets()
	return first != now
}

// End seals the tail once. A later transport close must not hide a target
// termination or turn an adapter loss into a clean shutdown.
func (o *Output) End(state string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.end == "" {
		o.end = state
		o.signal()
	}
}

// Read returns either one immutable frame or the channel that wakes the
// caller to recheck its authorization and read again.
func (o *Output) Read(offset uint64) (OutputFrame, <-chan struct{}, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	first, next := o.offsets()
	f := OutputFrame{Offset: offset, NextOffset: offset}
	switch {
	case offset > next:
		return OutputFrame{}, nil, ErrFutureOffset
	case offset < first:
		f.Kind, f.NextOffset = "gap", first
	case offset < next:
		f.Kind = "data"
		f.Data = make([]byte, min(next-offset, outputFrame))
		n := copy(f.Data, o.buf[offset%outputCapacity:])
		copy(f.Data[n:], o.buf)
		f.NextOffset += uint64(len(f.Data))
	case o.end != "":
		f.Kind, f.State = "end", o.end
	default:
		if o.changed == nil {
			o.changed = make(chan struct{})
		}
		return OutputFrame{}, o.changed, nil
	}
	return f, nil, nil
}
