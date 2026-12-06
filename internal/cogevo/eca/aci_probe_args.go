package eca

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/toolset"
)

// ProbeArgsContractV1 is the versioned, type-safe structured read-only probe argument contract
// (ACI-P2-01). CommandTemplate is display-only and NEVER used as machine-authoritative parameters.
const ProbeArgsContractV1 = 1

var (
	ErrStructuredProbeInvalidTool  = errors.New("probe args: tool is not an approved read-only Core tool")
	ErrStructuredProbeMissingRaw   = errors.New("probe args: missing raw structured JSON arguments")
	ErrStructuredProbeMalformed    = errors.New("probe args: malformed structured JSON arguments")
	ErrStructuredProbeDuplicateKey = errors.New("probe args: duplicate JSON key rejected")
	ErrStructuredProbeUnknownKey   = errors.New("probe args: unknown argument key rejected by Core toolset schema")
	ErrStructuredProbeTypeMismatch = errors.New("probe args: argument scalar type violates Core toolset schema")
	ErrStructuredProbeOutOfRange   = errors.New("probe args: argument value violates Core toolset schema bounds")
	ErrStructuredProbeMissingReq   = errors.New("probe args: required argument missing per Core toolset schema")
	ErrStructuredProbeUnsafeValue  = errors.New("probe args: unsafe or sensitive path/value rejected")
	ErrStructuredProbeVersion      = errors.New("probe args: invalid or mismatched schema/contract version")
	ErrStructuredProbeProvenance   = errors.New("probe args: invalid or mismatched privacy provenance closure")
	ErrStructuredProbeDigest       = errors.New("probe args: canonical digest mismatch")
)

// ProbeArgKind identifies the exact preserved JSON scalar type of one structured probe parameter.
type ProbeArgKind string

const (
	ProbeArgString  ProbeArgKind = "string"
	ProbeArgInteger ProbeArgKind = "integer"
	ProbeArgBoolean ProbeArgKind = "boolean"
)

// StructuredProbeArgValue preserves exact typed scalar probe parameter values without string flattening.
type StructuredProbeArgValue struct {
	Kind    ProbeArgKind `json:"kind"`
	String  string       `json:"string,omitempty"`
	Integer *int64       `json:"integer,omitempty"`
	Boolean *bool        `json:"boolean,omitempty"`
}

func (v StructuredProbeArgValue) clone() StructuredProbeArgValue {
	cp := StructuredProbeArgValue{Kind: v.Kind, String: v.String}
	if v.Integer != nil {
		n := *v.Integer
		cp.Integer = &n
	}
	if v.Boolean != nil {
		b := *v.Boolean
		cp.Boolean = &b
	}
	return cp
}

// StructuredProbeArgs is the versioned, type-safe, provenance-bound machine authority for a
// read-only disambiguating probe (ACI-P2-01). ACI only suggests probes and NEVER executes them.
type StructuredProbeArgs struct {
	ContractVersion int                                `json:"contractVersion"`
	CanonicalTool   string                             `json:"canonicalTool"`
	Args            map[string]StructuredProbeArgValue `json:"args"`
	SchemaVersion   int64                              `json:"schemaVersion"`
	SourceSessions  []string                           `json:"sourceSessions"`
	CanonicalDigest string                             `json:"canonicalDigest"`
}

// Clone returns a deep copy of StructuredProbeArgs so callers cannot mutate shared schema state.
func (p *StructuredProbeArgs) Clone() *StructuredProbeArgs {
	if p == nil {
		return nil
	}
	cp := &StructuredProbeArgs{
		ContractVersion: p.ContractVersion,
		CanonicalTool:   p.CanonicalTool,
		Args:            make(map[string]StructuredProbeArgValue, len(p.Args)),
		SchemaVersion:   p.SchemaVersion,
		SourceSessions:  slices.Clone(p.SourceSessions),
		CanonicalDigest: p.CanonicalDigest,
	}
	for k, v := range p.Args {
		cp.Args[k] = v.clone()
	}
	return cp
}

type readProbePropSpec struct {
	Type   string
	HasMin bool
	Min    int64
	HasMax bool
	Max    int64
}

type readProbeToolSchema struct {
	Properties map[string]readProbePropSpec
	Required   []string
}

var readProbeToolCanonical = map[string]string{
	"read_file":   "read_file",
	"list_dir":    "list_dir",
	"find_files":  "find_files",
	"search_text": "search_text",
	"read":        "read_file",
	"glob":        "find_files",
	"find":        "find_files",
	"grep":        "search_text",
}

var ompAliasProbeTools = map[string]bool{
	"read": true,
	"glob": true,
	"find": true,
	"grep": true,
}

var (
	readProbeSchemasOnce sync.Once
	readProbeSchemas     map[string]readProbeToolSchema
)

func loadReadProbeToolSchemas() map[string]readProbeToolSchema {
	readProbeSchemasOnce.Do(func() {
		schemas := make(map[string]readProbeToolSchema)
		var ts *toolset.Set
		for _, ws := range []string{os.TempDir(), "."} {
			if ws == "" {
				continue
			}
			if s, err := toolset.New(toolset.Options{Workspace: ws, Policy: toolset.PolicyReadOnly}); err == nil {
				ts = s
				break
			}
		}
		if ts == nil {
			readProbeSchemas = schemas
			return
		}
		for _, spec := range ts.Specs(nil) {
			if spec.Permission != "read" || !readProbeTools[spec.Name] {
				continue
			}
			if parsed, ok := parseReadProbeToolSchema(spec.Parameters); ok {
				schemas[spec.Name] = parsed
			}
		}
		readProbeSchemas = schemas
	})
	return readProbeSchemas
}

func parseReadProbeToolSchema(params map[string]any) (readProbeToolSchema, bool) {
	rawProps, ok := params["properties"].(map[string]any)
	if !ok || len(rawProps) == 0 {
		return readProbeToolSchema{}, false
	}
	props := make(map[string]readProbePropSpec, len(rawProps))
	for name, raw := range rawProps {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		typ, _ := m["type"].(string)
		if typ == "" {
			continue
		}
		ps := readProbePropSpec{Type: strings.ToLower(typ)}
		if minVal, ok := schemaBoundInt64(m["minimum"]); ok {
			ps.HasMin = true
			ps.Min = minVal
		}
		if maxVal, ok := schemaBoundInt64(m["maximum"]); ok {
			ps.HasMax = true
			ps.Max = maxVal
		}
		props[name] = ps
	}
	if len(props) == 0 {
		return readProbeToolSchema{}, false
	}
	var required []string
	switch req := params["required"].(type) {
	case []string:
		for _, r := range req {
			if r = strings.TrimSpace(r); r != "" {
				required = append(required, r)
			}
		}
	case []any:
		for _, item := range req {
			if r, ok := item.(string); ok {
				if r = strings.TrimSpace(r); r != "" {
					required = append(required, r)
				}
			}
		}
	}
	return readProbeToolSchema{Properties: props, Required: required}, true
}

func schemaBoundInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		return int64(n), true
	default:
		return 0, false
	}
}

func canonicalReadProbeTool(tool string) (string, readProbeToolSchema, bool) {
	if !readProbeTools[tool] {
		return "", readProbeToolSchema{}, false
	}
	canonical, ok := readProbeToolCanonical[tool]
	if !ok {
		return "", readProbeToolSchema{}, false
	}
	schema, ok := loadReadProbeToolSchemas()[canonical]
	if !ok {
		return "", readProbeToolSchema{}, false
	}
	return canonical, schema, true
}

func normalizeProvenanceSessions(sources []string) ([]string, error) {
	if len(sources) == 0 {
		return nil, ErrStructuredProbeProvenance
	}
	seen := make(map[string]bool, len(sources))
	out := make([]string, 0, len(sources))
	for _, s := range sources {
		if !reSafeLocatorID.MatchString(s) {
			return nil, fmt.Errorf("%w: invalid source session identifier", ErrStructuredProbeProvenance)
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out, nil
}

func isSafeProbeStringArg(canonicalTool, key, val string) bool {
	if val == "" || len(val) > 256 {
		return false
	}
	if strings.ContainsAny(val, "\x00\r\n") {
		return false
	}
	if !knowledge.SafeExperienceText(val, 256) {
		return false
	}
	if key == "path" {
		return isSafeRelativeWorkspaceProbePath(val)
	}
	return true
}

func isSafeRelativeWorkspaceProbePath(p string) bool {
	if p == "" || len(p) > 256 {
		return false
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") || strings.Contains(p, "\\") {
		return false
	}
	if len(p) >= 2 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1] == ':' {
		return false
	}
	lower := strings.ToLower(p)
	for _, seg := range strings.Split(filepath.ToSlash(lower), "/") {
		if seg == ".." || seg == ".ssh" || seg == ".aws" || seg == ".gnupg" || seg == ".env" ||
			strings.HasPrefix(seg, ".env.") || seg == "id_rsa" || seg == "id_ed25519" || seg == "id_ecdsa" {
			return false
		}
	}
	return true
}

// ExtractStructuredProbeArgs extracts and strictly validates typed read-only probe parameters
// directly from authoritative raw JSON tool arguments (protocol.ToolCall.Arguments / monitor.Call.RawArgs).
// It NEVER parses or guesses parameters from flattened strings.
func ExtractStructuredProbeArgs(tool string, rawArgs json.RawMessage, schemaVersion int64, sourceSessions []string) (*StructuredProbeArgs, error) {
	canonical, schema, ok := canonicalReadProbeTool(tool)
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrStructuredProbeInvalidTool, tool)
	}
	if schemaVersion <= 0 {
		return nil, fmt.Errorf("%w: schemaVersion=%d", ErrStructuredProbeVersion, schemaVersion)
	}
	normSources, err := normalizeProvenanceSessions(sourceSessions)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(rawArgs)
	if len(trimmed) == 0 {
		return nil, ErrStructuredProbeMissingRaw
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()

	openTok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrStructuredProbeMalformed, err)
	}
	delim, ok := openTok.(json.Delim)
	if !ok || delim != '{' {
		return nil, fmt.Errorf("%w: expected JSON object", ErrStructuredProbeMalformed)
	}

	rawSeenExact := make(map[string]bool)
	rawSeenFold := make(map[string]bool)
	parsedArgs := make(map[string]StructuredProbeArgValue, len(schema.Properties))

	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrStructuredProbeMalformed, err)
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, fmt.Errorf("%w: non-string object key", ErrStructuredProbeMalformed)
		}
		fold := strings.ToLower(key)
		if rawSeenExact[key] || rawSeenFold[fold] {
			return nil, fmt.Errorf("%w: %q", ErrStructuredProbeDuplicateKey, key)
		}
		rawSeenExact[key] = true
		rawSeenFold[fold] = true

		valTok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrStructuredProbeMalformed, err)
		}
		if d, isDelim := valTok.(json.Delim); isDelim {
			return nil, fmt.Errorf("%w: nested %q value not permitted in read-only probe args", ErrStructuredProbeTypeMismatch, string(d))
		}
		if valTok == nil {
			return nil, fmt.Errorf("%w: null value for %q", ErrStructuredProbeTypeMismatch, key)
		}

		// Strip OMP's "i" narration field ONLY for OMP alias tools; Core builtins reject all unknown fields.
		if key == "i" && ompAliasProbeTools[tool] {
			if _, isStr := valTok.(string); !isStr {
				return nil, fmt.Errorf("%w: omp narration field must be string", ErrStructuredProbeTypeMismatch)
			}
			continue
		}

		prop, allowed := schema.Properties[key]
		if !allowed {
			return nil, fmt.Errorf("%w: %q for tool %q", ErrStructuredProbeUnknownKey, key, canonical)
		}

		typedVal, err := decodeStrictProbeScalar(canonical, key, prop, valTok)
		if err != nil {
			return nil, err
		}
		parsedArgs[key] = typedVal
	}

	closeTok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrStructuredProbeMalformed, err)
	}
	if d, ok := closeTok.(json.Delim); !ok || d != '}' {
		return nil, fmt.Errorf("%w: expected closing brace", ErrStructuredProbeMalformed)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: trailing tokens after JSON object", ErrStructuredProbeMalformed)
	}

	out := &StructuredProbeArgs{
		ContractVersion: ProbeArgsContractV1,
		CanonicalTool:   canonical,
		Args:            parsedArgs,
		SchemaVersion:   schemaVersion,
		SourceSessions:  normSources,
	}
	if err := validateStructuredProbeArgsFields(out, schema); err != nil {
		return nil, err
	}
	out.CanonicalDigest = computeStructuredProbeArgsDigest(out)
	return out, nil
}

func decodeStrictProbeScalar(canonicalTool, key string, prop readProbePropSpec, tok json.Token) (StructuredProbeArgValue, error) {
	switch prop.Type {
	case "string":
		s, ok := tok.(string)
		if !ok {
			return StructuredProbeArgValue{}, fmt.Errorf("%w: %q expects string", ErrStructuredProbeTypeMismatch, key)
		}
		if !isSafeProbeStringArg(canonicalTool, key, s) {
			return StructuredProbeArgValue{}, fmt.Errorf("%w: %q", ErrStructuredProbeUnsafeValue, key)
		}
		return StructuredProbeArgValue{Kind: ProbeArgString, String: s}, nil
	case "integer":
		num, ok := tok.(json.Number)
		if !ok {
			return StructuredProbeArgValue{}, fmt.Errorf("%w: %q expects integer", ErrStructuredProbeTypeMismatch, key)
		}
		rawNum := num.String()
		if strings.ContainsAny(rawNum, ".eE") {
			return StructuredProbeArgValue{}, fmt.Errorf("%w: %q expects integer without fractional/exponent part", ErrStructuredProbeTypeMismatch, key)
		}
		n, err := strconv.ParseInt(rawNum, 10, 64)
		if err != nil {
			return StructuredProbeArgValue{}, fmt.Errorf("%w: %q invalid int64", ErrStructuredProbeTypeMismatch, key)
		}
		if (prop.HasMin && n < prop.Min) || (prop.HasMax && n > prop.Max) {
			return StructuredProbeArgValue{}, fmt.Errorf("%w: %q=%d out of Core toolset bounds", ErrStructuredProbeOutOfRange, key, n)
		}
		return StructuredProbeArgValue{Kind: ProbeArgInteger, Integer: &n}, nil
	case "boolean":
		b, ok := tok.(bool)
		if !ok {
			return StructuredProbeArgValue{}, fmt.Errorf("%w: %q expects boolean", ErrStructuredProbeTypeMismatch, key)
		}
		return StructuredProbeArgValue{Kind: ProbeArgBoolean, Boolean: &b}, nil
	default:
		return StructuredProbeArgValue{}, fmt.Errorf("%w: unsupported schema type %q", ErrStructuredProbeTypeMismatch, prop.Type)
	}
}

func validateStructuredProbeArgsFields(pa *StructuredProbeArgs, schema readProbeToolSchema) error {
	if len(pa.Args) == 0 {
		return fmt.Errorf("%w: empty probe arguments", ErrStructuredProbeMissingReq)
	}
	for k, v := range pa.Args {
		prop, ok := schema.Properties[k]
		if !ok {
			return fmt.Errorf("%w: %q", ErrStructuredProbeUnknownKey, k)
		}
		switch prop.Type {
		case "string":
			if v.Kind != ProbeArgString || v.Integer != nil || v.Boolean != nil {
				return fmt.Errorf("%w: %q must hold string value only", ErrStructuredProbeTypeMismatch, k)
			}
			if !isSafeProbeStringArg(pa.CanonicalTool, k, v.String) {
				return fmt.Errorf("%w: %q", ErrStructuredProbeUnsafeValue, k)
			}
		case "integer":
			if v.Kind != ProbeArgInteger || v.Integer == nil || v.String != "" || v.Boolean != nil {
				return fmt.Errorf("%w: %q must hold integer value only", ErrStructuredProbeTypeMismatch, k)
			}
			n := *v.Integer
			if (prop.HasMin && n < prop.Min) || (prop.HasMax && n > prop.Max) {
				return fmt.Errorf("%w: %q=%d out of Core toolset bounds", ErrStructuredProbeOutOfRange, k, n)
			}
		case "boolean":
			if v.Kind != ProbeArgBoolean || v.Boolean == nil || v.String != "" || v.Integer != nil {
				return fmt.Errorf("%w: %q must hold boolean value only", ErrStructuredProbeTypeMismatch, k)
			}
		default:
			return fmt.Errorf("%w: unsupported schema type %q", ErrStructuredProbeTypeMismatch, prop.Type)
		}
	}
	for _, req := range schema.Required {
		if _, ok := pa.Args[req]; !ok {
			return fmt.Errorf("%w: %q", ErrStructuredProbeMissingReq, req)
		}
	}
	// Cross-field invariant for read_file: when both start_line and end_line are set, start_line <= end_line.
	if pa.CanonicalTool == "read_file" {
		if sVal, hasStart := pa.Args["start_line"]; hasStart {
			if eVal, hasEnd := pa.Args["end_line"]; hasEnd && *sVal.Integer > *eVal.Integer {
				return fmt.Errorf("%w: start_line %d > end_line %d", ErrStructuredProbeOutOfRange, *sVal.Integer, *eVal.Integer)
			}
		}
	}
	return nil
}

func computeStructuredProbeArgsDigest(pa *StructuredProbeArgs) string {
	var b strings.Builder
	fmt.Fprintf(&b, "v=%d\x00tool=%s\x00schemaVer=%d\x00", pa.ContractVersion, pa.CanonicalTool, pa.SchemaVersion)
	keys := make([]string, 0, len(pa.Args))
	for k := range pa.Args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := pa.Args[k]
		switch v.Kind {
		case ProbeArgString:
			fmt.Fprintf(&b, "k=%d:%s\x00t=string\x00v=%d:%s\x00", len(k), k, len(v.String), v.String)
		case ProbeArgInteger:
			fmt.Fprintf(&b, "k=%d:%s\x00t=integer\x00v=%d\x00", len(k), k, *v.Integer)
		case ProbeArgBoolean:
			fmt.Fprintf(&b, "k=%d:%s\x00t=boolean\x00v=%t\x00", len(k), k, *v.Boolean)
		}
	}
	srcs := slices.Clone(pa.SourceSessions)
	sort.Strings(srcs)
	for _, s := range srcs {
		fmt.Fprintf(&b, "src=%d:%s\x00", len(s), s)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// ValidateStructuredProbeArgs verifies that pa is a valid, untampered, Core-toolset-schema-compliant
// StructuredProbeArgs bound to expectedTool, expectedSchemaVersion, and complete expectedSources.
func ValidateStructuredProbeArgs(pa *StructuredProbeArgs, expectedTool string, expectedSchemaVersion int64, expectedSources []string) error {
	if pa == nil {
		return ErrStructuredProbeMissingRaw
	}
	if pa.ContractVersion != ProbeArgsContractV1 {
		return fmt.Errorf("%w: contractVersion=%d", ErrStructuredProbeVersion, pa.ContractVersion)
	}
	canonical, schema, ok := canonicalReadProbeTool(expectedTool)
	if !ok {
		return fmt.Errorf("%w: %q", ErrStructuredProbeInvalidTool, expectedTool)
	}
	if pa.CanonicalTool != canonical {
		return fmt.Errorf("%w: probeArgs tool %q != expected canonical tool %q", ErrStructuredProbeInvalidTool, pa.CanonicalTool, canonical)
	}
	if expectedSchemaVersion <= 0 || pa.SchemaVersion != expectedSchemaVersion {
		return fmt.Errorf("%w: probeArgs schemaVersion=%d != expected=%d", ErrStructuredProbeVersion, pa.SchemaVersion, expectedSchemaVersion)
	}
	normPA, err := normalizeProvenanceSessions(pa.SourceSessions)
	if err != nil {
		return err
	}
	if !slices.Equal(pa.SourceSessions, normPA) {
		return fmt.Errorf("%w: probeArgs sourceSessions must be sorted and unique", ErrStructuredProbeProvenance)
	}
	if len(expectedSources) > 0 {
		normExp, err := normalizeProvenanceSessions(expectedSources)
		if err != nil {
			return err
		}
		if !slices.Equal(normPA, normExp) {
			return fmt.Errorf("%w: probeArgs sourceSessions does not match complete provenance closure", ErrStructuredProbeProvenance)
		}
	}
	if err := validateStructuredProbeArgsFields(pa, schema); err != nil {
		return err
	}
	wantDigest := computeStructuredProbeArgsDigest(pa)
	if pa.CanonicalDigest == "" || pa.CanonicalDigest != wantDigest {
		return ErrStructuredProbeDigest
	}
	return nil
}

// RebindStructuredProbeArgsProvenance validates the existing StructuredProbeArgs (including its
// original CanonicalDigest so tampered arguments can NEVER be blessed with a fresh digest), then
// updates SchemaVersion, SourceSessions, and CanonicalDigest on a clone and publishes only after
// full validation succeeds.
func RebindStructuredProbeArgsProvenance(pa *StructuredProbeArgs, schemaVersion int64, sourceSessions []string) error {
	if pa == nil {
		return ErrStructuredProbeMissingRaw
	}
	// Verify existing probe integrity BEFORE allowing any version/provenance rebind.
	if err := ValidateStructuredProbeArgs(pa, pa.CanonicalTool, pa.SchemaVersion, nil); err != nil {
		return err
	}
	if schemaVersion <= 0 {
		return fmt.Errorf("%w: schemaVersion=%d", ErrStructuredProbeVersion, schemaVersion)
	}
	// Monotonic provenance closure: rebinding may add new provenance sessions but MUST NEVER
	// drop any existing SourceSessions already bound to the probe.
	mergedSources := make([]string, 0, len(pa.SourceSessions)+len(sourceSessions))
	mergedSources = append(mergedSources, pa.SourceSessions...)
	mergedSources = append(mergedSources, sourceSessions...)
	norm, err := normalizeProvenanceSessions(mergedSources)
	if err != nil {
		return err
	}
	clone := pa.Clone()
	clone.ContractVersion = ProbeArgsContractV1
	clone.SchemaVersion = schemaVersion
	clone.SourceSessions = norm
	clone.CanonicalDigest = computeStructuredProbeArgsDigest(clone)
	if err := ValidateStructuredProbeArgs(clone, clone.CanonicalTool, schemaVersion, norm); err != nil {
		return err
	}
	*pa = *clone
	return nil
}

// RenderDisplayProbeTemplate renders a bounded, human-readable display string from validated
// StructuredProbeArgs. Display-only: NEVER parsed back as machine-authoritative parameters.
func RenderDisplayProbeTemplate(pa *StructuredProbeArgs) string {
	if pa == nil || pa.CanonicalTool == "" {
		return ""
	}
	keys := make([]string, 0, len(pa.Args))
	for k := range pa.Args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v := pa.Args[k]
		switch v.Kind {
		case ProbeArgString:
			parts = append(parts, fmt.Sprintf("%s=%q", k, v.String))
		case ProbeArgInteger:
			if v.Integer != nil {
				parts = append(parts, fmt.Sprintf("%s=%d", k, *v.Integer))
			}
		case ProbeArgBoolean:
			if v.Boolean != nil {
				parts = append(parts, fmt.Sprintf("%s=%t", k, *v.Boolean))
			}
		}
	}
	rendered := fmt.Sprintf("%s(%s)", pa.CanonicalTool, strings.Join(parts, ", "))
	if len(rendered) > 240 {
		rendered = cutUTF8Head(rendered, 240)
	}
	return rendered
}

// collectSchemaProvenanceClosure gathers all provenance sessions bound to a DiagnosticRepairSchema
// (ProvenanceSessions + Counterexamples + ProbeArgs.SourceSessions, failing closed on any invalid ID).
func collectSchemaProvenanceClosure(s DiagnosticRepairSchema) ([]string, error) {
	seen := make(map[string]bool)
	capHint := len(s.ProvenanceSessions) + len(s.Counterexamples)
	if s.Probe.ProbeArgs != nil {
		capHint += len(s.Probe.ProbeArgs.SourceSessions)
	}
	out := make([]string, 0, capHint)
	add := func(id string) error {
		if !reSafeLocatorID.MatchString(id) {
			return fmt.Errorf("%w: invalid provenance session id", ErrStructuredProbeProvenance)
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
		return nil
	}
	for _, sid := range s.ProvenanceSessions {
		if err := add(sid); err != nil {
			return nil, err
		}
	}
	for _, ce := range s.Counterexamples {
		if err := add(ce.SessionID); err != nil {
			return nil, err
		}
	}
	if s.Probe.ProbeArgs != nil {
		for _, sid := range s.Probe.ProbeArgs.SourceSessions {
			if err := add(sid); err != nil {
				return nil, err
			}
		}
	}
	if len(out) == 0 {
		return nil, ErrStructuredProbeProvenance
	}
	sort.Strings(out)
	return out, nil
}

// MigrateLegacyDiagnosticSchema enforces ACI-P2-01 legacy schema migration without fabricating
// parameters from flattened CommandTemplate strings:
//   - Schemas with valid StructuredProbeArgs remain eligible (needsRevalidation=false).
//   - Schemas with only flattened CommandTemplate (ProbeArgs==nil) are marked LegacyUnstructured=true
//     and downgraded from candidate/validated to SchemaNeedsRevision (needsRevalidation=true).
//   - Schemas with malformed/tampered ProbeArgs fail closed with error and are marked for revalidation.
func MigrateLegacyDiagnosticSchema(s DiagnosticRepairSchema) (migrated DiagnosticRepairSchema, needsRevalidation bool, err error) {
	migrated = s
	if s.Probe.ProbeArgs == nil {
		migrated.Probe.LegacyUnstructured = true
		if migrated.State == SchemaCandidate || migrated.State == SchemaValidated {
			migrated.State = SchemaNeedsRevision
		}
		return migrated, true, nil
	}
	prov, provErr := collectSchemaProvenanceClosure(s)
	if provErr != nil {
		migrated.Probe.ProbeArgs = nil
		migrated.Probe.LegacyUnstructured = true
		if migrated.State == SchemaCandidate || migrated.State == SchemaValidated {
			migrated.State = SchemaNeedsRevision
		}
		return migrated, true, provErr
	}
	if valErr := ValidateStructuredProbeArgs(s.Probe.ProbeArgs, s.Probe.Tool, s.DefinitionVersion, prov); valErr != nil {
		migrated.Probe.ProbeArgs = nil
		migrated.Probe.LegacyUnstructured = true
		if migrated.State == SchemaCandidate || migrated.State == SchemaValidated {
			migrated.State = SchemaNeedsRevision
		}
		return migrated, true, valErr
	}
	migrated.Probe.ProbeArgs = s.Probe.ProbeArgs.Clone()
	migrated.Probe.LegacyUnstructured = false
	migrated.Probe.CommandTemplate = RenderDisplayProbeTemplate(migrated.Probe.ProbeArgs)
	return migrated, false, nil
}
