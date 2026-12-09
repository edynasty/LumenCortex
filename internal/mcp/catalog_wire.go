package mcp

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"math"
	"strconv"
	"strings"
)

// A physical slot never derives authority from the short legacy fingerprint.
// It binds a full workspace hash and exact source ID, including case.
var errAuthorityUnknown = errors.New("catalog authority unknown")
var errAuthorityCapacity = errors.New("catalog authority capacity exhausted")
var errAuthorityFenced = errors.New("catalog publication no longer owns its reservation")

type v2Record = []any

func chash(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
func v2Base(id string) (string, error) {
	if !serverIDPattern.MatchString(id) {
		return "", errAuthorityUnknown
	}
	return id + "-" + chash([]byte(id)) + ".json", nil
}
func ustr(u uint64) string          { return fmt.Sprintf("%016x", u) }
func aa(x any, n int) ([]any, bool) { v, ok := x.([]any); return v, ok && (n < 0 || len(v) == n) }
func hx(x any, n int) bool          { s, ok := x.(string); return ok && safefs.HexWidth(s, n) }
func dx(x any, i, j int) bool       { d, ok := x.(int); return ok && d >= i && d <= j }
func unum(x any) uint64 {
	if !hx(x, 16) {
		return 0
	}
	n, _ := strconv.ParseUint(x.(string), 16, 64)
	return n
}
func stamp(i, u, state any, kind int, positive bool) bool {
	if !hx(i, 32) || !hx(u, 16) || !dx(state, 0, 2) {
		return false
	}
	n := state.(int)
	zero := i.(string) == strings.Repeat("0", 32)
	if n == 0 {
		return zero && unum(u) == 0 && kind == 0
	}
	return !zero && unum(u) != 0 && (!positive || kind == 0 || n == 2)
}
func imageLen(x any) bool {
	if !hx(x, 8) {
		return false
	}
	n, _ := strconv.ParseUint(x.(string), 16, 32)
	return n > 0 && n <= MaxCatalogBytes
}
func goodDesc(v any, hi uint64) bool {
	a, ok := aa(v, 13)
	if !ok || !dx(a[0], 0, 1) {
		return false
	}
	return hx(a[1], 64) && hx(a[2], 32) && hx(a[3], 16) && unum(a[3]) > 0 && hx(a[4], 16) && unum(a[4]) > 0 && hx(a[5], 16) && hx(a[6], 64) && hx(a[7], 16) && unum(a[7]) > 0 && unum(a[7]) <= hi && hx(a[8], 64) && imageLen(a[9]) && stamp(a[10], a[11], a[12], a[0].(int), true)
}
func goodClaim(v any, kind int, hi uint64) bool {
	a, ok := aa(v, 22)
	if !ok || a[0] != kind {
		return false
	}
	return hx(a[1], 64) && hx(a[2], 32) && hx(a[3], 16) && unum(a[3]) > 0 && hx(a[4], 16) && hx(a[5], 16) && hx(a[6], 64) && hx(a[7], 16) && unum(a[7]) > 0 && unum(a[7]) <= hi && hx(a[8], 64) && imageLen(a[9]) && hx(a[10], 16) && unum(a[10]) >= unum(a[7]) && unum(a[10]) <= hi && hx(a[11], 64) && hx(a[12], 64) && hx(a[13], 16) && dx(a[14], 0, 6) && dx(a[15], 0, 7) && dx(a[16], 0, 31) && hx(a[17], 4) && hx(a[18], 16) && stamp(a[19], a[20], a[21], kind, false)
}
func goodReservation(v any, hi uint64) bool {
	a, ok := aa(v, 11)
	if !ok || !dx(a[0], 0, 1) || !hx(a[1], 16) || unum(a[1]) == 0 || unum(a[1]) > hi {
		return false
	}
	return hx(a[2], 64) && hx(a[3], 16) && unum(a[3]) < unum(a[1]) && hx(a[4], 16) && unum(a[4]) <= hi && hx(a[5], 32) && hx(a[6], 16) && (a[5].(string) == strings.Repeat("0", 32)) == (unum(a[6]) == 0) && hx(a[7], 64) && imageLen(a[8]) && dx(a[9], 0, 3) && dx(a[10], 0, 255)
}

type rootV2 struct {
	key, inc             string
	high, retire         uint64
	decision, quarantine int
	cursor               []any
	slots                []any
}

func freshRoot(key string) (*rootV2, error) {
	if !hx(key, 64) {
		return nil, errAuthorityUnknown
	}
	var i [16]byte
	if _, e := rand.Read(i[:]); e != nil {
		return nil, e
	}
	if i == ([16]byte{}) {
		return nil, errAuthorityUnknown
	}
	r := &rootV2{key: key, inc: hex.EncodeToString(i[:]), cursor: []any{0, 0, ustr(0), ustr(0), ustr(0), ustr(0), ustr(0), ustr(0)}, slots: make([]any, 256)}
	return r, nil
}
func rootFields(r *rootV2) []any {
	return []any{21, r.key, r.inc, ustr(r.high), ustr(r.retire), r.decision, r.quarantine, nil, r.cursor, r.slots}
}
func (r *rootV2) encode() ([]byte, error) {
	raw, e := safefs.SealAuthority(rootFields(r), 7, safefs.CatalogRootBytes)
	if e != nil {
		return nil, e
	}
	_, e = readRootV2(raw, r.key)
	return raw, e
}
func readRootV2(raw []byte, key string) (*rootV2, error) {
	v, e := safefs.DecodeAuthority(raw, 7, safefs.CatalogRootBytes)
	if e != nil {
		return nil, e
	}
	if len(v) != 10 || v[0] != 21 || !hx(v[1], 64) || v[1] != key || !hx(v[2], 32) || v[2] == strings.Repeat("0", 32) || !hx(v[3], 16) || !hx(v[4], 16) || unum(v[4]) > unum(v[3]) || !dx(v[5], 0, 5) || !dx(v[6], 0, 1) {
		return nil, errAuthorityUnknown
	}
	c, ok := aa(v[8], 8)
	if !ok || !dx(c[0], 0, 255) || !dx(c[1], 0, 2) {
		return nil, errAuthorityUnknown
	}
	for _, u := range c[2:] {
		if !hx(u, 16) {
			return nil, errAuthorityUnknown
		}
	}
	slots, ok := aa(v[9], 256)
	if !ok {
		return nil, errAuthorityUnknown
	}
	r := &rootV2{key: key, inc: v[2].(string), high: unum(v[3]), retire: unum(v[4]), decision: v[5].(int), quarantine: v[6].(int), cursor: c, slots: slots}
	seen := make(map[string]bool)
	physical := make(map[string]string)
	token := make(map[uint64]bool)
	leases := make(map[int]bool)
	for _, val := range slots {
		if val == nil {
			continue
		}
		a, ok := aa(val, 9)
		if !ok || !hx(a[0], 64) || !hx(a[2], 16) || !hx(a[3], 16) || unum(a[2]) == 0 || unum(a[2]) > r.high || unum(a[3]) > r.retire {
			return nil, errAuthorityUnknown
		}
		id, ok := a[1].(string)
		if !ok {
			return nil, errAuthorityUnknown
		}
		b, e := v2Base(id)
		if e != nil {
			return nil, e
		}
		ws := a[0].(string)
		k := ws + "\x00" + id
		phys := ws[:16] + "/" + strings.ToLower(b)
		if seen[k] || token[unum(a[2])] || physical[phys] != "" {
			return nil, errAuthorityUnknown
		}
		seen[k], token[unum(a[2])], physical[phys] = true, true, ws
		if a[4] != nil && !goodDesc(a[4], r.high) {
			return nil, errAuthorityUnknown
		}
		if a[5] != nil {
			if !goodReservation(a[5], r.high) {
				return nil, errAuthorityUnknown
			}
			ri := a[5].([]any)[10].(int)
			if leases[ri] {
				return nil, errAuthorityUnknown
			}
			leases[ri] = true
		}
		for k := 0; k < 2; k++ {
			if a[6+k] != nil && !goodClaim(a[6+k], k, r.high) {
				return nil, errAuthorityUnknown
			}
		}
		if a[8] != nil {
			s, ok := aa(a[8], 2)
			if !ok || !hx(s[0], 16) || unum(s[0]) == 0 || unum(s[0]) > r.high || !dx(s[1], 0, 255) || leases[s[1].(int)] {
				return nil, errAuthorityUnknown
			}
			leases[s[1].(int)] = true
			if a[5] != nil && unum(s[0]) >= unum(a[5].([]any)[1]) {
				return nil, errAuthorityUnknown
			}
		}
	}
	return r, nil
}
func (r *rootV2) next() (uint64, error) {
	if r.high == math.MaxUint64 {
		return 0, errAuthorityCapacity
	}
	r.high++
	return r.high, nil
}
func (r *rootV2) slot(ws, id string, create bool) (int, []any, error) {
	if r.quarantine != 0 || !hx(ws, 64) {
		return -1, nil, errAuthorityUnknown
	}
	base, e := v2Base(id)
	if e != nil {
		return -1, nil, e
	}
	free := -1
	for i, s := range r.slots {
		if s == nil {
			if free < 0 {
				free = i
			}
			continue
		}
		a := s.([]any)
		if a[0] == ws && a[1] == id {
			return i, a, nil
		}
		other, _ := v2Base(a[1].(string))
		if a[0].(string)[:16] == ws[:16] && strings.EqualFold(base, other) {
			return -1, nil, errAuthorityUnknown
		}
	}
	if !create {
		return -1, nil, errAuthorityFenced
	}
	if free < 0 {
		return -1, nil, errAuthorityCapacity
	}
	n, e := r.next()
	if e != nil {
		return -1, nil, e
	}
	a := []any{ws, id, ustr(n), ustr(0), nil, nil, nil, nil, nil}
	r.slots[free] = a
	return free, a, nil
}
func (r *rootV2) leaseIndex() (int, error) {
	var used [256]bool
	for _, v := range r.slots {
		if v == nil {
			continue
		}
		s := v.([]any)
		if s[5] != nil {
			used[s[5].([]any)[10].(int)] = true
		}
		if s[8] != nil {
			used[s[8].([]any)[1].(int)] = true
		}
	}
	for i, b := range used {
		if !b {
			return i, nil
		}
	}
	return -1, errAuthorityCapacity
}
func (r *rootV2) prepareWrite(s []any, kind int, owner, trustI, trustU, digest string, n int) ([]any, error) {
	if r.quarantine != 0 || n < 1 || n > MaxCatalogBytes || !hx(owner, 64) || !hx(digest, 64) || !hx(trustI, 32) || !hx(trustU, 16) || kind < 0 || kind > 1 {
		return nil, errAuthorityUnknown
	}
	if s[5] != nil && s[8] != nil {
		return nil, errAuthorityCapacity
	}
	idx, e := r.leaseIndex()
	if e != nil {
		return nil, e
	}
	seq, e := r.next()
	if e != nil {
		return nil, e
	}
	base := ustr(0)
	if s[4] != nil {
		base = s[4].([]any)[7].(string)
	}
	if s[5] != nil {
		old := s[5].([]any)
		s[8] = []any{old[1], old[10]}
	}
	stage := []any{kind, ustr(seq), owner, base, s[3], trustI, trustU, digest, fmt.Sprintf("%08x", n), 0, idx}
	s[5] = stage
	return stage, nil
}
func describeClaim(desc []any, ret, txn uint64, prev, target string) []any {
	return []any{desc[0], desc[1], desc[2], desc[3], desc[4], desc[5], desc[6], desc[7], desc[8], desc[9], ustr(ret), prev, target, ustr(txn), 1, 0, 0, "0000", ustr(0), desc[10], desc[11], desc[12]}
}
func (r *rootV2) arm(s []any, kind int, txn uint64, prev, target string) error {
	if kind < 0 || kind > 1 || s[4] == nil || !hx(prev, 64) || !hx(target, 64) || r.quarantine != 0 {
		return errAuthorityUnknown
	}
	desc := s[4].([]any)
	if desc[0] != kind {
		return errAuthorityFenced
	}
	if s[6+kind] != nil {
		return errAuthorityCapacity
	} // never overwrite independently owned debt
	n, e := r.next()
	if e != nil {
		return e
	}
	s[6+kind] = describeClaim(desc, n, txn, prev, target)
	s[3] = ustr(n)
	r.retire = n
	return nil
}
