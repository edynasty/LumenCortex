package hostapi_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"go/build"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// updateSchema regenerates schema/host-api-v1.json. A regenerated schema is a contract change: its diff
// is reviewed like code, and a removal or narrowing of v1 needs a new major.
var updateSchema = flag.Bool("update-schema", false, "regenerate schema/host-api-v1.json")

const schemaPath = "schema/host-api-v1.json"

// dtos are the named types of the contract, by the names the catalog uses. Every type the catalog
// names must be here, and every type reachable from them must belong to this package or be one of the
// standard encodings allowed below.
var dtos = map[string]reflect.Type{}

func register(vs ...any) {
	for _, v := range vs {
		t := reflect.TypeOf(v)
		dtos[t.Name()] = t
	}
}

func init() {
	register(
		hostapi.HandshakeRequest{}, hostapi.HandshakeResponse{}, hostapi.DescribeWorkspaceRequest{}, hostapi.WorkspaceView{},
		hostapi.CreateSessionRequest{}, hostapi.SessionView{}, hostapi.ListSessionsRequest{}, hostapi.SessionPage{},
		hostapi.GetSessionRequest{}, hostapi.MessagesRequest{}, hostapi.MessagePage{}, hostapi.UpdateSessionUIRequest{},
		hostapi.DeleteSessionRequest{}, hostapi.DeleteSessionResult{}, hostapi.StartExecutionRequest{}, hostapi.CommandReceipt{},
		hostapi.CancelExecutionRequest{}, hostapi.CancelExecutionResult{}, hostapi.GetExecutionRequest{}, hostapi.RunView{},
		hostapi.ReceiptRequest{}, hostapi.ListJobsRequest{}, hostapi.JobPage{}, hostapi.JobRequest{}, hostapi.JobView{},
		hostapi.JobOutputView{}, hostapi.TaskStateRequest{}, hostapi.TaskStateView{}, hostapi.QueryEventsRequest{},
		hostapi.EventPage{}, hostapi.SubscribeEventsRequest{}, hostapi.StreamItem{}, hostapi.ToolCapabilitiesRequest{},
		hostapi.ToolCapabilityList{}, hostapi.ReadFileRequest{}, hostapi.FileView{}, hostapi.CheckApprovalRequest{},
		hostapi.CheckApprovalView{}, hostapi.ApproveChecksRequest{}, hostapi.PluginsRequest{}, hostapi.PluginCatalogView{},
		hostapi.SubagentTreeRequest{}, hostapi.SubagentTree{},
		// Shapes that are not a method's top-level type.
		hostapi.Error{}, hostapi.CursorExpiredDetails{}, hostapi.EventEnvelope{},
	)
	codes := hostapi.Codes()
	names := make([]string, len(codes))
	for i, c := range codes {
		names[i] = string(c)
	}
	openEnums[reflect.TypeOf(hostapi.Code(""))] = names
}

// openEnums are the string enums of v1 with their defined values. They are open: a client must accept
// a value it does not know and treat it conservatively (unknown status is not terminal, unknown job
// state may be active, unknown code follows its retry class or INTERNAL's).
var openEnums = map[reflect.Type][]string{
	reflect.TypeOf(hostapi.SessionStatus("")): {"created", "running", "waiting_gate", "interrupted", "failed", "completed"},
	reflect.TypeOf(hostapi.JobState("")):      {"queued", "running", "completed", "failed", "timed_out", "cancelled", "outcome_unknown"},
	reflect.TypeOf(hostapi.ReceiptPhase("")):  {"rejected", "admitted", "settled"},
	reflect.TypeOf(hostapi.Outcome("")):       {"succeeded", "failed", "cancelled", "outcome_unknown"},
	reflect.TypeOf(hostapi.Policy("")):        {"read-only", "workspace", "full"},
	reflect.TypeOf(hostapi.Retry("")):         {"never", "same_command", "after_refresh", "after_reconcile"},
	reflect.TypeOf(hostapi.Code("")):          nil, // filled from Codes()
}

var (
	timeType = reflect.TypeOf(time.Time{})
	rawType  = reflect.TypeOf(json.RawMessage{})
)

// HP-G01: the contract never exposes a Core type. Every reachable field type is this package's own, a
// basic kind, time.Time or json.RawMessage; no pointer to an Engine, store, database, provider or an
// internal state structure can be named by a client.
func TestDTOsExposeNoCoreTypes(t *testing.T) {
	seen := map[reflect.Type]bool{}
	var walk func(path string, typ reflect.Type)
	walk = func(path string, typ reflect.Type) {
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			if typ == rawType {
				return
			}
			walk(path, typ.Elem())
			return
		case reflect.Map:
			walk(path+"[key]", typ.Key())
			walk(path+"[]", typ.Elem())
			return
		case reflect.Interface, reflect.Func, reflect.Chan, reflect.UnsafePointer, reflect.Uintptr, reflect.Complex64, reflect.Complex128:
			t.Fatalf("%s: kind %s cannot be part of a wire contract", path, typ.Kind())
		}
		if typ == timeType {
			return
		}
		if pkg := typ.PkgPath(); pkg != "" && pkg != "github.com/edynasty/LumenCortex/hostapi" {
			t.Fatalf("%s: type %s comes from %s", path, typ, pkg)
		}
		if typ.Kind() != reflect.Struct || seen[typ] {
			return
		}
		seen[typ] = true
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			if !f.IsExported() {
				t.Fatalf("%s.%s: unexported field in a DTO", path, f.Name)
			}
			if f.Tag.Get("json") == "" || f.Tag.Get("json") == "-" {
				t.Fatalf("%s.%s: DTO field without a JSON name", path, f.Name)
			}
			walk(path+"."+f.Name, f.Type)
		}
	}
	for _, m := range hostapi.Catalog() {
		for _, name := range []string{m.Request, m.Response} {
			typ, ok := dtos[name]
			if !ok {
				t.Fatalf("catalog method %s names unregistered type %s", m.Name, name)
			}
			walk(name, typ)
		}
	}
	for name, typ := range dtos {
		walk(name, typ)
	}
}

// hostapi and hostclient compile against the standard library and hostapi only, so a host built on
// them cannot reach Core internals and keeps compiling when Core moves behind a daemon.
func TestContractPackagesImportOnlyTheStandardLibrary(t *testing.T) {
	for dir, allowed := range map[string][]string{".": nil, "../hostclient": {"github.com/edynasty/LumenCortex/hostapi"}} {
		pkg, err := build.ImportDir(dir, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range pkg.Imports {
			first, _, _ := strings.Cut(imp, "/")
			if !strings.Contains(first, ".") {
				continue // standard library
			}
			ok := false
			for _, a := range allowed {
				ok = ok || imp == a
			}
			if !ok {
				t.Fatalf("%s imports %s", pkg.ImportPath, imp)
			}
		}
	}
}

// The catalog is closed and consistent: unique names, known kinds, every method's capability supported,
// no capability both supported and unsupported, and every code with a fixed retry class and message.
func TestCatalogIsConsistent(t *testing.T) {
	names := map[string]bool{}
	supported := map[string]bool{}
	for _, c := range hostapi.SupportedCapabilities() {
		supported[c] = true
	}
	for _, m := range hostapi.Catalog() {
		if names[m.Name] {
			t.Fatalf("duplicate method %s", m.Name)
		}
		names[m.Name] = true
		if m.Kind != hostapi.KindQuery && m.Kind != hostapi.KindCommand && m.Kind != hostapi.KindStream {
			t.Fatalf("%s: kind %q", m.Name, m.Kind)
		}
		if !supported[m.Capability] || m.Since != "1.0" {
			t.Fatalf("%s: capability %s since %s", m.Name, m.Capability, m.Since)
		}
		if got, ok := hostapi.LookupMethod(m.Name); !ok || got != m {
			t.Fatalf("lookup %s", m.Name)
		}
	}
	for c, reason := range hostapi.UnsupportedCapabilities() {
		if supported[c] || reason == "" {
			t.Fatalf("capability %s is both supported and unsupported, or has no reason", c)
		}
	}
	for _, c := range hostapi.Codes() {
		e := hostapi.NewError(c, "")
		if e.Message == "" || e.Retry != c.DefaultRetry() || e.Retry == "" {
			t.Fatalf("code %s: %+v", c, e)
		}
	}
	if hostapi.Code("FUTURE_CODE").Known() {
		t.Fatal("an unknown code is known")
	}
	if c := hostapi.CodeOf(os.ErrNotExist); c != hostapi.CodeInternal {
		t.Fatalf("a foreign error maps to %s", c)
	}
}

// Unknown enum values are tolerated and handled conservatively.
func TestUnknownEnumValuesAreConservative(t *testing.T) {
	if s := hostapi.SessionStatus("paused"); s.Known() || s.Terminal() {
		t.Fatal("an unknown session status is known or terminal")
	}
	if s := hostapi.JobState("suspended"); s.Known() || !s.Active() {
		t.Fatal("an unknown job state is known or inactive")
	}
	var v hostapi.SessionView
	if err := json.Unmarshal([]byte(`{"sessionId":"s","status":"paused","goal":"g","kind":"fork","futureField":{"x":1}}`), &v); err != nil {
		t.Fatalf("a response with unknown fields and values does not decode: %v", err)
	}
	if v.Status != "paused" || v.Kind != "fork" {
		t.Fatalf("decoded %+v", v)
	}
}

// HP-G02/HP-G05: the machine-readable schema is generated from the Go DTOs and must equal the committed
// file. A change to any DTO, enum, code, method or limit fails here until the schema is regenerated
// with -update-schema and the diff reviewed.
func TestSchemaMatchesTheDTOs(t *testing.T) {
	got, err := json.MarshalIndent(generateSchema(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if *updateSchema {
		if err := os.MkdirAll(filepath.Dir(schemaPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(schemaPath, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatalf("%v (run go test ./hostapi -run TestSchemaMatchesTheDTOs -update-schema and review the diff)", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is out of date with the DTOs: regenerate with -update-schema and review the diff", schemaPath)
	}
}

func generateSchema() map[string]any {
	requests := map[string]bool{}
	for _, m := range hostapi.Catalog() {
		requests[m.Request] = true
	}
	codes := hostapi.Codes()
	codeSpecs := make([]map[string]string, 0, len(codes))
	for _, c := range codes {
		codeSpecs = append(codeSpecs, map[string]string{"code": string(c), "retry": string(c.DefaultRetry()), "message": hostapi.NewError(c, "").Message})
	}
	defs := map[string]any{}
	var define func(typ reflect.Type) map[string]any
	define = func(typ reflect.Type) map[string]any {
		if typ == timeType {
			return map[string]any{"type": "string", "format": "date-time"}
		}
		if typ == rawType {
			return map[string]any{"description": "any JSON value"}
		}
		if values, ok := openEnums[typ]; ok {
			return map[string]any{"type": "string", "x-open-enum": values}
		}
		switch typ.Kind() {
		case reflect.Pointer:
			return define(typ.Elem())
		case reflect.Slice, reflect.Array:
			return map[string]any{"type": "array", "items": define(typ.Elem())}
		case reflect.Map:
			return map[string]any{"type": "object", "additionalProperties": define(typ.Elem())}
		case reflect.String:
			return map[string]any{"type": "string"}
		case reflect.Bool:
			return map[string]any{"type": "boolean"}
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			return map[string]any{"type": "integer"}
		case reflect.Float32, reflect.Float64:
			return map[string]any{"type": "number"}
		case reflect.Struct:
			name := typ.Name()
			if _, ok := defs[name]; !ok {
				defs[name] = nil // reserve against recursion
				props := map[string]any{}
				var required []string
				for i := 0; i < typ.NumField(); i++ {
					f := typ.Field(i)
					jname, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
					props[jname] = define(f.Type)
					if !strings.Contains(opts, "omitempty") {
						required = append(required, jname)
					}
				}
				sort.Strings(required)
				d := map[string]any{"type": "object", "properties": props, "required": required}
				if requests[name] || name == "Scope" || name == "Preconditions" || name == "WorktreeDiscard" {
					// Requests are decoded strictly: an unknown field is INVALID_ARGUMENT.
					d["additionalProperties"] = false
				}
				defs[name] = d
			}
			return map[string]any{"$ref": "#/$defs/" + name}
		}
		panic("unsupported kind " + typ.Kind().String())
	}
	names := make([]string, 0, len(dtos))
	for name := range dtos {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		define(dtos[name])
	}
	unsupported := hostapi.UnsupportedCapabilities()
	unsupportedNames := make([]string, 0, len(unsupported))
	for name := range unsupported {
		unsupportedNames = append(unsupportedNames, name)
	}
	sort.Strings(unsupportedNames)
	unsupportedList := make([]map[string]string, 0, len(unsupported))
	for _, name := range unsupportedNames {
		unsupportedList = append(unsupportedList, map[string]string{"name": name, "reason": unsupported[name]})
	}
	return map[string]any{
		"$schema":    "https://json-schema.org/draft/2020-12/schema",
		"$id":        hostapi.SchemaID,
		"hostApi":    hostapi.APIVersion,
		"methods":    hostapi.Catalog(),
		"errors":     codeSpecs,
		"limits":     map[string]int{"maxRequestBytes": hostapi.MaxRequestBytes, "maxMessageContentBytes": hostapi.MaxMessageContentBytes, "maxPageBytes": hostapi.MaxPageBytes, "maxPageItems": hostapi.MaxPageItems, "maxEventDataBytes": hostapi.MaxEventDataBytes},
		"events":     map[string]any{"supportedSchema": hostapi.SupportedEventSchema, "reliability": []string{hostapi.ReliabilityDurable, hostapi.ReliabilityLive}, "streamItemKinds": []string{hostapi.StreamEvent, hostapi.StreamGap}},
		"transports": []string{hostapi.TransportEmbedded},
		"capabilities": map[string]any{
			"supported":   hostapi.SupportedCapabilities(),
			"unsupported": unsupportedList,
		},
		"receiptDurability": []string{hostapi.ReceiptDurabilityProcess},
		"$defs":             defs,
	}
}
