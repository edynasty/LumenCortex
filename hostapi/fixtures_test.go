package hostapi_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// addFixtures writes the wire fixture of a contract type that has none. It never rewrites an existing
// fixture: fixtures are the wire a released v1 client or server already speaks, so they are
// append-only. A fixture that no longer decodes is a breaking change, not a fixture to regenerate.
var addFixtures = flag.Bool("add-fixtures", false, "write missing Host API 1.4 fixtures (never overwrites)")

const fixtureDir = "testdata/v1"
const fixtureV11Dir = "testdata/v1.1"
const fixtureV12Dir = "testdata/v1.2"
const fixtureV13Dir = "testdata/v1.3"
const fixtureV14Dir = "testdata/v1.4"

func fixtureDirectory(name string) string {
	switch {
	case v14DTOs[name]:
		return fixtureV14Dir
	case v13DTOs[name]:
		return fixtureV13Dir
	case v12DTOs[name]:
		return fixtureV12Dir
	case v11DTOs[name]:
		return fixtureV11Dir
	default:
		return fixtureDir
	}
}

// HP-G02/HP-G05: every contract type has a committed v1 wire fixture with every field set. The current
// DTO must decode it strictly (no field renamed, removed or retyped) and encode it back to the same
// JSON (no field silently dropped or reshaped). A response fixture with an added unknown field must
// still decode, as a newer server's response does for an older client.
func TestV1WireFixturesStillDecode(t *testing.T) {
	names := make([]string, 0, len(dtos))
	for name := range dtos {
		names = append(names, name)
	}
	sort.Strings(names)
	requests := map[string]bool{}
	for _, m := range hostapi.Catalog() {
		requests[m.Request] = true
	}
	for _, name := range names {
		typ := dtos[name]
		dir := fixtureDirectory(name)
		path := filepath.Join(dir, name+".json")
		want, err := os.ReadFile(path)
		if os.IsNotExist(err) && *addFixtures && dir == fixtureV14Dir {
			v := reflect.New(typ)
			fill(v.Elem(), 0)
			raw, err := json.MarshalIndent(v.Interface(), "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v (add with -add-fixtures)", name, err)
		}
		v := reflect.New(typ)
		dec := json.NewDecoder(bytes.NewReader(want))
		dec.DisallowUnknownFields()
		if err := dec.Decode(v.Interface()); err != nil {
			t.Fatalf("%s: the v1 fixture no longer decodes strictly: %v", name, err)
		}
		got, err := json.Marshal(v.Interface())
		if err != nil {
			t.Fatal(err)
		}
		var a, b any
		if err := json.Unmarshal(want, &a); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(got, &b); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("%s: the v1 fixture does not round-trip:\nfixture %s\ncurrent %s", name, want, got)
		}
		if !requests[name] {
			obj, ok := a.(map[string]any)
			if !ok {
				t.Fatalf("%s: fixture is not an object", name)
			}
			obj["fieldFromANewerServer"] = map[string]any{"x": 1}
			newer, _ := json.Marshal(obj)
			if err := json.Unmarshal(newer, reflect.New(typ).Interface()); err != nil {
				t.Fatalf("%s: a response with an added field does not decode: %v", name, err)
			}
		}
	}
	for _, dir := range []string{fixtureDir, fixtureV11Dir, fixtureV12Dir, fixtureV13Dir, fixtureV14Dir} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			name := e.Name()[:len(e.Name())-len(filepath.Ext(e.Name()))]
			if _, ok := dtos[name]; !ok || fixtureDirectory(name) != dir {
				t.Fatalf("unexpected fixture %s/%s", dir, e.Name())
			}
		}
	}
}

// fill sets every field of v to a deterministic non-zero value, one element per slice and map, so a
// fixture exercises every field the type has.
func fill(v reflect.Value, depth int) {
	if depth > 8 {
		return
	}
	switch v.Type() {
	case timeType:
		v.Set(reflect.ValueOf(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)))
		return
	case rawType:
		v.Set(reflect.ValueOf(json.RawMessage(`{"k":1}`)))
		return
	}
	switch v.Kind() {
	case reflect.String:
		if values, ok := openEnums[v.Type()]; ok && len(values) > 0 {
			v.SetString(values[0])
			return
		}
		v.SetString(fmt.Sprintf("%s-%d", v.Type().Name(), depth))
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(int64(depth + 1))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(depth + 1))
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1.5)
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		fill(p.Elem(), depth+1)
		v.Set(p)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		fill(s.Index(0), depth+1)
		v.Set(s)
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		k, e := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(k, depth+1)
		fill(e, depth+1)
		m.SetMapIndex(k, e)
		v.Set(m)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			fill(v.Field(i), depth+1)
		}
	}
}
