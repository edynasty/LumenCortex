package diag

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

// EventPayload removes provider-private fields and secrets before an event leaves Core.
// The input is already a bounded tool/provider result; the returned JSON is at most 16 KiB.
func EventPayload(raw []byte) json.RawMessage {
	if len(raw) > 1<<20 {
		return json.RawMessage(`{"withheld":"oversized event"}`)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return json.RawMessage(`{"withheld":"invalid event"}`)
	}
	clean := eventValue(value, 0)
	out, err := json.Marshal(clean)
	if err != nil || len(out) > maxRecordBytes {
		return json.RawMessage(`{"withheld":"oversized event"}`)
	}
	return out
}

var fieldAssignment = regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_-]*)["']?\s*[:=]`)
var credentialFlag = regexp.MustCompile(`(?i)--[a-z0-9_-]*(?:token|api[-_]?key|password|passwd|passphrase|secret|credential|authorization|cookie)(?:[=\s]|$)`)

// MaskEventText also handles inline headers, shell assignments and credential
// fields in pasted JSON. A value may contain spaces, quotes or newlines: never
// guess its end when this text would be shown for consent or replayed.
func MaskEventText(s string) string {
	if strings.Contains(s, "--") && credentialFlag.MatchString(s) {
		return Redacted
	}
	if strings.ContainsAny(s, ":=") {
		for rest := s; rest != ""; {
			match := fieldAssignment.FindStringSubmatchIndex(rest)
			if match == nil {
				break
			}
			if IsSecretKey(rest[match[2]:match[3]]) {
				return Redacted
			}
			rest = rest[match[1]:]
		}
	}
	return MaskSecrets(s)
}

func privateEventKey(key string) bool {
	key = normalizedKey(key)
	return strings.Contains(key, "reasoning") || strings.Contains(key, "thinking") ||
		strings.Contains(key, "scratchpad") || strings.Contains(key, "chainofthought") ||
		key == "signature" || key == "encryptedcontent" ||
		key == "echo" || key == "environment" || key == "env"
}

func eventValue(value any, depth int) any {
	if depth >= maxSanitizeDepth {
		return Redacted
	}
	switch v := value.(type) {
	case map[string]any:
		if kind, ok := v["type"].(string); ok && privateEventKey(kind) {
			return nil
		}
		out := make(map[string]any, min(len(v), 128))
		if len(v) > 128 {
			return Redacted
		}
		for key, item := range v {
			if privateEventKey(key) {
				continue
			}
			if IsSecretKey(key) {
				out[key] = Redacted
				continue
			}
			out[key] = eventValue(item, depth+1)
		}
		return out
	case []any:
		out := make([]any, 0, min(len(v), 128))
		for _, item := range v[:min(len(v), 128)] {
			if clean := eventValue(item, depth+1); clean != nil {
				out = append(out, clean)
			}
		}
		return out
	case string:
		// JSON arguments are decoded first so password/token fields cannot hide in text.
		if len(v) <= 64<<10 && (strings.HasPrefix(v, "{") || strings.HasPrefix(v, "[")) {
			var nested any
			if json.Unmarshal([]byte(v), &nested) == nil {
				clean, err := json.Marshal(eventValue(nested, depth+1))
				if err != nil {
					return Redacted
				}
				return truncateUTF8(string(clean), 8192)
			}
		}
		return truncateUTF8(MaskEventText(v), 8192)
	default:
		return value
	}
}
