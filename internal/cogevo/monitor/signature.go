// Package monitor detects an agent repeating a failing action, from the tool calls and results a
// runtime observes (docs/cognitive-evolution/04-target-architecture.md §4.2, EXP-003). It reads no
// model reasoning and makes no model call. Research code: nothing here is on a run path.
package monitor

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// ErrorLine matches substantive error/failure lines including Go test failures (--- FAIL:, FAIL\t).
var ErrorLine = regexp.MustCompile(`(?i)(error|exception|traceback|failed|failure|fatal|not found|no such file|denied|refused|timed? ?out|cannot|could not|unable to|invalid|missing|undefined|segmentation fault|killed|---\s+fail:|^\s*fail\t)`)

// Volatile parts of arguments and error lines: values that differ between two runs of the same action.
var (
	reTimestamp = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}(:\d{2}(\.\d+)?)?(Z|[+-]\d{2}:?\d{2})?\b|\b\d{2}:\d{2}:\d{2}(\.\d+)?\b`)
	reUUID      = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	reHex       = regexp.MustCompile(`(?i)\b0x[0-9a-f]+\b|\b[0-9a-f]*[0-9][0-9a-f]*[a-f][0-9a-f]*\b|\b[0-9a-f]*[a-f][0-9a-f]*[0-9][0-9a-f]*\b`)
	reTempDir   = regexp.MustCompile(`(/private)?/var/folders/[^/\s]+/[^/\s]+/T/`)
	reTempName  = regexp.MustCompile(`/tmp/(tmp[\w.-]{4,}|[\w.-]*\d[\w.-]*\d[\w.-]*\d[\w.-]*)`)
	rePID       = regexp.MustCompile(`(?i)\b(pid|process)[ =:#]*\d+\b`)
	reDigits    = regexp.MustCompile(`\d+`)
	reSpace     = regexp.MustCompile(`\s+`)
)

// NormArgs removes the volatile parts of a tool call's arguments: timestamps, UUIDs, hexadecimal ids of
// at least 7 characters, process ids, the macOS per-user temporary directory, and a generated name
// directly under /tmp (tmpXXXX, or one holding three or more digits). Other numbers and chosen /tmp
// names stay: "sed -n 1,40p" and "sed -n 41,80p" are different actions, so are /tmp/a.diff and
// /tmp/b.diff.
func NormArgs(s string) string {
	s = reTimestamp.ReplaceAllString(s, "<ts>")
	s = reUUID.ReplaceAllString(s, "<uuid>")
	s = reHex.ReplaceAllStringFunc(s, func(m string) string {
		if len(m) < 7 && !strings.HasPrefix(strings.ToLower(m), "0x") {
			return m
		}
		return "<hex>"
	})
	s = reTempDir.ReplaceAllString(s, "<tmp>/")
	s = reTempName.ReplaceAllString(s, "/tmp/<tmp>")
	s = rePID.ReplaceAllString(s, "$1 <pid>")
	return strings.TrimSpace(reSpace.ReplaceAllString(s, " "))
}

// NormClass normalizes an error line: NormArgs, then every remaining digit run masked (line numbers,
// counts and durations change between two occurrences of the same error), lower-cased.
func NormClass(s string) string {
	s = NormArgs(s)
	s = reDigits.ReplaceAllString(s, "#")
	return strings.ToLower(s)
}

// maxClassBytes bounds a class string.
const maxClassBytes = 200

// resultText returns the parts of a tool result that can hold an error, in the order an error is
// looked for, and the exit code when the result reports one. A JSON object result (LumenCortex tools)
// contributes its error, stderr and stdout members; the echoed command and the runtime's deadline
// report are not tool output. A member may be a string or, for LumenCortex's shell tool, a stream
// snapshot {head, tail, total, truncated} (streambuf.Snapshot): its head, then its tail when that
// differs (a short stream's tail repeats its head). Any other result is used as it is, without the OMP
// importer's error marker.
func resultText(content string) (parts []string, exit string) {
	trimmed := strings.TrimSpace(content)
	if len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}' {
		var obj map[string]any
		if json.Unmarshal([]byte(trimmed), &obj) == nil {
			for _, k := range []string{"error", "stderr", "stdout"} {
				switch v := obj[k].(type) {
				case string:
					if v != "" {
						parts = append(parts, v)
					}
				case map[string]any:
					head, _ := v["head"].(string)
					tail, _ := v["tail"].(string)
					if head != "" {
						parts = append(parts, head)
					}
					if tail != "" && tail != head {
						parts = append(parts, tail)
					}
				}
			}
			if v, ok := obj["exitCode"].(float64); ok {
				exit = strconv.FormatFloat(v, 'f', -1, 64)
			}
			return parts, exit
		}
	}
	return []string{strings.TrimPrefix(content, "[error]\n")}, ""
}

// Output is the tool output of a result as resultText finds it: the parts an error is looked for in,
// in that order, without the echoed command, the deadline report or the OMP error marker.
func Output(content string) []string {
	parts, _ := resultText(content)
	return parts
}

// LineClass is the class of an error line: NormClass, bounded as Class bounds it.
func LineClass(line string) string { return classOf(line) }

// Class is class(r) of the design: the normalized first error line of a failed call's result. A failed
// result without a line matching the error pattern is classed by its first non-empty line (the outcome
// already says it is an error: "edit rejected: ..."), and an empty one by its exit code ("exit=2") or
// "failed". It is empty for a call that did not fail, "denied" for a denied one.
func Class(c Call) string {
	line, exit, ok := failureLine(c)
	switch {
	case !ok:
		return ""
	case c.Outcome == Denied:
		return "denied"
	case line != "":
		return classOf(line)
	case exit != "":
		return "exit=" + exit
	}
	return "failed"
}

// FailureLine is the line Class is computed from, before normalization ("exit=N", "failed" or "denied"
// when there is none); empty for a call that did not fail. EXP-003 shows it to the labeller.
func FailureLine(c Call) string {
	line, exit, ok := failureLine(c)
	switch {
	case !ok:
		return ""
	case c.Outcome == Denied:
		return "denied"
	case line != "":
		return line
	case exit != "":
		return "exit=" + exit
	}
	return "failed"
}

// failureLine preserves EXP-003 replay parity: finds a failed call's first ErrorLine match, else
// its first non-empty line, and its exit code. Use DiagnosticFailureLine for ECA L3/L4 extraction
// that descends past Python traceback headers and matches Go test failures.
func failureLine(c Call) (line, exit string, failed bool) {
	if c.Outcome != Failed && c.Outcome != Denied {
		return "", "", false
	}
	if c.Outcome == Denied {
		return "", "", true
	}
	parts, exit := resultText(c.Result)
	first := ""
	for _, p := range parts {
		for _, line := range strings.Split(p, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if ErrorLine.MatchString(line) {
				return line, exit, true
			}
			if first == "" {
				first = line
			}
		}
	}
	return first, exit, true
}

// DiagnosticFailureLine extracts the substantive exception or test-failure line (descending past
// Python's "Traceback (most recent call last):" header and matching Go "--- FAIL:" / "FAIL\t").
func DiagnosticFailureLine(c Call) string {
	if c.Outcome != Failed && c.Outcome != Denied {
		return ""
	}
	if c.Outcome == Denied {
		return "denied"
	}
	parts, exit := resultText(c.Result)
	first := ""
	pyHeaderSeen := false
	for _, p := range parts {
		for _, rawLine := range strings.Split(p, "\n") {
			l := strings.TrimSpace(rawLine)
			if l == "" {
				continue
			}
			if first == "" {
				first = l
			}
			if l == "Traceback (most recent call last):" {
				pyHeaderSeen = true
				continue
			}
			if pyHeaderSeen {
				if rawLine[0] != ' ' && rawLine[0] != '\t' && ErrorLine.MatchString(l) {
					return l
				}
				continue
			}
			if ErrorLine.MatchString(l) {
				return l
			}
		}
	}
	if pyHeaderSeen {
		return "Traceback (most recent call last):"
	}
	if first != "" {
		return first
	}
	if exit != "" {
		return "exit=" + exit
	}
	return "failed"
}

// DiagnosticClass returns the normalized error class of DiagnosticFailureLine(c).
func DiagnosticClass(c Call) string {
	line := DiagnosticFailureLine(c)
	if line == "" || line == "denied" || line == "failed" || strings.HasPrefix(line, "exit=") {
		return line
	}
	return classOf(line)
}

func classOf(line string) string {
	class := NormClass(line)
	if len(class) > maxClassBytes {
		class = strings.ToValidUTF8(class[:maxClassBytes], "")
	}
	return class
}

// ExitClass is the ablation class: the outcome and exit code only.
func ExitClass(c Call) string {
	switch c.Outcome {
	case Denied:
		return "denied"
	case Failed:
		if _, exit := resultText(c.Result); exit != "" {
			return "exit=" + exit
		}
		return "failed"
	}
	return ""
}
