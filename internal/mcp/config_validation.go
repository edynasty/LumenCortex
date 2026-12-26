package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/configfile"
)

// Keep the file-only type shorthand out of the host record and catalog identity.
type diskServer struct {
	Config
	ID   *string `json:"id"` // absent means use the map key; explicit empty is invalid
	Type string  `json:"type"`
}

type diskConfig struct {
	Servers map[string]diskServer `json:"servers"`
}

// encoding/json alone folds field names, accepts null scalars and silently
// overwrites duplicate keys. Check the exact file shape before decoding into
// Go values. Recursion is bounded by the schema, not by the input document.
var diskFields = func() map[reflect.Type]map[string]reflect.Type {
	out := make(map[reflect.Type]map[string]reflect.Type)
	for _, typ := range []reflect.Type{reflect.TypeFor[diskConfig](), reflect.TypeFor[diskServer](), reflect.TypeFor[SessionBinding](), reflect.TypeFor[ToolConfig]()} {
		fields := make(map[string]reflect.Type)
		for _, field := range reflect.VisibleFields(typ) {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			switch name {
			case "", "-", "workspace", "scope", "blockedByTrust": // never persisted
				continue
			}
			fields[name] = field.Type
		}
		out[typ] = fields
	}
	return out
}()

func validDiskValue(dec *json.Decoder, typ reflect.Type) bool {
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	token, err := dec.Token()
	if err != nil {
		return false
	}
	if token == nil {
		// Existing JSON producers encode a nil string list as null (not [null]).
		return typ == reflect.TypeFor[[]string]()
	}
	switch typ.Kind() {
	case reflect.Struct, reflect.Map:
		if token != json.Delim('{') {
			return false
		}
		seen := make(map[string]bool)
		for dec.More() {
			key, err := dec.Token()
			name, ok := key.(string)
			if err != nil || !ok || seen[name] {
				return false
			}
			seen[name] = true
			var child reflect.Type
			if typ.Kind() == reflect.Map {
				child = typ.Elem()
			} else {
				child = diskFields[typ][name]
			}
			if child == nil || !validDiskValue(dec, child) {
				return false
			}
		}
		end, err := dec.Token()
		return err == nil && end == json.Delim('}')
	case reflect.Slice:
		if token != json.Delim('[') {
			return false
		}
		for dec.More() {
			if !validDiskValue(dec, typ.Elem()) {
				return false
			}
		}
		end, err := dec.Token()
		return err == nil && end == json.Delim(']')
	default:
		// Unmarshal enforces scalar types and integer ranges.
		_, nested := token.(json.Delim)
		return !nested
	}
}

// ParseConfigDocument validates an already bounded/pinned file image without
// re-opening its path or resolving any credentials. Path selects the syntax.
func ParseConfigDocument(path string, raw []byte) (map[string]Config, error) {
	if len(raw) > MaxConfigBytes {
		return nil, errors.New("mcp configuration exceeds runtime limit")
	}
	data, err := configfile.JSON(path, raw)
	if err != nil {
		return nil, err
	}
	var file diskConfig
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if !utf8.Valid(data) || !validDiskValue(dec, reflect.TypeFor[diskConfig]()) {
		return nil, errors.New("invalid MCP configuration: unknown, duplicate or invalid field")
	}
	if _, err := dec.Token(); err != io.EOF || json.Unmarshal(data, &file) != nil {
		return nil, errors.New("invalid MCP configuration: expected one document with typed fields")
	}
	return file.configs()
}

func referenceOnly(value string, header bool) bool {
	if header {
		if scheme, rest, ok := strings.Cut(value, " "); ok && (strings.EqualFold(scheme, "Bearer") || strings.EqualFold(scheme, "Basic")) {
			value = rest
		}
		if _, ok := config.SecretName(value); ok {
			return true
		}
	}
	_, ok := config.EnvName(value)
	return ok
}

func validReferences(value string, header bool) bool {
	for {
		start := headerReferenceStart.FindStringIndex(value)
		if start == nil {
			return true
		}
		ref, rest, ok := strings.Cut(value[start[0]:], "}")
		if !ok || !referenceOnly(ref+"}", header) {
			return false
		}
		value = rest
	}
}

// Redaction's credentialName deliberately overmatches. In a process environment
// KEY, PWD, SESSION and similar names are also ordinary non-credential settings.
var credentialEnvName = regexp.MustCompile(`(?i)(^|_)(API_?KEY|ACCESS_?KEY|PRIVATE_?KEY|SECRET(_?KEY)?|PASSWORD|TOKEN|BEARER|CREDENTIALS?)$`)

// File credentials must stay references. This rule does not apply to private,
// client-owned live bindings, whose credentials are never written to disk.
func validateFileCredentials(c Config) error {
	for name, value := range c.Env {
		// The Host accepts a whole secret reference for an environment
		// variable. It is never interpolated into arguments or URLs.
		if _, ok := config.SecretName(value); ok {
			continue
		}
		if !validReferences(value, false) || (credentialEnvName.MatchString(name) && value != "" && !referenceOnly(value, false)) {
			return fmt.Errorf("mcp server %q: invalid env credential; use {env:NAME} or {secret:NAME}", c.ID)
		}
	}
	for name, value := range c.Headers {
		// Legacy stdio records can include masked, inert HTTP metadata. It
		// cannot be activated as a remote transport without revalidation.
		if !validReferences(value, true) || (c.transport() != TransportStdio && credentialName(name) && value != "" && !referenceOnly(value, true)) {
			return fmt.Errorf("mcp server %q: invalid header credential; use {env:NAME} or {secret:NAME}", c.ID)
		}
	}
	if !validReferences(c.URL, false) {
		return fmt.Errorf("mcp server %q: invalid url reference", c.ID)
	}
	if _, query, ok := strings.Cut(c.URL, "?"); ok {
		values, err := url.ParseQuery(query)
		if err != nil {
			return fmt.Errorf("mcp server %q: invalid url query", c.ID)
		}
		for name, entries := range values {
			if credentialName(name) {
				for _, value := range entries {
					if value != "" && !referenceOnly(value, false) {
						return fmt.Errorf("mcp server %q: invalid url credential; use {env:NAME}", c.ID)
					}
				}
			}
		}
	}
	return nil
}
