package safefs

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
)

const (
	CatalogRootBytes           = 512 << 10
	CatalogScopeBytes          = 24 << 10
	CatalogTrustBytes          = 32 << 10
	CatalogSlots               = 256
	CatalogClaimsPerSlot       = 2
	CatalogCursorBytes         = 128
	CatalogRecoverySlots       = 32
	CatalogRecoveryEntries     = 256
	CatalogQuarantineSnapshots = 4
)

var ErrAuthorityEncoding = errors.New("invalid canonical catalog authority")

var ErrCatalogIdentity = errors.New("catalog image does not match its sealed descriptor")

func HexWidth(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := range len(s) {
		v := s[i]
		if !(v >= '0' && v <= '9' || v >= 'a' && v <= 'f') {
			return false
		}
	}
	return true
}
func tokenByte(v byte) bool {
	return v >= 'A' && v <= 'Z' || v >= 'a' && v <= 'z' || v >= '0' && v <= '9' || v == '.' || v == '_' || v == '-'
}
func tokenValue(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	for i := range len(s) {
		if !tokenByte(s[i]) {
			return false
		}
	}
	return true
}
func validAuthorityCap(n int) bool {
	return n == CatalogRootBytes || n == CatalogScopeBytes || n == CatalogTrustBytes
}

// Authority envelopes have a strictly smaller grammar than JSON: fixed-depth
// arrays, safe ASCII strings, small canonical unsigned decimal integers and
// null. Reject noncanonical representations rather than normalizing input.
type wireReader struct {
	b        []byte
	i, nodes int
}

func (r *wireReader) one(depth int) (any, error) {
	if r.i >= len(r.b) || depth > 7 || r.nodes >= 65536 {
		return nil, ErrAuthorityEncoding
	}
	r.nodes++
	switch r.b[r.i] {
	case '[':
		r.i++
		a := []any{}
		if r.i < len(r.b) && r.b[r.i] == ']' {
			r.i++
			return a, nil
		}
		for {
			if len(a) >= 256 {
				return nil, ErrAuthorityEncoding
			}
			v, e := r.one(depth + 1)
			if e != nil {
				return nil, e
			}
			a = append(a, v)
			if r.i >= len(r.b) {
				return nil, ErrAuthorityEncoding
			}
			c := r.b[r.i]
			r.i++
			if c == ']' {
				return a, nil
			}
			if c != ',' {
				return nil, ErrAuthorityEncoding
			}
		}
	case '"':
		r.i++
		start := r.i
		for r.i < len(r.b) && tokenByte(r.b[r.i]) && r.i-start <= 64 {
			r.i++
		}
		if r.i == start || r.i-start > 64 || r.i >= len(r.b) || r.b[r.i] != '"' {
			return nil, ErrAuthorityEncoding
		}
		s := string(r.b[start:r.i])
		r.i++
		return s, nil
	case 'n':
		if !bytes.HasPrefix(r.b[r.i:], []byte("null")) {
			return nil, ErrAuthorityEncoding
		}
		r.i += 4
		return nil, nil
	default:
		start := r.i
		for r.i < len(r.b) && r.b[r.i] >= '0' && r.b[r.i] <= '9' && r.i-start < 4 {
			r.i++
		}
		if r.i == start || r.i-start > 3 || r.i-start > 1 && r.b[start] == '0' {
			return nil, ErrAuthorityEncoding
		}
		n, e := strconv.Atoi(string(r.b[start:r.i]))
		if e != nil || n > 255 {
			return nil, ErrAuthorityEncoding
		}
		return n, nil
	}
}

type wireWriter struct {
	out        []byte
	cap, nodes int
}

func (w *wireWriter) add(v ...byte) error {
	if len(w.out)+len(v) > w.cap {
		return ErrLimit
	}
	w.out = append(w.out, v...)
	return nil
}
func (w *wireWriter) one(value any, depth int) error {
	if depth > 7 || w.nodes >= 65536 {
		return ErrAuthorityEncoding
	}
	w.nodes++
	switch v := value.(type) {
	case []any:
		if len(v) > 256 {
			return ErrLimit
		}
		if err := w.add('['); err != nil {
			return err
		}
		for i, x := range v {
			if i != 0 {
				if err := w.add(','); err != nil {
					return err
				}
			}
			if err := w.one(x, depth+1); err != nil {
				return err
			}
		}
		return w.add(']')
	case string:
		if !tokenValue(v) {
			return ErrAuthorityEncoding
		}
		if err := w.add('"'); err != nil {
			return err
		}
		if err := w.add([]byte(v)...); err != nil {
			return err
		}
		return w.add('"')
	case int:
		if v < 0 || v > 255 {
			return ErrAuthorityEncoding
		}
		return w.add([]byte(strconv.Itoa(v))...)
	case nil:
		return w.add('n', 'u', 'l', 'l')
	default:
		return ErrAuthorityEncoding
	}
}
func authorityBytes(values []any, cap int) ([]byte, error) {
	w := wireWriter{cap: cap}
	err := w.one(values, 0)
	return w.out, err
}
func wireDigest(values []any, index, cap int) (string, error) {
	if index < 0 || index >= len(values) {
		return "", ErrAuthorityEncoding
	}
	v := make([]any, 0, len(values)-1)
	v = append(v, values[:index]...)
	v = append(v, values[index+1:]...)
	b, err := authorityBytes(v, cap)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

// SealAuthority sets only the checksum, omitting the element and its comma from
// the preimage. Callers must also validate the *semantic* record shape.
func SealAuthority(values []any, index, cap int) ([]byte, error) {
	if !validAuthorityCap(cap) {
		return nil, ErrLimit
	}
	d, e := wireDigest(values, index, cap)
	if e != nil {
		return nil, e
	}
	v := append([]any(nil), values...)
	v[index] = d
	return authorityBytes(v, cap)
}
func DecodeAuthority(raw []byte, index, cap int) ([]any, error) {
	if !validAuthorityCap(cap) || len(raw) > cap {
		return nil, ErrLimit
	}
	r := wireReader{b: raw}
	v, e := r.one(0)
	if e != nil {
		return nil, e
	}
	a, ok := v.([]any)
	if !ok || r.i != len(raw) || index < 0 || index >= len(a) {
		return nil, ErrAuthorityEncoding
	}
	d, ok := a[index].(string)
	if !ok || !HexWidth(d, 64) {
		return nil, ErrAuthorityEncoding
	}
	h, e := wireDigest(a, index, cap)
	if e != nil {
		return nil, e
	}
	if h != d {
		return nil, ErrAuthorityEncoding
	}
	return a, nil
}
