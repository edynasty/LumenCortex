// Package window holds the deterministic token estimator and contiguous suffix request-window builder.
package window

import (
	"encoding/json"
	"math/bits"
	"slices"

	"github.com/edynasty/LumenCortex/protocol"
)

// EstimateBytes estimates UTF-8/JSON in twelfths of a token. Ordinary ASCII
// letters and spaces cost 4, punctuation and digits 7, other bytes 6. A long
// opaque printable run (encoded assets, minified code) costs 9 per byte.
func EstimateBytes(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	var weight, run, block int
	var alphabet [2]uint64
	dense := false
	for _, c := range b {
		// Estimate receives JSON, often nested in a tool string. Quoting and
		// escape boundaries separate fields, source lines and markup; they
		// must not join short values into one artificial high-entropy run.
		if c < '!' || c > '~' || c == '"' || c == '\\' {
			if c == ' ' {
				weight += 4
			} else if c < 0x80 {
				weight += 7
			} else {
				weight += 6
			}
			run, block, dense = 0, 0, false
			continue
		}
		w := 7
		if dense {
			w = 9
		} else if c|0x20 >= 'a' && c|0x20 <= 'z' {
			w = 4
		}
		weight += w
		block += w
		run++
		// Sample the latter half so a JSON field name before repeated
		// padding cannot make that highly compressible value look random.
		if run == 33 {
			alphabet = [2]uint64{}
		}
		if run >= 33 {
			alphabet[c>>6] |= 1 << (c & 63)
		}
		if run == 64 {
			// Re-evaluate each block. A dense header must not inflate a
			// long stretch of repetitive padding that follows it.
			dense = bits.OnesCount64(alphabet[0])+bits.OnesCount64(alphabet[1]) >= 10
			if dense {
				weight += 9*run - block
			}
			run, block = 0, 0
		}
	}
	return (weight+11)/12 + 4
}

// ReserveTokensForBytes bounds any estimate of at most n bytes, including
// runs that cross the dense threshold. No other ASCII costs more than 7/12.
func ReserveTokensForBytes(n int) int {
	if n <= 0 {
		return 0
	}
	if n < 64 {
		return (7*n+11)/12 + 4
	}
	return n - n/4 + 4
}

// Estimate counts message images by their canvas, not the base64 transport representation.
// All other fields are estimated from their JSON encoding via EstimateBytes.
//
// json.Marshal of a protocol.Message only fails when a ToolCall.Arguments value is not valid JSON.
// Messages and message slices are then estimated with each invalid Arguments replaced by its
// JSON-quoted text, so the estimate stays deterministic. Any other value that cannot be encoded
// estimates as 0.
func Estimate(v any) int {
	var vision int
	switch m := v.(type) {
	case protocol.Message:
		if len(m.Images) != 0 {
			vision = attachmentTokens(m)
			m.Images = nil
			v = m
		}
	case []protocol.Message:
		var text []protocol.Message
		for i := range m {
			if len(m[i].Images) == 0 {
				continue
			}
			if text == nil {
				text = slices.Clone(m)
				v = text
			}
			vision += attachmentTokens(m[i])
			text[i].Images = nil
		}
	}
	b, err := json.Marshal(v)
	if err != nil {
		switch m := v.(type) {
		case protocol.Message:
			b, err = json.Marshal(sanitize(m))
		case []protocol.Message:
			out := make([]protocol.Message, len(m))
			for i := range m {
				out[i] = sanitize(m[i])
			}
			b, err = json.Marshal(out)
		}
		if err != nil {
			return 0
		}
	}
	return EstimateBytes(b) + vision
}

// A tool image also pays for its source label in the synthetic user block.
func attachmentTokens(m protocol.Message) int {
	if m.Role == "tool" {
		return Estimate(protocol.ToolImageMessage(m.Name, m.ToolCallID, m.Images))
	}
	total := 0
	for _, img := range m.Images {
		total += ImageTokens(img.BudgetDimensions())
	}
	return total
}

// ImageTokens prices a validated canvas before a local file needs base64 encoding.
func ImageTokens(w, h int) int {
	// Round both axes up, don't assume provider downscaling, and leave room
	// for image framing plus 512 tokens per 512x512 tile (about 350 at 750 px/token).
	const tile = 512
	return 128 + 512*((w+tile-1)/tile)*((h+tile-1)/tile)
}

func sanitize(m protocol.Message) protocol.Message {
	if len(m.ToolCalls) == 0 {
		return m
	}
	calls := make([]protocol.ToolCall, len(m.ToolCalls))
	for i, call := range m.ToolCalls {
		calls[i] = call
		if len(call.Arguments) > 0 && !json.Valid(call.Arguments) {
			calls[i].Arguments, _ = json.Marshal(string(call.Arguments))
		}
	}
	m.ToolCalls = calls
	return m
}
