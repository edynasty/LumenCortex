package config

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/docs"
	"github.com/edynasty/LumenCortex/internal/configfile"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/santhosh-tekuri/jsonschema/v5"
)

const schemaURL = "https://raw.githubusercontent.com/edynasty/LumenCortex/main/docs/lumencortex.schema.json"

// maxFileBytes bounds a configuration file; real ones are a few KiB.
const maxFileBytes = 1 << 20

var (
	publicSchema = sync.OnceValues(func() (*jsonschema.Schema, error) { return compileSchema(docs.ConfigSchema) })
	jsonSchema   = sync.OnceValues(legacySchema)
)

// SchemaBytes returns a defensive copy of Core's canonical embedded lumencortex.schema.json.
func SchemaBytes() []byte {
	return slices.Clone(docs.ConfigSchema)
}

// SchemaDigest returns the "sha256:..." digest of Core's canonical embedded lumencortex.schema.json.
func SchemaDigest() string {
	return Digest(docs.ConfigSchema)
}

func compileSchema(raw []byte) (*jsonschema.Schema, error) {
	c := jsonschema.NewCompiler()
	c.Draft = jsonschema.Draft2020
	if err := c.AddResource(schemaURL, bytes.NewReader(raw)); err != nil {
		return nil, err
	}
	return c.Compile(schemaURL)
}

// Keep legacy keys validated without advertising them to new editors.
//
//go:embed legacy_json.schema.json
var legacyJSON []byte

func legacySchema() (*jsonschema.Schema, error) {
	var root map[string]any
	var extra map[string]map[string]any
	if err := json.Unmarshal(docs.ConfigSchema, &root); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(legacyJSON, &extra); err != nil {
		return nil, err
	}
	props := root["properties"].(map[string]any)
	defs := root["$defs"].(map[string]any)
	for key, fields := range map[string]map[string]any{
		"properties": props, "$defs": defs,
		"agent":    defs["agent"].(map[string]any)["properties"].(map[string]any),
		"features": props["features"].(map[string]any)["properties"].(map[string]any),
	} {
		for name, rule := range extra[key] {
			fields[name] = rule
		}
	}
	raw, err := json.Marshal(root)
	if err != nil {
		return nil, err
	}
	return compileSchema(raw)
}

// Violation is one schema failure: where it is and which keyword failed.
type Violation struct {
	Path    string `json:"path"`    // JSON pointer of the offending value, "" for the root
	Keyword string `json:"keyword"` // schema keyword, e.g. pattern, additionalProperties
	Detail  string `json:"detail,omitempty"`
}

// ValidationError lists the schema violations of a document. It matches ErrInvalidConfig.
//
// It never contains a value from the document: literal API keys and header values must not reach
// logs or the bridge (I12). Only JSON pointers, keywords and, for the keywords that name
// properties (additionalProperties, required, dependentRequired), the property names are kept.
type ValidationError struct {
	Violations []Violation
}

func (e *ValidationError) Error() string {
	parts := make([]string, 0, len(e.Violations))
	for _, v := range e.Violations {
		p := v.Path
		if p == "" {
			p = "/"
		}
		s := p + ": " + v.Keyword
		if v.Detail != "" {
			s += " (" + v.Detail + ")"
		}
		parts = append(parts, s)
	}
	return ErrInvalidConfig.Error() + ": " + strings.Join(parts, "; ")
}

func (e *ValidationError) Is(target error) bool { return target == ErrInvalidConfig }

const maxReportedViolations = 8

// Parse decodes a document and validates it against the schema. Unknown keys, literal API keys and
// every other schema violation are errors; the result is the typed document.
func Parse(raw []byte) (File, error) {
	return parse(raw, false)
}

// ParseDocument validates the syntax selected by path before decoding the typed document.
func ParseDocument(path string, raw []byte) (File, error) {
	if !configfile.IsYAML(path) {
		return Parse(raw)
	}
	data, err := configfile.JSON(path, raw)
	if err != nil {
		return File{}, fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}
	return parse(data, true)
}

func parse(raw []byte, yaml bool) (File, error) {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	generic, err := decodeGeneric(raw)
	if err != nil {
		return File{}, err
	}
	// A retired key gets its replacement named, not the schema's generic unknown-property error.
	if obj, ok := generic.(map[string]any); ok {
		if _, retired := obj["subagentModel"]; retired {
			return File{}, fmt.Errorf("%w: %w", ErrInvalidConfig, ErrSubagentModelRetired)
		}
	}
	if err := validateAgainst(generic, yaml); err != nil {
		return File{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var f File
	if err := dec.Decode(&f); err != nil {
		return File{}, decodeError(err)
	}
	if err := validateTyped(f); err != nil {
		return File{}, err
	}
	// A legacy tool id (e.g. shell) must disable its current name and be
	// editable as that same id in a settings read. This slice is decoder-owned.
	for i, name := range f.DisabledTools {
		f.DisabledTools[i] = protocol.CanonicalToolName(name)
	}
	slices.Sort(f.DisabledTools)
	f.DisabledTools = slices.Compact(f.DisabledTools)
	return f, nil
}

// Validate checks a typed document against the schema, as Save does before writing.
func Validate(f File) error {
	return validateDocument(f, false)
}

// ValidateYAML checks a document against the public (non-legacy) configuration grammar.
func ValidateYAML(f File) error { return validateDocument(f, true) }

func validateDocument(f File, yaml bool) error {
	raw, err := json.Marshal(f)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	generic, err := decodeGeneric(raw)
	if err != nil {
		return err
	}
	if err := validateAgainst(generic, yaml); err != nil {
		return err
	}
	return validateTyped(f)
}

func validateTyped(f File) error {
	if err := validateRoles(f); err != nil {
		return err
	}
	if err := validateModelRefBounds(f); err != nil {
		return err
	}
	if err := validateAgents(f.Agents); err != nil {
		return err
	}
	// Header.Set canonicalizes names. Iterating two case variants of one
	// header would choose a different credential or affinity at random.
	for _, id := range sortedKeys(f.Providers) {
		s := f.Providers[id].Settings
		if s == nil || len(s.Headers) < 2 {
			continue
		}
		seen := make(map[string]bool, len(s.Headers))
		for name := range s.Headers {
			key := strings.ToLower(name)
			if seen[key] {
				return fmt.Errorf("%w: providers.%s.settings.headers contains duplicate names ignoring case", ErrInvalidConfig, id)
			}
			seen[key] = true
		}
	}
	if err := validatePromptCaches(f.Providers, false); err != nil {
		return err
	}
	if err := validateProcessEnv(f.Execution); err != nil {
		return err
	}
	if err := validateHarnesses(f.Harnesses); err != nil {
		return err
	}
	if err := validateSkills(f.Skills); err != nil {
		return err
	}
	if f.Storage != nil {
		if _, err := StorageDir(f.Storage.Dir); err != nil {
			return err
		}
	}
	return validateDAP(f.DAP)
}

func validateModelRefBounds(f File) error {
	checkRef := func(where string, ref ModelRef) error {
		if ref == "" {
			return nil
		}
		if !utf8.ValidString(string(ref)) {
			return invalid("%s is not valid UTF-8", where)
		}
		p, m, ok := ref.Split()
		if !ok {
			return invalid("%s must be provider/model", where)
		}
		if len(p) > MaxProviderIDBytes {
			return invalid("%s provider id exceeds %d UTF-8 bytes", where, MaxProviderIDBytes)
		}
		if len(m) > MaxModelKeyBytes {
			return invalid("%s model key exceeds %d UTF-8 bytes", where, MaxModelKeyBytes)
		}
		return nil
	}
	if err := checkRef("model", f.Model); err != nil {
		return err
	}
	for i, ref := range f.Failover {
		if err := checkRef(fmt.Sprintf("failover[%d]", i), ref); err != nil {
			return err
		}
	}
	if f.Effort != nil && f.Effort.Auto != nil {
		if err := checkRef("effort.auto.model", f.Effort.Auto.Model); err != nil {
			return err
		}
	}
	for _, id := range sortedKeys(f.Sources) {
		s := f.Sources[id]
		path := "sources." + id
		if err := checkRef(path+".model", s.Model); err != nil {
			return err
		}
		for i, ref := range s.Failover {
			if err := checkRef(fmt.Sprintf("%s.failover[%d]", path, i), ref); err != nil {
				return err
			}
		}
		for _, agent := range sortedKeys(s.AgentModels) {
			at := path + ".agentModels." + agent
			seen := map[ModelRef]bool{}
			for i, entry := range s.AgentModels[agent] {
				if err := checkRef(fmt.Sprintf("%s[%d].model", at, i), entry.Model); err != nil {
					return err
				}
				if seen[entry.Model] {
					return invalid("%s lists %s twice", at, entry.Model)
				}
				seen[entry.Model] = true
			}
		}
	}
	for id, prov := range f.Providers {
		if !utf8.ValidString(id) || len(id) > MaxProviderIDBytes {
			return invalid("providers key exceeds %d UTF-8 bytes", MaxProviderIDBytes)
		}
		for mkey := range prov.Models {
			if !utf8.ValidString(mkey) || len(mkey) > MaxModelKeyBytes {
				return invalid("providers.%s.models key exceeds %d UTF-8 bytes", id, MaxModelKeyBytes)
			}
		}
	}
	for id, ag := range f.Agents {
		for i, entry := range ag.Models {
			if err := checkRef(fmt.Sprintf("agents.%s.models[%d].model", id, i), entry.Model); err != nil {
				return err
			}
		}
	}
	return nil
}

func decodeGeneric(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, decodeError(err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, invalid("unexpected data after the top-level value")
	}
	return v, nil
}

func validateAgainst(v any, yaml bool) error {
	compiled := jsonSchema
	if yaml {
		compiled = publicSchema
	}
	s, err := compiled()
	if err != nil {
		return fmt.Errorf("config schema: %w", err)
	}
	err = s.Validate(v)
	if err == nil {
		return nil
	}
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return fmt.Errorf("%w: schema validation failed", ErrInvalidConfig)
	}
	out := &ValidationError{}
	collectViolations(ve, out)
	if len(out.Violations) == 0 {
		out.Violations = []Violation{{Path: ve.InstanceLocation, Keyword: lastSegment(ve.KeywordLocation)}}
	}
	return out
}

func collectViolations(ve *jsonschema.ValidationError, out *ValidationError) {
	if len(out.Violations) >= maxReportedViolations {
		return
	}
	if len(ve.Causes) == 0 {
		kw := lastSegment(ve.KeywordLocation)
		v := Violation{Path: ve.InstanceLocation, Keyword: kw}
		switch kw {
		case "additionalProperties", "required", "dependentRequired":
			v.Detail = ve.Message
		}
		out.Violations = append(out.Violations, v)
		return
	}
	for _, c := range ve.Causes {
		collectViolations(c, out)
	}
}

// lastSegment names the failed keyword: the last segment of its schema location, except that a
// dependentRequired location continues with the property and an index.
func lastSegment(pointer string) string {
	if strings.Contains(pointer, "/dependentRequired/") {
		return "dependentRequired"
	}
	segs := strings.Split(pointer, "/")
	for i := len(segs) - 1; i >= 0; i-- {
		if _, err := strconv.Atoi(segs[i]); err != nil {
			return segs[i]
		}
	}
	return ""
}

// decodeError reports where a document is malformed without echoing any of its bytes: a syntax
// error message would otherwise quote the offending character of a file that may hold a secret.
func decodeError(err error) error {
	var syn *json.SyntaxError
	if errors.As(err, &syn) {
		return invalid("JSON syntax error at byte %d", syn.Offset)
	}
	var typ *json.UnmarshalTypeError
	if errors.As(err, &typ) {
		return invalid("%s: expected %s", typ.Field, typ.Type)
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return invalid("document is empty or truncated")
	}
	return invalid("document cannot be decoded")
}
