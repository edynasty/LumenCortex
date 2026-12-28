package window

import (
	"encoding/json"
	"slices"
	"strings"
)

// Shake returns a projection of older tool receipts, never editing the source
// rows, their call arguments or attachments. before is an atomic group start.
func Shake(rows []Entry, before int64) ([]Entry, bool) {
	return ShakeRange(rows, 0, before)
}

// ShakeRange limits reversible projections to receipts actually seen in an
// answered window. Both ends are complete-group boundaries, or outside rows.
func ShakeRange(rows []Entry, from, before int64) ([]Entry, bool) {
	out := rows
	changed := false
	for i, row := range rows {
		if row.Seq >= before {
			break
		}
		if row.Seq < from {
			continue
		}
		m := row.Msg
		if row.shaken || m.Role != "tool" || m.Origin != "" || len(m.Images) != 0 || len(m.Content) < 128 || m.Content == WithheldContent {
			continue
		}
		text := receiptMetadata(m.Content)
		if len(text) >= len(m.Content) || Estimate(text) >= Estimate(m.Content) {
			continue
		}
		if !changed {
			out, changed = slices.Clone(rows), true
		}
		out[i].Msg.Content = text
		out[i].shaken = true
	}
	return out, changed
}

// Only scalar locators and status fields survive. In particular stdout/stderr
// may contain a large preview alongside the read_output handle in middle.
func receiptMetadata(content string) string {
	meta := map[string]any{"omittedBytes": len(content)}
	var fields map[string]json.RawMessage
	if strings.HasPrefix(strings.TrimSpace(content), "{") && json.Unmarshal([]byte(content), &fields) == nil {
		for _, key := range []string{"path", "line", "startLine", "endLine", "from", "to", "offset", "limit", "totalLines", "bytes", "truncated", "exitCode", "cancelled", "timedOut", "jobId", "state", "outputId", "outputRef", "handle", "kept"} {
			v := fields[key]
			if len(v) > 0 && len(v) <= 512 && v[0] != '{' && v[0] != '[' {
				meta[key] = v
			}
		}
		for _, stream := range []string{"stdout", "stderr"} {
			var output struct {
				Middle *struct {
					Handle string `json:"handle"`
					From   *int64 `json:"from,omitempty"`
					To     *int64 `json:"to,omitempty"`
				} `json:"middle"`
			}
			if json.Unmarshal(fields[stream], &output) == nil && output.Middle != nil && output.Middle.Handle != "" && len(output.Middle.Handle) <= 512 {
				meta[stream] = output
			}
		}
	}
	raw, _ := json.Marshal(meta)
	return string(raw)
}
