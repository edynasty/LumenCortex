package sse

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestResidentLineOwnershipAcrossReads(t *testing.T) {
	large := strings.Repeat("界abc", 1200)
	input := "\xef\xbb\xbfevent: first\r\nid: saved\nretry: 120\ndata: alpha\n\n" +
		"data: " + large + "\r\ndata: tail\r\n\r\nevent: last\ndata: omega"
	want := []Event{
		{Type: "first", ID: "saved", HasID: true, Retry: 120 * time.Millisecond, HasRetry: true, Data: "alpha", HadTerminatingBlankLine: true},
		{ID: "saved", HasID: true, Retry: 120 * time.Millisecond, HasRetry: true, Data: large + "\ntail", HadTerminatingBlankLine: true},
		{Type: "last", ID: "saved", HasID: true, Retry: 120 * time.Millisecond, HasRetry: true, Data: "omega"},
	}
	for _, tc := range []struct {
		name string
		src  io.Reader
	}{
		{"resident-and-mixed", strings.NewReader(input)},
		{"one-byte-fragments", &oneByteReader{data: []byte(input)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rd := NewReader(tc.src, Config{})
			var got []Event
			for i := range want {
				e, err := rd.Next()
				if err != nil {
					t.Fatalf("event %d: %v", i, err)
				}
				got = append(got, e)
			}
			if _, err := rd.Next(); !errors.Is(err, io.EOF) {
				t.Fatalf("termination: %v", err)
			}
			// Retain every returned Event across buffer replacement and
			// dataBuf reuse. No borrowed line bytes may escape Next.
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("event %d changed across reads", i)
				}
			}
		})
	}
	rd := NewReader(strings.NewReader("\xef\xbbX\n\ndata: ok\n\n"), Config{})
	if ev, err := rd.Next(); err != nil || ev.Data != "ok" || rd.NonSSEBody() != "\xef\xbbX" {
		t.Fatalf("non-BOM prefix: %+v %v %q", ev, err, rd.NonSSEBody())
	}
}

func TestResidentLineExactLimits(t *testing.T) {
	for _, newReader := range []func(string) io.Reader{
		func(s string) io.Reader { return strings.NewReader(s) },
		func(s string) io.Reader { return &oneByteReader{data: []byte(s)} },
	} {
		const line = "data: 1234567890"
		const ending = "\r\n\r\n"
		cfg := Config{MaxLineBytes: len(line)}
		input := line + ending
		rd := NewReader(newReader(input), cfg)
		rd.SetByteLimit(int64(len(input)))
		if ev, err := rd.Next(); err != nil || ev.Data != "1234567890" || !ev.HadTerminatingBlankLine {
			t.Fatalf("exact limit: %+v %v", ev, err)
		}
		rd = NewReader(newReader(line+"1"+ending), cfg)
		if _, err := rd.Next(); !errors.Is(err, ErrLineTooLong) {
			t.Fatalf("over line limit: %v", err)
		}
		rd = NewReader(newReader(input), cfg)
		rd.SetByteLimit(int64(len(line) - 1))
		if _, err := rd.Next(); !errors.Is(err, ErrByteLimitExceeded) {
			t.Fatalf("over byte budget: %v", err)
		}
	}
}
