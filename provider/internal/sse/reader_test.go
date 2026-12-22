package sse

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

type oneByteReader struct {
	data []byte
	pos  int
}

func (r *oneByteReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	p[0] = r.data[r.pos]
	r.pos++
	return 1, nil
}

// Return the terminal error with the last bytes, then EOF on subsequent reads.
type finalRead struct {
	*strings.Reader
	err error
}

func (r finalRead) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 && r.Len() == 0 {
		return n, r.err
	}
	return n, err
}

func TestSSEReaderTerminalErrorWithData(t *testing.T) {
	const payload = "data: complete\n\ndata: [DONE]\n"
	for _, terminal := range []error{io.ErrUnexpectedEOF, io.EOF} {
		rd := NewReader(finalRead{strings.NewReader(payload), terminal}, Config{})
		if ev, err := rd.Next(); err != nil || ev.Data != "complete" || !ev.HadTerminatingBlankLine {
			t.Fatalf("lost complete frame before %v: %+v, %v", terminal, ev, err)
		}
		ev, err := rd.Next()
		if terminal == io.EOF {
			if err != nil || ev.Data != "[DONE]" || ev.HadTerminatingBlankLine {
				t.Fatalf("clean EOF lost final frame: %+v, %v", ev, err)
			}
		} else if !errors.Is(err, terminal) || ev.Data != "" {
			t.Fatalf("truncated terminal frame dispatched: %+v, %v", ev, err)
		}
	}
	rd := NewReader(finalRead{strings.NewReader("data: [DONE]\n\n:tail"), io.ErrUnexpectedEOF}, Config{})
	if ev, err := rd.Next(); err != nil || ev.Data != "[DONE]" {
		t.Fatalf("complete terminator: %+v, %v", ev, err)
	}
	if err := rd.Drain(5); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("drain hid a buffered transport error: %v", err)
	}
}

func TestSSEReaderConformance(t *testing.T) {
	t.Run("SSE-01_UTF8_BOM_stripped_once", func(t *testing.T) {
		input := "\xEF\xBB\xBFdata: {\"a\":1}\n\ndata: \xEF\xBB\xBFkept\n\n"
		rd := NewReader(strings.NewReader(input), Config{})
		ev1, err := rd.Next()
		if err != nil {
			t.Fatalf("ev1 err=%v", err)
		}
		if ev1.Data != `{"a":1}` || !ev1.HadTerminatingBlankLine {
			t.Fatalf("ev1=%+v", ev1)
		}
		ev2, err := rd.Next()
		if err != nil {
			t.Fatalf("ev2 err=%v", err)
		}
		if ev2.Data != "\xEF\xBB\xBFkept" {
			t.Fatalf("second BOM inside payload was not preserved: %q", ev2.Data)
		}
		if _, err := rd.Next(); !errors.Is(err, io.EOF) {
			t.Fatalf("expected EOF, got %v", err)
		}
	})

	t.Run("SSE-02_LF_CRLF_lone_CR_and_split_CR_LF", func(t *testing.T) {
		input := "data: line1\ndata: line2\r\ndata: line3\r\r\ndata: second\r\r"
		rd := NewReader(&oneByteReader{data: []byte(input)}, Config{})
		ev1, err := rd.Next()
		if err != nil {
			t.Fatalf("ev1 err=%v", err)
		}
		if ev1.Data != "line1\nline2\nline3" || !ev1.HadTerminatingBlankLine {
			t.Fatalf("ev1=%+v, want 3 joined lines", ev1)
		}
		ev2, err := rd.Next()
		if err != nil {
			t.Fatalf("ev2 err=%v", err)
		}
		if ev2.Data != "second" || !ev2.HadTerminatingBlankLine {
			t.Fatalf("ev2=%+v", ev2)
		}
		if _, err := rd.Next(); !errors.Is(err, io.EOF) {
			t.Fatalf("expected EOF, got %v", err)
		}
	})

	t.Run("SSE-03_multiline_data_joined_by_LF", func(t *testing.T) {
		input := "data: {\"choices\":[\ndata: {\"delta\":{\"content\":\"hi\"}}]}\n\n"
		rd := NewReader(strings.NewReader(input), Config{})
		ev, err := rd.Next()
		if err != nil {
			t.Fatal(err)
		}
		want := "{\"choices\":[\n{\"delta\":{\"content\":\"hi\"}}]}"
		if ev.Data != want {
			t.Fatalf("Data=%q, want %q", ev.Data, want)
		}
	})

	t.Run("SSE-04_single_leading_space_stripped_tab_and_extra_space_preserved", func(t *testing.T) {
		input := "data:  two_leading_spaces\n\ndata: \tleading_tab\n\n"
		rd := NewReader(strings.NewReader(input), Config{})
		ev1, err := rd.Next()
		if err != nil {
			t.Fatal(err)
		}
		if ev1.Data != " two_leading_spaces" {
			t.Fatalf("ev1.Data=%q, want single leading space", ev1.Data)
		}
		ev2, err := rd.Next()
		if err != nil {
			t.Fatal(err)
		}
		if ev2.Data != "\tleading_tab" {
			t.Fatalf("ev2.Data=%q, want preserved leading tab", ev2.Data)
		}
	})

	t.Run("SSE-05_comments_and_unknown_fields_ignored", func(t *testing.T) {
		input := ": keep-alive\nevent: message_delta\nfoo: bar\ndata: {}\n\n"
		rd := NewReader(strings.NewReader(input), Config{})
		ev, err := rd.Next()
		if err != nil {
			t.Fatal(err)
		}
		if ev.Type != "message_delta" || ev.Data != "{}" {
			t.Fatalf("ev=%+v", ev)
		}
	})

	t.Run("SSE-06_comment_only_and_blank_lines_dispatch_zero_events", func(t *testing.T) {
		rd := NewReader(strings.NewReader(": ping\n\n\n"), Config{})
		if ev, err := rd.Next(); !errors.Is(err, io.EOF) {
			t.Fatalf("expected EOF with zero events, got ev=%+v err=%v", ev, err)
		}
	})

	t.Run("SSE-07_id_and_retry_validation", func(t *testing.T) {
		input := "id: evt-1\nretry: 1500\ndata: ok\n\nid: bad\x00id\nretry: 12ms\ndata: ok2\n\n"
		rd := NewReader(strings.NewReader(input), Config{})
		ev1, err := rd.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ev1.HasID || ev1.ID != "evt-1" || !ev1.HasRetry || ev1.Retry != 1500*time.Millisecond {
			t.Fatalf("ev1=%+v", ev1)
		}
		ev2, err := rd.Next()
		if err != nil {
			t.Fatal(err)
		}
		// NUL id and non-digit retry ignored; last valid id/retry retained.
		if ev2.ID != "evt-1" || ev2.Retry != 1500*time.Millisecond {
			t.Fatalf("ev2=%+v, invalid id/retry should be ignored", ev2)
		}
	})

	t.Run("SSE-08_EOF_without_trailing_blank_line", func(t *testing.T) {
		rd := NewReader(strings.NewReader("data: [DONE]"), Config{})
		ev, err := rd.Next()
		if err != nil {
			t.Fatal(err)
		}
		if ev.Data != "[DONE]" || ev.HadTerminatingBlankLine {
			t.Fatalf("ev=%+v", ev)
		}
		if _, err := rd.Next(); !errors.Is(err, io.EOF) {
			t.Fatalf("expected EOF on second call, got %v", err)
		}
	})

	t.Run("SSE-09_read_time_line_length_cap", func(t *testing.T) {
		longLine := "data: " + strings.Repeat("x", 1024) + "\n\n"
		rd := NewReader(strings.NewReader(longLine), Config{MaxLineBytes: 128})
		if _, err := rd.Next(); !errors.Is(err, ErrLineTooLong) {
			t.Fatalf("expected ErrLineTooLong, got %v", err)
		}
	})

	t.Run("SSE-10_multiline_event_size_cap", func(t *testing.T) {
		var sb strings.Builder
		for range 10 {
			sb.WriteString("data: " + strings.Repeat("a", 20) + "\n")
		}
		sb.WriteString("\n")
		rd := NewReader(strings.NewReader(sb.String()), Config{MaxLineBytes: 128, MaxEventDataBytes: 100})
		if _, err := rd.Next(); !errors.Is(err, ErrEventTooLarge) {
			t.Fatalf("expected ErrEventTooLarge, got %v", err)
		}
	})

	t.Run("phase_byte_limit_and_drain_count_framer_buffered_bytes", func(t *testing.T) {
		// Entire payload arrives in one buffer read; post-first-event bytes are already buffered.
		payload := "data: first\n\n" + strings.Repeat(": pad\n", 100)
		rd := NewReader(strings.NewReader(payload), Config{})
		ev, err := rd.Next()
		if err != nil || ev.Data != "first" {
			t.Fatalf("first ev=%+v err=%v", ev, err)
		}
		if rd.BufferedBytes() == 0 {
			t.Fatalf("expected remaining bytes to already be buffered in framer")
		}
		if err := rd.Drain(64); !errors.Is(err, ErrByteLimitExceeded) {
			t.Fatalf("expected ErrByteLimitExceeded counting buffered bytes, got %v", err)
		}

		// Also verify SetByteLimit counts buffered bytes during Phase 1 Next() reads.
		rd2 := NewReader(strings.NewReader(payload), Config{})
		if _, err := rd2.Next(); err != nil {
			t.Fatal(err)
		}
		rd2.SetByteLimit(64)
		if _, err := rd2.Next(); !errors.Is(err, ErrByteLimitExceeded) {
			t.Fatalf("expected ErrByteLimitExceeded from SetByteLimit, got %v", err)
		}
	})

	t.Run("mislabeled_non_SSE_body_captured_bounded", func(t *testing.T) {
		rd := NewReader(strings.NewReader("<html>502 Bad Gateway</html>"), Config{})
		if _, err := rd.Next(); !errors.Is(err, io.EOF) {
			t.Fatalf("expected EOF, got %v", err)
		}
		if rd.SawSSEField() || rd.NonSSEBody() != "<html>502 Bad Gateway</html>" {
			t.Fatalf("sawSSE=%v nonSSE=%q", rd.SawSSEField(), rd.NonSSEBody())
		}
	})
}

func BenchmarkSSEReader(b *testing.B) {
	var singleBuf, multiBuf bytes.Buffer
	for range 10000 {
		singleBuf.WriteString("data: {\"id\":\"chatcmpl-1\",\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
		multiBuf.WriteString("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\ndata: \"delta\":{\"text\":\"hi\"}}\n\n")
	}
	singleData := singleBuf.Bytes()
	multiData := multiBuf.Bytes()

	b.Run("single_line_10k", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			rd := NewReader(bytes.NewReader(singleData), Config{})
			count := 0
			for {
				_, err := rd.Next()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					b.Fatal(err)
				}
				count++
			}
			if count != 10000 {
				b.Fatalf("count=%d", count)
			}
		}
	})

	b.Run("multiline_10k", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			rd := NewReader(bytes.NewReader(multiData), Config{})
			count := 0
			for {
				_, err := rd.Next()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					b.Fatal(err)
				}
				count++
			}
			if count != 10000 {
				b.Fatalf("count=%d", count)
			}
		}
	})
}
