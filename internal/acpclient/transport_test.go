package acpclient

import (
	"bufio"
	"strings"
	"testing"
)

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
