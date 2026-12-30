package acpclient

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/diag"
)

// CatalogKey is opaque even in a directory listing. Bind the exact registry
// revision and executable, including the selected installation/profile, not
// volatile inherited process settings such as TMPDIR or the terminal language.
func (l Launch) CatalogKey(identity string) string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode([]string{l.Harness, l.Path, identity})
	_ = enc.Encode(l.spec)
	for _, item := range l.Env {
		key, _, _ := strings.Cut(item, "=")
		if key == "HOME" || key == "USERPROFILE" || key == "XDG_CONFIG_HOME" || slices.Contains(l.spec.EnvPassthrough, key) {
			_ = enc.Encode(item)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// A peer may echo its invocation or local diagnostics in *any* picker field.
// Keep opaque provider/model IDs, but no paths, flags, interpolation, variable
// names or credential-shaped tokens. Never redact an ID into a different ID.
var privateSelector = regexp.MustCompile(`(?:^|[\s"'(:=\[])(?:/|[a-zA-Z]:/|--?\w)|\\|\$|://|\b(?:[A-Z][A-Z0-9]*_[A-Z0-9_]+|HOME|PATH|USER|LANG|LOGNAME|TMPDIR|TMP|TEMP|USERPROFILE|APPDATA|LOCALAPPDATA|SystemRoot)\b`)

func (l Launch) publicText(s string) bool {
	if s == "" || len(s) > 1024 || strings.TrimSpace(s) != s || strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) ||
		privateSelector.MatchString(s) || !config.SafeProcessArgument(s) || diag.IsSecretKey(s) {
		return false
	}
	for _, path := range [...]string{l.Path, l.spec.Path} {
		if path != "" && (s == path || len(path) > 3 && strings.Contains(s, path)) {
			return false
		}
	}
	for _, arg := range l.Args {
		if arg != "" && arg != "acp" && (s == arg || len(arg) > 3 && strings.Contains(s, arg)) {
			return false
		}
	}
	for _, name := range l.spec.EnvPassthrough {
		if strings.Contains(s, name) {
			return false
		}
		for _, item := range l.Env {
			if value, ok := strings.CutPrefix(item, name+"="); ok && value != "" && (s == value || len(value) > 3 && strings.Contains(s, value)) {
				return false
			}
		}
	}
	return true
}

func (l Launch) label(s, fallback string) string {
	if len(s) <= 256 && l.publicText(s) {
		return s
	}
	return fallback
}

// RegistryLabel also applies to an unavailable executable, for which there
// is no resolved Launch. Never expose a login hint as a catalog field.
func RegistryLabel(id string, spec config.Harness) string {
	return (Launch{Args: spec.Args, spec: spec}).label(spec.Label, id)
}

func (l Launch) CatalogLabel() string { return l.label(l.spec.Label, l.Harness) }

// Selectors projects immutable, validated options. The peer's configId is
// the wire selector; the category, not the ID, identifies the dimension.
// Reapply the projection on cache reads: files are not authorization data.
func (l Launch) Selectors(version string, raw []Option) (string, []Option) {
	if len(version) > 128 || !l.publicText(version) {
		version = ""
	}
	var out []Option
	remaining := maxChoices
	for _, item := range raw {
		kind := optionKind(item)
		if kind == "" || kind == "model_config" || !l.publicText(item.ID) || optionIndex(out, item.ID) >= 0 {
			continue
		}
		// Duplicate dimensions have no unique setter. Do not silently pick
		// one and send a possibly more permissive mode to the other.
		if hasKind(out, kind) || len(item.Options) > remaining {
			return version, nil
		}
		remaining -= len(item.Options)
		o := Option{ID: item.ID, Category: kind, Name: l.label(item.Name, kind)}
		seen := make(map[string]bool, len(item.Options))
		for _, choice := range item.Options {
			if seen[choice.Value] || !l.publicText(choice.Value) {
				continue
			}
			seen[choice.Value] = true
			choice.Name = l.label(choice.Name, choice.Value)
			o.Options = append(o.Options, choice)
		}
		if seen[item.CurrentValue] {
			o.CurrentValue = item.CurrentValue
		}
		if len(o.Options) != 0 {
			out = append(out, o)
		}
	}
	return version, out
}
