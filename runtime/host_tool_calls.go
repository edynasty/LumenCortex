package runtime

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/protocol"
)

// MaxHostToolTarget bounds HostToolCall.Target.
const MaxHostToolTarget = 240

// toolTargetKeys are the arguments that say what a call acts on, the most telling first: a search is told
// by its query, not by the directory it looked in.
var toolTargetKeys = [...]string{
	"command", "query", "pattern", "path", "url", "goal", "objective", "symbol", "expression", "code", "text", "name", "id",
}

// toolTarget is what one call acts on, for a person reading a transcript: one line of its arguments,
// masked like an event payload, and how many further files a batch names. "" when nothing tells.
func toolTarget(raw json.RawMessage) (target string, more int) {
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil {
		return "", 0
	}
	for _, batch := range [...]string{"files", "patches"} {
		var files []struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(args[batch], &files) == nil && len(files) > 0 {
			return targetLine(files[0].Path), len(files) - 1
		}
	}
	for _, key := range toolTargetKeys {
		var value string
		if json.Unmarshal(args[key], &value) == nil {
			if line := targetLine(value); line != "" {
				return line, 0
			}
		}
	}
	return "", 0
}

// targetLine is the first line of text that says something. The whole text is masked first: a secret may
// start on this line and end on another.
func targetLine(text string) string {
	text = strings.TrimSpace(diag.MaskEventText(text))
	line, rest, _ := strings.Cut(text, "\n")
	line = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, line))
	const mark = "…"
	if len(line) <= MaxHostToolTarget-len(mark) {
		if strings.TrimSpace(rest) != "" {
			line += mark
		}
		return line
	}
	n := MaxHostToolTarget - len(mark)
	for !utf8.RuneStart(line[n]) {
		n--
	}
	return line[:n] + mark
}

// Outcomes of a tool result (hostapi.ToolOutcome).
const (
	hostToolOK         = "ok"
	hostToolFailed     = "failed"
	hostToolBackground = "background"
)

// toolOutcome reads how a call ended from the row it stored. A call that was refused or interrupted says
// so in the row's origin, whatever its text; any other in its result: an error, an MCP failure, a
// command's exit status, or a command that went on as a job. Only the first JSON value counts; hook
// advice may follow it.
func toolOutcome(origin, content string) (outcome string, exitCode *int, durationMS int64) {
	outcome = hostToolOK
	if origin == protocol.OriginToolNotStarted || origin == protocol.OriginToolInterrupted {
		outcome = hostToolFailed
	}
	var result struct {
		Error         json.RawMessage `json:"error"`
		IsError       bool            `json:"isError"`
		ExitCode      *int            `json:"exitCode"`
		JobID         string          `json:"jobId"`
		Mode          string          `json:"mode"`
		DurationNanos int64           `json:"durationNanos"`
	}
	if !strings.HasPrefix(content, "{") || json.NewDecoder(strings.NewReader(content)).Decode(&result) != nil {
		return outcome, nil, 0
	}
	switch failure := string(result.Error); {
	case failure != "" && failure != "null" && failure != `""` && failure != "false", result.IsError, result.ExitCode != nil && *result.ExitCode != 0:
		outcome = hostToolFailed
	case outcome == hostToolOK && result.JobID != "" && result.Mode == "background":
		outcome = hostToolBackground
	}
	return outcome, result.ExitCode, max(result.DurationNanos, 0) / 1e6
}
