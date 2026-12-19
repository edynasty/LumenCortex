package terminal

import (
	"io"
	"testing"
)

// shortWriteFile is a terminalFile stub whose Write accepts only part of the batch.
type shortWriteFile struct{ limit int }

func (s *shortWriteFile) Read(p []byte) (int, error)   { return 0, io.EOF }
func (s *shortWriteFile) Close() error                 { return nil }
func (s *shortWriteFile) SetSize(cols, rows int) error { return nil }
func (s *shortWriteFile) Write(p []byte) (int, error) {
	if len(p) > s.limit {
		return s.limit, nil // short write, no error: outcome unknowable
	}
	return len(p), nil
}

// TestP4WP1ShortWriteSealsSequence proves a short write seals the input sequence as ambiguous:
// the accepted batch is never presumed delivered, the seal sticks across the control generation,
// and no further sequence advances.
func TestP4WP1ShortWriteSealsSequence(t *testing.T) {
	term := &Terminal{
		ptmx:      &shortWriteFile{limit: 2},
		state:     StateRunning,
		observers: map[string]*Observer{},
	}
	term.controller = "obs-1"
	term.ctrlGeneration = 7
	term.inputNext = 1
	n, err := term.Write("obs-1", 7, 1, []byte("abcdef"))
	if err != ErrAmbiguous || n != 0 {
		t.Fatalf("short write = n%d %v, want ambiguous", n, err)
	}
	// Sealed: the next sequence — correct or not — never writes again.
	if _, err := term.Write("obs-1", 7, 2, []byte("xy")); err != ErrSequenceSealed {
		t.Fatalf("post-seal write = %v, want sealed", err)
	}
	if !term.inputSealed {
		t.Fatal("seal not recorded")
	}
	_, _, next := term.ControllerState()
	if next != 1 {
		t.Fatalf("sequence advanced past ambiguous write: %d", next)
	}
}

// TestP4WP1RingWrapByteExact proves exact byte fidelity of the in-memory ring across the wrap
// boundary, including non-UTF8 content, and the ±1 offset acceptance/refusal edges.
func TestP4WP1RingWrapByteExact(t *testing.T) {
	r := newRing(16)
	// Fill, then wrap: 10 + 10 bytes through a 16-byte ring.
	first := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	r.write(first)
	second := []byte{0xff, 0xfe, 0x80, 'a', 'b', 'c', 'd', 'e', 'f', 'g'}
	r.write(second)
	// Window holds the last 16 bytes: offsets 4..19.
	got := r.read(4, 20)
	want := append(first[4:], second...)
	if len(got) != len(want) {
		t.Fatalf("len %d want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("byte %d = %x want %x", i, got[i], want[i])
		}
	}
	// Boundary edges: first-1 refused, first exact accepted, next exact accepted (empty), next+1 refused.
	if out := r.read(3, 20); out != nil {
		t.Fatalf("evicted offset readable: %v", out)
	}
	if out := r.read(4, 5); len(out) != 1 {
		t.Fatalf("exact first offset: %v", out)
	}
	if out := r.read(20, 20); len(out) != 0 {
		t.Fatalf("exact next offset should be empty: %v", out)
	}
	if out := r.read(21, 22); out != nil {
		t.Fatalf("future offset readable: %v", out)
	}
}
