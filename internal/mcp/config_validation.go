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

// encoding/json alone folds field names, accepts null scalars and silently
// overwrites duplicate keys. Check the exact file shape before decoding into
// Go values. Recursion is bounded by the schema, not by the input document.
var diskFields = func() map[reflect.Type]map[string]reflect.Type {
	out := make(map[reflect.Type]map[string]reflect.Type)
	for _, typ := range []reflect.Type{reflect.TypeFor[diskServer](), reflect.TypeFor[SessionBinding](), reflect.TypeFor[ToolConfig]()} {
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
	return parseConfigDocument(path, raw, false)
}

// Only startup may quarantine a bad record. Keep the envelope and server
// identities strict in both modes: an ambiguous layer has no safe precedence.
func parseConfigDocument(path string, raw []byte, isolate bool) (map[string]Config, error) {
	if len(raw) > MaxConfigBytes {
		return nil, errors.New("mcp configuration exceeds runtime limit")
	}
	data, err := configfile.JSON(path, raw)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	consume := func(want any) bool {
		token, err := dec.Token()
		return err == nil && token == want
	}
	invalid := errors.New("invalid MCP configuration: expected one document with unique server IDs")
	if !utf8.Valid(data) || !consume(json.Delim('{')) {
		return nil, invalid
	}
	configs := make(map[string]Config)
	if dec.More() {
		if !consume("servers") || !consume(json.Delim('{')) {
			return nil, invalid
		}
		var record json.RawMessage
		for dec.More() {
			key, err := dec.Token()
			id, ok := key.(string)
			if err != nil || !ok || !serverIDPattern.MatchString(id) {
				return nil, invalid
			}
			if len(configs) >= MaxServers {
				return nil, errors.New("mcp configuration contains too many servers")
			}
			if _, duplicate := configs[id]; duplicate || dec.Decode(&record) != nil {
				return nil, invalid
			}
			cfg, err := parseDiskServer(id, record)
			if err != nil {
				if !isolate {
					return nil, err
				}
				// Retain the ID to shadow lower layers, but never keep the
				// invalid command, credentials or untrusted diagnostic text.
				cfg = Config{ID: id, Disabled: true, invalid: true}
			}
			configs[id] = cfg
		}
		if !consume(json.Delim('}')) {
			return nil, invalid
		}
	}
	if !consume(json.Delim('}')) {
		return nil, invalid
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, invalid
	}
	return configs, nil
}

func parseDiskServer(id string, raw json.RawMessage) (Config, error) {
	var entry diskServer
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !validDiskValue(dec, reflect.TypeFor[diskServer]()) || json.Unmarshal(raw, &entry) != nil {
		return Config{}, fmt.Errorf("mcp server %q: unknown, duplicate or invalid field", id)
	}
	if entry.ID != nil && *entry.ID != id {
		return Config{}, errors.New("invalid or mismatched mcp server id")
	}
	cfg := entry.Config
	cfg.ID = id
	if entry.Type != "" {
		if entry.Type != TransportStdio && entry.Type != "http" && entry.Type != TransportSSE {
			return Config{}, fmt.Errorf("mcp server %q: type must be stdio, http or sse", id)
		}
		transport := Config{Transport: Transport(entry.Type)}.transport()
		if cfg.Transport != "" && cfg.transport() != transport {
			return Config{}, fmt.Errorf("mcp server %q: conflicting type and transport", id)
		}
		cfg.Transport = transport
	}
	if cfg.ProtocolMode == "" {
		cfg.ProtocolMode = ModeLegacy
	}
	if cfg.ProtocolMode != ModeLegacy && cfg.ProtocolMode != ModeModern {
		return Config{}, fmt.Errorf("mcp server %q: unsupported protocol mode", id)
	}
	if err := validateFileCredentials(cfg); err != nil {
		return Config{}, err
	}
	if err := validateConfig(cfg); err != nil {
		return Config{}, err
	}
	return cfg, validateTools(cfg)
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

// In a process environment KEY, PWD, SESSION and similar names are also
// ordinary non-credential settings, so require references for a narrower set.
var credentialEnvName = regexp.MustCompile(`(?i)(^|_)(API_?KEY|ACCESS_?KEY|PRIVATE_?KEY|SECRET(_?KEY)?|PASS(WORD|PHRASE)|TOKEN|BEARER|CREDENTIALS?)$`)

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
