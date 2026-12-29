package acpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestPeerExitBoundsDribblingStdout(t *testing.T) {
	for _, cancelEarly := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			stdout, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer stdout.Close()
			defer writer.Close()
			output := &peerOutput{pipe: stdout}
			peer, disconnect := context.WithCancel(t.Context())
			defer disconnect()
			drained := make(chan struct{})
			started := time.Now()
			go func() { output.drain(peer.Done()); close(drained) }()
			synctest.Wait()
			// The inherited writer stays open. Give each physical read another
			// byte (never a newline) before the stall detector can trip.
			var b [1]byte
			for time.Since(started) <= 5*time.Second {
				if cancelEarly && time.Since(started) == 100*time.Millisecond {
					disconnect()
					synctest.Wait()
				}
				select {
				case <-drained:
					elapsed := time.Since(started)
					if cancelEarly && elapsed != 100*time.Millisecond || !cancelEarly && elapsed < 3*time.Second {
						t.Fatalf("cancel=%t drain time=%v", cancelEarly, elapsed)
					}
					if _, err := output.Read(b[:]); !errors.Is(err, os.ErrClosed) {
						t.Fatalf("pipe still readable: %v", err)
					}
					return
				default:
				}
				if _, err := writer.WriteString("x"); err != nil {
					t.Fatal(err)
				}
				if _, err := output.Read(b[:]); err != nil {
					t.Fatal(err)
				}
				time.Sleep(50 * time.Millisecond)
				synctest.Wait()
			}
			t.Fatal("detached stdout kept teardown alive")
		})
	}
}

func TestFragmentedStateProjectionAndCatalogLimit(t *testing.T) {
	const start = `{"params":{"update":{"content":{"sessionUpdate":"current_mode_update","currentModeId":"private"},"configOptions":[`
	const end = `],"sessionUpdate":"config_option_update"},"sessionId":"bound"},"id":null,"method":"session/update","jsonrpc":"2.0"}` + "\n"
	for _, length := range []int{maxCatalogBytes, maxCatalogBytes + 1} {
		input := start + modes + strings.Repeat(" ", length-2-len(modes)) + end
		line, size, err := readFrame(bufio.NewReaderSize(strings.NewReader(input), 4096), false)
		if length > maxCatalogBytes {
			if err != ErrProtocol {
				t.Fatalf("oversize configuration survived replay projection: %v", err)
			}
			continue
		}
		var f frame
		if err != nil || size != len(input) || json.Unmarshal(line, &f) != nil || strings.Contains(string(f.Params), "private") {
			t.Fatalf("projection bytes=%d err=%v", size, err)
		}
		c := client{transport: &transport{}, info: Info{SessionID: "bound"}}
		if !c.queueState(f.Params) {
			t.Fatal("rejected in-budget catalog")
		}
		if _, err := c.applyPending(""); err != nil || len(c.info.ConfigOptions) != 1 || c.info.ConfigOptions[0].CurrentValue != "edit" {
			t.Fatalf("wrong projected state: %+v, err=%v", c.info, err)
		}
	}
}

func TestParkedInvalidModeCannotBeConsumedByProbe(t *testing.T) {
	s := Session{c: client{transport: &transport{}, info: Info{SessionID: "bound"}}}
	for _, raw := range []string{
		`{"sessionId":"bound","update":{"sessionUpdate":"config_option_update","configOptions":[` + modes + `]}}`,
		`{"sessionId":"bound","update":{"sessionUpdate":"current_mode_update","currentModeId":"unknown"}}`,
	} {
		if !s.c.queueState([]byte(raw)) {
			t.Fatal("failed to enqueue push")
		}
	}
	if got := s.Info(); got.ConfigOptions != nil {
		t.Fatalf("snapshot drained pending state: %+v", got)
	}
	for range 2 {
		if info, err := s.Inspect(); err != ErrSetup || info.ConfigOptions != nil {
			t.Fatalf("invalid parked mode published a catalog: %+v, err=%v", info, err)
		}
	}
	if err := s.Turn(t.Context(), nil, nil, nil, Callbacks{}); err != ErrSetup {
		t.Fatalf("parked invalid mode bypassed setup: %v", err)
	}
}

func TestReplayRejectsMalformedSkippedParams(t *testing.T) {
	const chunk = 32 << 10
	const start = `{"jsonrpc":"2.0","method":"session/update","params":{"text":"`
	prefix := start + strings.Repeat("x", chunk-1-len(start))
	for _, tc := range []struct{ name, tail string }{
		{"invalid UTF-8", "xx\xff\""},
		{"broken split rune", "\xe4\xb8x\""},
		{"overlong rune", "\xc0\x80\""},
		{"raw control", "x\t\""},
		{"invalid escape", `\q"`},
		{"invalid unicode escape", `\u23xz"`},
		{"missing colon", `","next" true`},
		{"missing comma", `" "next":true`},
		{"trailing comma", `","next":[true,]`},
		{"wrong delimiter", `","next":[true}`},
		{"bad literal", `","next":nul`},
		{"leading zero", `","next":01`},
		{"missing fraction", `","next":-1.`},
		{"missing exponent", `","next":1e+`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := prefix + tc.tail + "}}\n"
			if _, _, err := readFrame(bufio.NewReaderSize(strings.NewReader(input), chunk), false); err != ErrProtocol {
				t.Fatalf("malformed replay accepted: err=%v", err)
			}
		})
	}
}

func TestReplayValidatesAcrossFragmentsWithoutLosingEnvelope(t *testing.T) {
	const chunk = 32 << 10
	const start = `{"jsonrpc":"2.0","params":`
	const text = `[{"text":"`
	const end = `,"method":"session/update","id":9007199254740993}` + "\n"
	const next = `{"jsonrpc":"2.0","id":1,"result":{}}` + "\n"
	prefix := start + text + strings.Repeat("x", chunk-1-len(start+text))
	for _, split := range []string{"界", "\U00020000", "\uFFFD", `\u0041`, `\"`} {
		input := prefix + split + `"}, true, false, null, -0.25E+3, {}, []]` + end
		for _, prompting := range []bool{false, true} {
			r := bufio.NewReaderSize(strings.NewReader(input+next), chunk)
			line, size, err := readFrame(r, prompting)
			want := start + "{}" + end
			if prompting {
				want = input
			}
			if err != nil || size != len(input) || string(line) != want {
				t.Fatalf("split=%q prompting=%t: bytes=%d retained=%d err=%v", split, prompting, size, len(line), err)
			}
			if line, _, err := readFrame(r, false); err != nil || string(line) != next {
				t.Fatalf("lost following response: %q err=%v", line, err)
			}
		}
	}
}
