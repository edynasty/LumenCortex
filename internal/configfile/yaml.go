package configfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// JSON converts a single YAML object to the JSON data model. Do not propagate
// decoder errors: yaml.v3 diagnostics can quote credentials from the input.
func JSON(path string, raw []byte) ([]byte, error) {
	if !IsYAML(path) {
		return raw, nil
	}
	_, value, err := parseYAML(raw)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, errors.New("YAML contains a value not representable in JSON")
	}
	return data, nil
}

func parseYAML(raw []byte) (*yaml.Node, any, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var doc, extra yaml.Node
	if !utf8.Valid(raw) || dec.Decode(&doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil, errors.New("invalid YAML: expected one mapping document")
	}
	if dec.Decode(&extra) != io.EOF {
		return nil, nil, errors.New("invalid YAML: multiple documents or trailing content")
	}
	value, err := yamlValue(doc.Content[0])
	return &doc, value, err
}

func invalid(n *yaml.Node, reason string) error {
	return fmt.Errorf("invalid YAML at line %d, column %d: %s", n.Line, n.Column, reason)
}

// Walk the syntax tree, not a YAML map: implicit map-key conversions, merge
// keys and alias expansion must not change what the JSON schema sees.
func yamlValue(n *yaml.Node) (any, error) {
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		return nil, invalid(n, "anchors and aliases are not supported")
	}
	switch {
	case n.Kind == yaml.MappingNode && n.ShortTag() == "!!map":
		obj := make(map[string]any, len(n.Content)/2)
		for i := 0; i < len(n.Content); i += 2 {
			key := n.Content[i]
			if key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" || key.Anchor != "" {
				return nil, invalid(key, "mapping keys must be strings")
			}
			if _, exists := obj[key.Value]; exists {
				return nil, invalid(key, "duplicate mapping key")
			}
			v, err := yamlValue(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			obj[key.Value] = v
		}
		return obj, nil
	case n.Kind == yaml.SequenceNode && n.ShortTag() == "!!seq":
		items := make([]any, len(n.Content))
		for i, child := range n.Content {
			v, err := yamlValue(child)
			if err != nil {
				return nil, err
			}
			items[i] = v
		}
		return items, nil
	case n.Kind == yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!str":
			return n.Value, nil
		case "!!int", "!!float":
			// Preserve decimal integers beyond float64 precision. Other YAML
			// spellings (hex, separators, etc.) need native scalar resolution.
			if n.Style&yaml.TaggedStyle == 0 && json.Valid([]byte(n.Value)) {
				return json.Number(n.Value), nil
			}
			fallthrough
		case "!!bool", "!!null":
			var v any
			if n.Decode(&v) == nil {
				if f, ok := v.(float64); ok && (math.IsNaN(f) || math.IsInf(f, 0)) {
					return nil, invalid(n, "expected a finite number")
				}
				return v, nil
			}
		}
	}
	return nil, invalid(n, "expected a JSON-compatible value")
}

// Encode applies a complete JSON snapshot to the previous YAML syntax tree.
// Unchanged documents retain even their original whitespace and line endings.
func Encode(path string, previous, jsonBytes []byte) ([]byte, error) {
	return EncodeWithShape(path, previous, jsonBytes, nil)
}

// EncodeWithShape lets the schema owner restore equivalent YAML forms lost
// during JSON marshaling before both the no-op check and round-trip validation.
func EncodeWithShape(path string, previous, jsonBytes []byte, restore func(old, next map[string]any)) ([]byte, error) {
	if !IsYAML(path) {
		return jsonBytes, nil
	}
	var value map[string]any
	dec := json.NewDecoder(bytes.NewReader(jsonBytes))
	dec.UseNumber()
	if dec.Decode(&value) != nil || value == nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("expected one JSON object for YAML encoding")
	}
	doc := &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{}}}
	var oldValue any
	if previous != nil {
		var err error
		doc, oldValue, err = parseYAML(previous)
		if err != nil {
			return nil, err
		}
		if restore != nil {
			restore(oldValue.(map[string]any), value)
		}
		if reflect.DeepEqual(oldValue, value) {
			return previous, nil
		}
		// yaml.v3 may attach a file header to the first mapping key.
		if entries := doc.Content[0].Content; len(entries) > 0 {
			first := entries[0]
			if _, kept := value[first.Value]; !kept && first.HeadComment != "" {
				doc.HeadComment = strings.TrimSpace(doc.HeadComment + "\n" + first.HeadComment)
			}
		}
	}
	update(doc.Content[0], oldValue, value)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if enc.Encode(doc) != nil || enc.Close() != nil {
		return nil, errors.New("cannot encode YAML document")
	}
	// Quoting, folding and flow-style constraints must never silently alter
	// a validated value (in particular a command or credential reference).
	_, written, err := parseYAML(buf.Bytes())
	if err != nil || !reflect.DeepEqual(written, value) {
		return nil, errors.New("cannot preserve configuration values in YAML")
	}
	return buf.Bytes(), nil
}

func update(n *yaml.Node, previous, value any) {
	old := *n
	// Empty collections have no block spelling. Their braces/brackets do
	// not indicate a preference for flow style once entries are added.
	if old.Style&yaml.FlowStyle != 0 && len(old.Content) == 0 {
		mapping, _ := value.(map[string]any)
		sequence, _ := value.([]any)
		if len(mapping)+len(sequence) > 0 {
			old.Style &^= yaml.FlowStyle
			// A block has no closing delimiter. yaml.v3 would otherwise
			// attach a trailing comment to the next key, or lose it at EOF.
			if old.LineComment != "" {
				old.HeadComment = strings.TrimSpace(old.HeadComment + "\n" + old.LineComment)
				old.LineComment = ""
			}
		}
	}
	*n = yaml.Node{HeadComment: old.HeadComment, LineComment: old.LineComment, FootComment: old.FootComment}
	switch v := value.(type) {
	case map[string]any:
		n.Kind, n.Tag = yaml.MappingNode, "!!map"
		if old.Kind == n.Kind {
			n.Style = old.Style
			n.Content = old.Content[:0]
			before := previous.(map[string]any)
			for i := 0; i < len(old.Content); i += 2 {
				k, child := old.Content[i], old.Content[i+1]
				if next, ok := v[k.Value]; ok {
					update(child, before[k.Value], next)
					n.Content = append(n.Content, k, child)
				}
			}
		}
		if len(n.Content)/2 == len(v) {
			return
		}
		added := v
		if len(n.Content) > 0 {
			added = maps.Clone(v)
			for i := 0; i < len(n.Content); i += 2 {
				delete(added, n.Content[i].Value)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(added)) {
			key, child := new(yaml.Node), new(yaml.Node)
			key.SetString(name)
			update(child, nil, v[name])
			n.Content = append(n.Content, key, child)
		}
	case []any:
		n.Kind, n.Tag = yaml.SequenceNode, "!!seq"
		if old.Kind == n.Kind {
			n.Style = old.Style
			n.Content = old.Content
		}
		before, _ := previous.([]any)
		n.Content = updateSequence(n.Content, before, v)
	case string:
		n.SetString(v)
		if old.Kind == n.Kind && old.ShortTag() == "!!str" {
			n.Style = old.Style
		}
	case json.Number:
		n.Kind, n.Tag, n.Value = yaml.ScalarNode, "!!int", v.String()
		if strings.ContainsAny(n.Value, ".eE") {
			n.Tag = "!!float"
		}
	case bool:
		n.Kind, n.Tag, n.Value = yaml.ScalarNode, "!!bool", strconv.FormatBool(v)
	case nil:
		n.Kind, n.Tag, n.Value = yaml.ScalarNode, "!!null", "null"
	}
}

// Reserve retained items before updating any position. Equal items consume
// their original nodes in order, so a duplicate never reuses a node twice.
func updateSequence(nodes []*yaml.Node, before, after []any) []*yaml.Node {
	if reflect.DeepEqual(before, after) {
		return nodes
	}
	out := make([]*yaml.Node, len(after))
	positions := make(map[any][]int, len(before))
	for i, item := range before {
		key := sequenceKey(item)
		positions[key] = append(positions[key], i)
	}
	for i, item := range after {
		if len(before) == 0 {
			break
		}
		key := sequenceKey(item)
		if matches := positions[key]; len(matches) != 0 {
			j := matches[0]
			positions[key] = matches[1:]
			out[i], nodes[j] = nodes[j], nil
			if !reflect.DeepEqual(before[j], item) {
				update(out[i], before[j], item)
			}
		}
	}
	for i, item := range after {
		if out[i] != nil {
			continue
		}
		// An edited collection can still contain unchanged, annotated fields.
		// New scalars must not inherit comments from deleted items.
		if i < len(nodes) && nodes[i] != nil && nodes[i].Kind != yaml.ScalarNode && reflect.TypeOf(before[i]) == reflect.TypeOf(item) {
			out[i] = nodes[i]
			update(out[i], before[i], item)
			continue
		}
		out[i] = new(yaml.Node)
		update(out[i], nil, item)
	}
	return out
}

func sequenceKey(item any) any {
	switch item.(type) {
	case map[string]any, []any:
		// Containers in the validated JSON data model are not comparable.
		type collection string
		data, _ := json.Marshal(item)
		return collection(data)
	}
	return item
}
