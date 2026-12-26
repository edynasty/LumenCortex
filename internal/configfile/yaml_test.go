package configfile

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSelectConfigFormat(t *testing.T) {
	for _, stem := range []string{"lumencortex", "mcp"} {
		dir := t.TempDir()
		base := filepath.Join(dir, stem)
		for _, ext := range []string{".json", ".yaml", ".yml"} {
			if got, err := Select(base + ext); err != nil || got != base+ext {
				t.Fatalf("missing %s: %q, %v", ext, got, err)
			}
		}
		for _, ext := range []string{".yml", ".yaml", ".json"} {
			if err := os.WriteFile(base+ext, []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := Select(base + ".json")
			if ext == ".json" {
				if err == nil || !strings.Contains(err.Error(), stem+".yaml") || !strings.Contains(err.Error(), stem+".json") || !strings.Contains(err.Error(), "keep only one") {
					t.Fatalf("ambiguous config: %q, %v", got, err)
				}
			} else if err != nil || got != base+ext {
				t.Fatalf("select %s: %q, %v", ext, got, err)
			}
		}
	}
}

func TestYAMLRejectsNonJSONWithoutValues(t *testing.T) {
	for _, doc := range []string{
		"", "# comment only", "- PRIVATE", "PRIVATE", "{}\n---\n{}", "{}\n---\n",
		"key: [PRIVATE", "key: !!binary UFJJVkFURQ==", "key: !PRIVATE value", "key: !!bool PRIVATE",
		"key: &PRIVATE value\nother: *PRIVATE", "key: *PRIVATE", "<<: {key: PRIVATE}",
		"1: PRIVATE", "true: PRIVATE", "? [PRIVATE]\n: value", "key: .inf", "key: .NaN",
		"key: 2025-03-04", "key: {PRIVATE: one, 'PRIVATE': two}", "key: [{x: PRIVATE, x: two}]",
	} {
		_, err := JSON("config.yml", []byte(doc))
		if err == nil || strings.Contains(err.Error(), "PRIVATE") || strings.Contains(err.Error(), "UFJJVkFURQ") {
			t.Errorf("expected sanitized rejection for %q, got %v", doc, err)
		}
	}
}

func TestYAMLHeaderSurvivesRemovingFirstKey(t *testing.T) {
	out, err := Encode("mcp.yml", []byte("# managed locally\nremove: true\n"), []byte(`{"added":true}`))
	if err != nil || !bytes.Contains(out, []byte("# managed locally")) || bytes.Contains(out, []byte("remove:")) {
		t.Fatalf("lost header or retained deleted key: %s, %v", out, err)
	}
}

func TestYAMLPopulatedEmptyCollectionsUseBlockStyle(t *testing.T) {
	data := []byte(`{"agents":{"ask":{"effort":"high","enabled":true}},"roles":{"smol":"p/m"},"args":["one","two"],"keep":["new"]}`)
	for _, before := range []string{"{}\n", "agents: {} # comment\nroles: {}\nargs: []\nkeep: [old]\n"} {
		out, err := Encode("lumencortex.yaml", []byte(before), data)
		if err != nil {
			t.Fatal(err)
		}
		for _, block := range []string{"agents:\n", "  ask:\n    effort: high\n    enabled: true", "roles:\n  smol: p/m", "args:\n  - one\n  - two"} {
			if !bytes.Contains(out, []byte(block)) {
				t.Errorf("missing block %q:\n%s", block, out)
			}
		}
		if strings.Contains(before, "[old]") && (!bytes.Contains(out, []byte("keep: [new]")) || !bytes.Contains(out, []byte("# comment\n  ask:"))) {
			t.Errorf("lost a comment or explicit non-empty flow list:\n%s", out)
		}
	}
}

func TestYAMLSequenceCommentsFollowRetainedValues(t *testing.T) {
	prev := []byte(`args:
  - drop # obsolete
  - 'x' # first
  - last # moved
  - x # second
command: [run]
`)
	data := []byte(`{"args":["new","x","x","last"],"command":"run"}`)
	out, err := Encode("mcp.yaml", prev, data)
	if err != nil {
		t.Fatal(err)
	}
	want := `args:
  - new
  - 'x' # first
  - x # second
  - last # moved
command: run
`
	if string(out) != want {
		t.Fatalf("comments, quotes or scalar shape changed:\n%s", out)
	}
}

func TestYAMLEncodePreservesTypesAndEditsCollections(t *testing.T) {
	prev := []byte("# owner\nz: [keep, change, remove] # list\nconfig:\n  a: 'before' # note\n  b: |\n    line 1\n    line 2\n  obsolete: gone\n")
	data := []byte(`{"z":["keep","true"],"config":{"a":"after","b":"new\ntext\n","null":null},"enabled":false,"size":9007199254740993,"args":["yes","2026-01-02","@role","{env:KEY}","01",0.25]}`)
	out, err := Encode("mcp.yaml", prev, data)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"# owner", "# list", "a: 'after' # note", "b: |\n    new\n    text"} {
		if !bytes.Contains(out, []byte(s)) {
			t.Errorf("missing %q in:\n%s", s, out)
		}
	}
	if bytes.Contains(out, []byte("obsolete")) || bytes.Contains(out, []byte("remove")) || bytes.Index(out, []byte("z:")) > bytes.Index(out, []byte("config:")) {
		t.Fatalf("deletion or key order lost:\n%s", out)
	}
	raw, err := JSON("mcp.yaml", out)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(b []byte) any {
		d := json.NewDecoder(bytes.NewReader(b))
		d.UseNumber()
		var value any
		if err := d.Decode(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	if !reflect.DeepEqual(decode(raw), decode(data)) {
		t.Fatalf("YAML changed typed values: %s", raw)
	}
	if again, err := Encode("mcp.yaml", out, data); err != nil || !bytes.Equal(again, out) {
		t.Fatalf("no-op changed bytes:\n%s\n%v", again, err)
	}
}
