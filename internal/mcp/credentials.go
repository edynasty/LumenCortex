package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// credentials is confined to one live connection. Reject a reflected reply
// before decoding into caller-owned memory: rewriting a credential in a tool
// name, schema or session id would silently change the server's contract.
type credentials struct {
	tokens []string
	http   bool
}

// Match complete field components, including common unseparated spellings.
// AUTH in Author, KEY in monkey, PASS in BYPASS and TOKEN in TOKENS are not
// credentials. Preserve camel-case names such as providerToken and apiKey.
var credentialComponent = regexp.MustCompile(`(?i)(^|[^a-z0-9])(auth(orization)?|bearer|cookie|credentials?|((api|access|private|secret|signing|subscription)?key)(id)?|pass(wd|word|phrase)?|pwd|secret|clientsecret|session(id)?|signature|(access|auth|bearer|id|refresh)?token)($|[^a-z0-9])`)
var credentialCamelCase = regexp.MustCompile(`[a-z0-9](Auth(orization)?|Bearer|Cookie|Credentials?|Key|Pass(wd|word|phrase)?|Pwd|Secret|Session|Signature|Token)($|[^a-z])`)

func credentialName(name string) bool {
	return credentialComponent.MatchString(name) || credentialCamelCase.MatchString(name)
}

// A client-provided process environment also carries ordinary switches.
// Treating those as credentials would reject even serverInfo.version="1".
// Never exempt credential variables, resolved references or HTTP headers.
func (values *credentials) addEnv(name, value string) {
	if credentialName(name) {
		values.addHeader(value)
		return
	}
	switch value {
	case "1", "0", "true", "false":
		return
	}
	values.add(value)
}

func (values *credentials) add(value string) {
	if value != "" && !slices.Contains(values.tokens, value) {
		values.tokens = append(values.tokens, value)
	}
}

func (values *credentials) addHeader(value string) {
	value = strings.TrimSpace(value)
	values.add(value)
	// A peer can reflect the credential without its authentication scheme.
	if i := strings.IndexAny(value, " \t"); i >= 0 {
		values.add(strings.TrimSpace(value[i+1:]))
	}
}

func (values credentials) contains(text string) bool {
	for _, value := range values.tokens {
		if !strings.Contains(text, value) {
			continue
		}
		if values.http || len(value) >= 4 || text == value {
			return true
		}
		// A short value need not be a word itself (e.g. "a!"). Inspect
		// the surrounding runes, not a fixed list of ASCII separators.
		for start := 0; ; {
			i := strings.Index(text[start:], value)
			if i < 0 {
				break
			}
			i += start
			before, _ := utf8.DecodeLastRuneInString(text[:i])
			after, _ := utf8.DecodeRuneInString(text[i+len(value):])
			if !unicode.IsLetter(before) && !unicode.IsDigit(before) && !unicode.IsLetter(after) && !unicode.IsDigit(after) {
				return true
			}
			start = i + 1
		}
	}
	return false
}

func (values credentials) inJSON(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	// Most replies contain neither a credential nor JSON string escapes.
	// Only tokenize possible matches; inspect decoded keys as well as values.
	possible := bytes.IndexByte(raw, '\\') >= 0
	for _, value := range values.tokens {
		if possible || bytes.Contains(raw, []byte(value)) {
			possible = true
			break
		}
	}
	if !possible {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	for {
		token, err := dec.Token()
		if err != nil {
			return err != io.EOF
		}
		switch v := token.(type) {
		case string:
			if values.contains(v) {
				return true
			}
		case json.Number:
			if values.contains(v.String()) {
				return true
			}
		}
	}
}

// A successful start can allocate a remote resource even when a reflected
// credential makes its reply unpublishable. Retain only a bounded, non-secret
// teardown identifier. Never send a transport credential back as a tool arg.
func (values credentials) teardownID(binding *SessionBinding, reply envelope) string {
	if binding == nil || binding.SessionIDField == "" || reply.Error != nil || len(reply.Result) > MaxMessageBytes {
		return ""
	}
	var result CallToolResult
	if json.Unmarshal(reply.Result, &result) != nil || result.IsError {
		return ""
	}
	id := sessionIDFromResult(result, binding.SessionIDField)
	if len(id) > 1024 || values.contains(id) {
		return ""
	}
	return id
}

func (values credentials) check(reply envelope) error {
	if len(values.tokens) == 0 {
		return nil
	}
	if values.inJSON(reply.Result) || (reply.Error != nil &&
		(values.contains(reply.Error.Message) || values.inJSON(reply.Error.Data))) {
		return errors.New("mcp response withheld: server reflected a configured credential")
	}
	return nil
}
