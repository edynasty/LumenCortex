package toolset

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/edynasty/LumenCortex/protocol"
	"github.com/santhosh-tekuri/jsonschema/v5"
)

const maxToolSchemas = 512

var toolSchemaCache = newToolSchemaCache()

// The name is part of the resource URI used for relative references and diagnostics. Keep the
// full digest of the marshaled parameters for identity, not the shortened display suffix.
type toolSchemaKey struct {
	name string
	sum  [sha256.Size]byte
}

type toolSchemaEntry struct {
	key    toolSchemaKey
	schema *jsonschema.Schema
}

type schemaCache struct {
	mu     sync.Mutex
	byKey  map[toolSchemaKey]*list.Element
	recent list.List
}

func newToolSchemaCache() *schemaCache {
	return &schemaCache{byKey: make(map[toolSchemaKey]*list.Element)}
}

func (c *schemaCache) lookupLocked(key toolSchemaKey) *jsonschema.Schema {
	e := c.byKey[key]
	if e == nil {
		return nil
	}
	c.recent.MoveToFront(e)
	return e.Value.(toolSchemaEntry).schema
}

func (c *schemaCache) compiled(name string, raw []byte) (*jsonschema.Schema, error) {
	key := toolSchemaKey{name: name, sum: sha256.Sum256(raw)}
	c.mu.Lock()
	schema := c.lookupLocked(key)
	c.mu.Unlock()
	if schema != nil {
		return schema, nil
	}

	// Compile outside the lock so a new dynamic tool cannot stall unrelated validations.
	uri := "mem://tool/" + name + "@" + hex.EncodeToString(key.sum[:8])
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(uri, bytes.NewReader(raw)); err != nil {
		return nil, fmt.Errorf("tool schema is invalid: %w", err)
	}
	compiled, err := compiler.Compile(uri)
	if err != nil {
		return nil, fmt.Errorf("tool schema is invalid: %w", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if existing := c.lookupLocked(key); existing != nil {
		return existing, nil
	}
	if len(c.byKey) == maxToolSchemas {
		// Only unlink the entry. In-flight callers still own the immutable validator.
		oldest := c.recent.Remove(c.recent.Back()).(toolSchemaEntry)
		delete(c.byKey, oldest.key)
	}
	c.byKey[key] = c.recent.PushFront(toolSchemaEntry{key, compiled})
	return compiled, nil
}

// ValidateToolArgs validates args against spec.Parameters. A spec without a schema validates
// nothing; a schema that cannot be compiled refuses the call (fail closed).
// MutableArgs hooks must pass the same schema for replacement arguments as for the original call.
func ValidateToolArgs(spec protocol.ToolSpec, args map[string]any) error {
	if len(spec.Parameters) == 0 {
		return nil
	}
	raw, err := json.Marshal(spec.Parameters)
	if err != nil {
		return fmt.Errorf("tool schema is not serializable: %w", err)
	}
	schema, err := toolSchemaCache.compiled(spec.Name, raw)
	if err != nil {
		return err
	}
	if err := schema.Validate(args); err != nil {
		message := err.Error()
		if len(message) > 512 {
			message = message[:512] + "…"
		}
		return fmt.Errorf("%s", message)
	}
	return nil
}
