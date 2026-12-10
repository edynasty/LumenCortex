package config

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"

	"github.com/edynasty/LumenCortex/internal/safefs"
)

// This file owns the machine-local trust journal, never the grant policy. Only
// membership proved against the original global configuration enters a row.
type trustRow struct {
	key    string
	epoch  uint64
	member int
}
type trustDelta struct {
	index  int
	epoch  uint64
	member int
}
type trustPrepare struct {
	kind, decision                         int
	txn                                    uint64
	prevDoc, targetDoc, prevSet, targetSet string
	deltas                                 []trustDelta
}
type trustTable struct {
	key, inc             string
	nextEpoch, nextTxn   uint64
	doc, set             string
	decision, quarantine int
	rows                 []trustRow
	prep                 *trustPrepare
}

var errTrustUnknown = errors.New("catalog trust authority is not established")

// ErrTrustMembershipUnresolved reports that a vanished member prevents proof
// of the previous physical trust set. The proposed configuration was not published.
var ErrTrustMembershipUnresolved = fmt.Errorf("previous trusted workspace membership cannot be verified: %w", errTrustUnknown)
var errTrustBusy = errors.New("catalog trust transaction is unresolved")
var errTrustFull = errors.New("catalog trust authority at capacity")

func trustH(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }
func docWitness(raw []byte, present bool) string {
	prefix := []byte("lc.catalog.config.v2\x00")
	if present {
		prefix = append(prefix, 1)
	} else {
		prefix = append(prefix, 0)
	}
	return trustH(append(prefix, raw...))
}
func setWitness(keys map[string]bool) (string, error) {
	s := make([]string, 0, len(keys))
	for k, present := range keys {
		if present {
			if !safefs.HexWidth(k, 64) {
				return "", errTrustUnknown
			}
			s = append(s, k)
		}
	}
	sort.Strings(s)
	var buf bytes.Buffer
	buf.WriteString("lc.catalog.trust-set.v2\x00")
	for _, k := range s {
		buf.WriteByte(64)
		buf.WriteString(k)
	}
	return trustH(buf.Bytes()), nil
}
func newTrustTable(key, doc, set string) (*trustTable, error) {
	if !safefs.HexWidth(key, 64) || !safefs.HexWidth(doc, 64) || !safefs.HexWidth(set, 64) {
		return nil, errTrustUnknown
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	if id == ([16]byte{}) {
		return nil, errTrustUnknown
	}
	return &trustTable{key: key, inc: hex.EncodeToString(id[:]), doc: doc, set: set}, nil
}
func trustU(n uint64) string { return fmt.Sprintf("%016x", n) }
func asU(v any) (uint64, bool) {
	s, ok := v.(string)
	if !ok || !safefs.HexWidth(s, 16) {
		return 0, false
	}
	n, e := strconv.ParseUint(s, 16, 64)
	return n, e == nil
}
func asH(v any, n int) (string, bool)        { s, ok := v.(string); return s, ok && safefs.HexWidth(s, n) }
func asCode(v any, min, max int) (int, bool) { n, ok := v.(int); return n, ok && n >= min && n <= max }
func (t *trustTable) semantic() (string, error) {
	if t.quarantine < 0 || t.quarantine > 1 {
		return "", errTrustUnknown
	}
	state := ""
	switch t.decision {
	case 0, 4:
		if t.prep == nil {
			state = "STABLE"
		}
	case 1, 2:
		if t.prep != nil {
			state = "TRUST_PREPARED"
		}
	case 3:
		if t.prep != nil {
			state = "TRUST_COMMITTED"
		}
	case 5:
		if t.prep != nil || t.quarantine == 1 {
			state = "TRUST_OUTCOME_UNKNOWN"
		}
	}
	if state == "" || t.prep != nil && t.prep.decision != t.decision {
		return "", errTrustUnknown
	}
	if t.quarantine == 1 {
		return "QUARANTINED", nil
	}
	return state, nil
}
func (t *trustTable) encode() ([]byte, error) {
	if _, e := t.semantic(); e != nil {
		return nil, e
	}
	rows := make([]any, len(t.rows))
	for i, r := range t.rows {
		rows[i] = []any{r.key, trustU(r.epoch), r.member}
	}
	var prep any
	if p := t.prep; p != nil {
		ds := make([]any, len(p.deltas))
		for i, d := range p.deltas {
			ds[i] = []any{d.index, trustU(d.epoch), d.member}
		}
		prep = []any{p.kind, p.decision, trustU(p.txn), p.prevDoc, p.targetDoc, p.prevSet, p.targetSet, ds}
	}
	root := []any{2, t.key, t.inc, trustU(t.nextEpoch), trustU(t.nextTxn), t.doc, t.set, t.decision, t.quarantine, rows, prep, nil}
	raw, e := safefs.SealAuthority(root, 11, safefs.CatalogTrustBytes)
	if e != nil {
		return nil, e
	}
	// Reject an internal invalid state before it can overwrite real evidence.
	if _, e = decodeTrust(raw, t.key); e != nil {
		return nil, e
	}
	return raw, nil
}
func decodeTrust(raw []byte, expectedKey string) (*trustTable, error) {
	a, err := safefs.DecodeAuthority(raw, 11, safefs.CatalogTrustBytes)
	if err != nil {
		return nil, err
	}
	if len(a) != 12 || a[0] != 2 {
		return nil, errTrustUnknown
	}
	var ok bool
	t := new(trustTable)
	if t.key, ok = asH(a[1], 64); !ok || t.key != expectedKey {
		return nil, errTrustUnknown
	}
	if t.inc, ok = asH(a[2], 32); !ok || t.inc == "00000000000000000000000000000000" {
		return nil, errTrustUnknown
	}
	if t.nextEpoch, ok = asU(a[3]); !ok {
		return nil, errTrustUnknown
	}
	if t.nextTxn, ok = asU(a[4]); !ok {
		return nil, errTrustUnknown
	}
	if t.doc, ok = asH(a[5], 64); !ok {
		return nil, errTrustUnknown
	}
	if t.set, ok = asH(a[6], 64); !ok {
		return nil, errTrustUnknown
	}
	if t.decision, ok = asCode(a[7], 0, 5); !ok {
		return nil, errTrustUnknown
	}
	if t.quarantine, ok = asCode(a[8], 0, 1); !ok {
		return nil, errTrustUnknown
	}
	rows, ok := a[9].([]any)
	if !ok || len(rows) > 256 {
		return nil, errTrustUnknown
	}
	epochs := map[uint64]bool{}
	for _, v := range rows {
		r, ok := v.([]any)
		if !ok || len(r) != 3 {
			return nil, errTrustUnknown
		}
		k, kok := asH(r[0], 64)
		u, uok := asU(r[1])
		m, mok := asCode(r[2], 0, 1)
		if !kok || !uok || !mok || u == 0 || u > t.nextEpoch || epochs[u] || len(t.rows) > 0 && k <= t.rows[len(t.rows)-1].key {
			return nil, errTrustUnknown
		}
		t.rows = append(t.rows, trustRow{k, u, m})
		epochs[u] = true
	}
	if a[10] != nil {
		p, ok := a[10].([]any)
		if !ok || len(p) != 8 {
			return nil, errTrustUnknown
		}
		q := new(trustPrepare)
		if q.kind, ok = asCode(p[0], 1, 2); !ok {
			return nil, errTrustUnknown
		}
		if q.decision, ok = asCode(p[1], 1, 5); !ok || q.decision == 4 {
			return nil, errTrustUnknown
		}
		if q.txn, ok = asU(p[2]); !ok || q.txn == 0 || q.txn != t.nextTxn {
			return nil, errTrustUnknown
		}
		keys := []*string{&q.prevDoc, &q.targetDoc, &q.prevSet, &q.targetSet}
		for i, k := range keys {
			if *k, ok = asH(p[3+i], 64); !ok {
				return nil, errTrustUnknown
			}
		}
		if q.prevDoc != t.doc || q.prevSet != t.set || (q.prevSet == q.targetSet) != (q.kind == 1) {
			return nil, errTrustUnknown
		}
		ds, ok := p[7].([]any)
		if !ok || len(ds) > len(t.rows) || q.kind == 1 && len(ds) > 0 {
			return nil, errTrustUnknown
		}
		for _, v := range ds {
			d, ok := v.([]any)
			if !ok || len(d) != 3 {
				return nil, errTrustUnknown
			}
			idx, iok := asCode(d[0], 0, len(t.rows)-1)
			ep, eok := asU(d[1])
			m, mok := asCode(d[2], 0, 1)
			if !iok || !eok || !mok || ep <= t.rows[idx].epoch || ep > t.nextEpoch || epochs[ep] || t.rows[idx].member == m || len(q.deltas) > 0 && idx <= q.deltas[len(q.deltas)-1].index {
				return nil, errTrustUnknown
			}
			epochs[ep] = true
			q.deltas = append(q.deltas, trustDelta{idx, ep, m})
		}
		t.prep = q
	}
	if _, e := t.semantic(); e != nil {
		return nil, e
	}
	return t, nil
}
func tmember(v bool) int {
	if v {
		return 1
	}
	return 0
}

// enroll is explicit and requires a verified current domain read-set. Full and
// missing rows never imply grants. No evictions; inactive rows retain epochs.
func (t *trustTable) enroll(key string, actual bool) (trustRow, error) {
	if !safefs.HexWidth(key, 64) || t.quarantine != 0 || t.prep != nil {
		return trustRow{}, errTrustUnknown
	}
	i := sort.Search(len(t.rows), func(i int) bool { return t.rows[i].key >= key })
	if i < len(t.rows) && t.rows[i].key == key {
		r := t.rows[i]
		if r.member != tmember(actual) {
			return trustRow{}, errTrustUnknown
		}
		return r, nil
	}
	if len(t.rows) >= 256 || t.nextEpoch == math.MaxUint64 {
		return trustRow{}, errTrustFull
	}
	t.nextEpoch++
	r := trustRow{key, t.nextEpoch, tmember(actual)}
	t.rows = append(t.rows, trustRow{})
	copy(t.rows[i+1:], t.rows[i:])
	t.rows[i] = r
	return r, nil
}
func (t *trustTable) prepare(oldDoc, newDoc string, oldSet, newSet map[string]bool) error {
	if t.quarantine != 0 {
		return errTrustUnknown
	}
	if t.prep != nil {
		return errTrustBusy
	}
	prev, e := setWitness(oldSet)
	if e != nil {
		return e
	}
	next, e := setWitness(newSet)
	if e != nil {
		return e
	}
	return t.prepareSets(oldDoc, newDoc, oldSet, newSet, prev, next)
}
func (t *trustTable) prepareSets(oldDoc, newDoc string, oldSet, newSet map[string]bool, prev, next string) error {
	if t.quarantine != 0 || t.prep != nil {
		return errTrustUnknown
	}
	if !safefs.HexWidth(newDoc, 64) || oldDoc != t.doc || prev != t.set {
		return errTrustUnknown
	}
	if t.nextTxn == math.MaxUint64 {
		return errTrustFull
	}
	q := &trustPrepare{kind: 1, decision: 1, txn: t.nextTxn + 1, prevDoc: oldDoc, targetDoc: newDoc, prevSet: prev, targetSet: next}
	if prev != next {
		q.kind = 2
	}
	high := t.nextEpoch
	for i, r := range t.rows {
		if tmember(oldSet[r.key]) != r.member {
			return errTrustUnknown
		}
		m := tmember(newSet[r.key])
		if r.member != m {
			if high == math.MaxUint64 {
				return errTrustFull
			}
			high++
			q.deltas = append(q.deltas, trustDelta{i, high, m})
		}
	}
	t.nextEpoch, t.nextTxn, t.prep, t.decision = high, q.txn, q, 1
	return nil
}
func (t *trustTable) mark(txn uint64, from, to int) error {
	if t.quarantine != 0 || t.prep == nil || t.prep.txn != txn || t.decision != from {
		return errTrustUnknown
	}
	if !(from == 1 && to == 2 || from == 2 && to == 3 || from == 2 && to == 5 || from == 5 && to == 3) {
		return errTrustUnknown
	}
	t.decision, t.prep.decision = to, to
	return nil
}
func (t *trustTable) fold(txn uint64) error {
	if t.quarantine != 0 || t.prep == nil || t.prep.txn != txn || t.decision != 3 {
		return errTrustUnknown
	}
	q := t.prep
	for _, d := range q.deltas {
		r := &t.rows[d.index]
		r.epoch, r.member = d.epoch, d.member
	}
	t.doc, t.set = q.targetDoc, q.targetSet
	t.decision, t.prep = 0, nil
	return nil
}
func (t *trustTable) abortNeverStarted(txn uint64, doc string) error {
	if t.quarantine != 0 || t.decision != 1 || t.prep == nil || t.prep.txn != txn || t.prep.prevDoc != doc {
		return errTrustUnknown
	}
	t.decision, t.prep = 4, nil
	return nil
}
