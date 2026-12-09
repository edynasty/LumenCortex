package mcp

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"io"
	"math"
	"os"
	"sort"
	"strings"
)

type scopeRowV2 struct {
	id, epoch, digest string
	flags             int
}
type scopePrepareV2 struct {
	state             int
	prev, target, txn string
	rows              []scopeRowV2
}
type scopeTableV2 struct {
	kind                          int
	key, inc                      string
	high                          uint64
	trustI, trustU                string
	trustState, state, quarantine int
	current                       string
	rows                          []scopeRowV2
	prep                          *scopePrepareV2
}

func newScopeV2(kind int, key, doc string) (*scopeTableV2, error) {
	if kind < 0 || kind > 1 || !hx(key, 64) || !hx(doc, 64) {
		return nil, errAuthorityUnknown
	}
	var a [16]byte
	if _, e := rand.Read(a[:]); e != nil {
		return nil, e
	}
	if a == ([16]byte{}) {
		return nil, errAuthorityUnknown
	}
	return &scopeTableV2{kind: kind, key: key, inc: hex.EncodeToString(a[:]), current: doc, trustI: strings.Repeat("0", 32), trustU: ustr(0)}, nil
}
func scopeRowsWire(rows []scopeRowV2) []any {
	a := make([]any, len(rows))
	for i, r := range rows {
		a[i] = []any{r.id, r.epoch, r.digest, r.flags}
	}
	return a
}
func scopeRowsRead(v any, hi uint64) ([]scopeRowV2, error) {
	a, ok := aa(v, -1)
	if !ok || len(a) > MaxServers {
		return nil, errAuthorityUnknown
	}
	out := make([]scopeRowV2, 0, len(a))
	ids := map[string]bool{}
	epochs := map[uint64]bool{}
	for _, val := range a {
		r, ok := aa(val, 4)
		if !ok {
			return nil, errAuthorityUnknown
		}
		id, ok := r[0].(string)
		if !ok || !serverIDPattern.MatchString(id) || ids[id] || !hx(r[1], 16) || unum(r[1]) == 0 || unum(r[1]) > hi || epochs[unum(r[1])] || !hx(r[2], 64) || !dx(r[3], 0, 3) {
			return nil, errAuthorityUnknown
		}
		if len(out) > 0 && id <= out[len(out)-1].id {
			return nil, errAuthorityUnknown
		}
		ids[id] = true
		epochs[unum(r[1])] = true
		out = append(out, scopeRowV2{id, r[1].(string), r[2].(string), r[3].(int)})
	}
	return out, nil
}
func (s *scopeTableV2) encode() ([]byte, error) {
	var p any
	if q := s.prep; q != nil {
		p = []any{0, q.state, q.prev, q.target, q.txn, scopeRowsWire(q.rows)}
	}
	a := []any{21, s.kind, s.key, s.inc, ustr(s.high), s.trustI, s.trustU, s.trustState, s.state, s.quarantine, s.current, scopeRowsWire(s.rows), p, nil}
	raw, e := safefs.SealAuthority(a, 13, safefs.CatalogScopeBytes)
	if e != nil {
		return nil, e
	}
	_, e = readScopeV2(raw, s.key)
	return raw, e
}
func readScopeV2(raw []byte, key string) (*scopeTableV2, error) {
	v, e := safefs.DecodeAuthority(raw, 13, safefs.CatalogScopeBytes)
	if e != nil {
		return nil, e
	}
	if len(v) != 14 || v[0] != 21 || !dx(v[1], 0, 1) || !hx(v[2], 64) || v[2] != key || !hx(v[3], 32) || v[3] == strings.Repeat("0", 32) || !hx(v[4], 16) || !hx(v[5], 32) || !hx(v[6], 16) || !dx(v[7], 0, 2) || !dx(v[8], 0, 5) || !dx(v[9], 0, 1) || !hx(v[10], 64) {
		return nil, errAuthorityUnknown
	}
	if v[7] == 0 && (v[5] != strings.Repeat("0", 32) || unum(v[6]) != 0) || v[7] != 0 && (v[5] == strings.Repeat("0", 32) || unum(v[6]) == 0) {
		return nil, errAuthorityUnknown
	}
	s := &scopeTableV2{kind: v[1].(int), key: key, inc: v[3].(string), high: unum(v[4]), trustI: v[5].(string), trustU: v[6].(string), trustState: v[7].(int), state: v[8].(int), quarantine: v[9].(int), current: v[10].(string)}
	s.rows, e = scopeRowsRead(v[11], s.high)
	if e != nil {
		return nil, e
	}
	if v[12] != nil {
		q, ok := aa(v[12], 6)
		if !ok || q[0] != 0 || !dx(q[1], 1, 5) || q[1] == 4 || q[1] != s.state || q[2] != s.current || !hx(q[3], 64) || !hx(q[4], 16) || unum(q[4]) == 0 || unum(q[4]) > s.high {
			return nil, errAuthorityUnknown
		}
		rows, e := scopeRowsRead(q[5], s.high)
		if e != nil {
			return nil, e
		}
		s.prep = &scopePrepareV2{s.state, s.current, q[3].(string), q[4].(string), rows}
	} else if s.state != 0 && s.state != 4 && (s.state != 5 || s.quarantine != 1) {
		return nil, errAuthorityUnknown
	}
	return s, nil
}
func fullBindingV2(c Config) (string, error) {
	c.Scope, c.Workspace, c.BlockedByTrust = "", "", false
	b, e := json.Marshal(c)
	if e != nil {
		return "", e
	}
	return chash(append([]byte("lc.catalog.binding.v2\x00"), b...)), nil
}
func (s *scopeTableV2) row(id string) (scopeRowV2, bool) {
	i := sort.Search(len(s.rows), func(i int) bool { return s.rows[i].id >= id })
	if i < len(s.rows) && s.rows[i].id == id {
		return s.rows[i], true
	}
	return scopeRowV2{}, false
}

// prepare installs a bounded target image, never removes a positive on a
// failed CAS and never reuses an epoch for removal/recreation. Exposure-only
// handling requires a separately verified projection fence; this scope engine
// refuses such an edit if no cross-process witness has been established.
func (s *scopeTableV2) prepare(oldDoc, newDoc string, old, next map[string]Config) error {
	if s.quarantine != 0 || s.prep != nil {
		return errAuthorityUnknown
	}
	if s.current != oldDoc {
		return ErrConfigConflict
	}
	if !hx(newDoc, 64) || len(next) > MaxServers || len(old) != len(s.rows) {
		return errAuthorityUnknown
	}
	for id, c := range old {
		r, ok := s.row(id)
		d, e := fullBindingV2(c)
		if !ok || e != nil || r.digest != d {
			return errAuthorityUnknown
		}
	}
	high := s.high
	if high == math.MaxUint64 {
		return errAuthorityCapacity
	}
	high++
	txn := ustr(high)
	ids := make([]string, 0, len(next))
	for id := range next {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]scopeRowV2, 0, len(ids))
	for _, id := range ids {
		if !serverIDPattern.MatchString(id) {
			return errAuthorityUnknown
		}
		cfg := next[id]
		d, e := fullBindingV2(cfg)
		if e != nil {
			return e
		}
		if r, ok := s.row(id); ok {
			if r.digest == d {
				out = append(out, r)
				continue
			}
			if sameSpawnConfig(old[id], cfg) {
				return fmt.Errorf("%w: cross-process projection witness required", errAuthorityUnknown)
			}
		}
		if high == math.MaxUint64 {
			return errAuthorityCapacity
		}
		high++
		out = append(out, scopeRowV2{id, ustr(high), d, 0})
	}
	s.high, s.state = high, 1
	s.prep = &scopePrepareV2{1, oldDoc, newDoc, txn, out}
	return nil
}
func (s *scopeTableV2) advance(txn string, from, to int) error {
	if s.quarantine != 0 || s.prep == nil || s.prep.txn != txn || s.state != from {
		return errAuthorityUnknown
	}
	if !(from == 1 && to == 2 || from == 2 && to == 3 || from == 2 && to == 5 || from == 5 && to == 3) {
		return errAuthorityUnknown
	}
	s.state, s.prep.state = to, to
	return nil
}
func (s *scopeTableV2) fold(txn string) error {
	if s.prep == nil || s.prep.txn != txn || s.state != 3 || s.quarantine != 0 {
		return errAuthorityUnknown
	}
	s.rows, s.current, s.state, s.prep = s.prep.rows, s.prep.target, 0, nil
	return nil
}
func (s *scopeTableV2) abortUnattempted(txn, doc string) error {
	if s.prep == nil || s.prep.txn != txn || s.state != 1 || s.current != doc || s.quarantine != 0 {
		return errAuthorityUnknown
	}
	s.state, s.prep = 4, nil
	return nil
}

func scopeDocImage(path string) (string, error) {
	f, e := os.Open(path)
	if errors.Is(e, os.ErrNotExist) {
		return chash([]byte("lc.catalog.config.v2\x00\x00")), nil
	}
	if e != nil {
		return "", e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() > MaxConfigBytes {
		return "", errAuthorityUnknown
	}
	raw, e := io.ReadAll(io.LimitReader(f, MaxConfigBytes+1))
	if e != nil || len(raw) > MaxConfigBytes {
		return "", errAuthorityUnknown
	}
	return chash(append([]byte("lc.catalog.config.v2\x00\x01"), raw...)), nil
}

type catalogDocPair [2]scopeProofSource
type docLeasePair struct {
	byKind [2]lockedScope
	order  [2]int
}

func (p *catalogDocPair) hold() (*docLeasePair, error) { return p.holdFor(-1) }
func (p *catalogDocPair) holdFor(recoveryKind int) (*docLeasePair, error) {
	if p == nil || p[0].key == p[1].key {
		return nil, errNoDeploymentGate
	}
	l := &docLeasePair{order: [2]int{0, 1}}
	if p[1].key < p[0].key {
		l.order = [2]int{1, 0}
	}
	for _, k := range l.order {
		s, e := p[k].readFor(k == recoveryKind)
		if e != nil {
			l.close()
			return nil, e
		}
		l.byKind[k] = s
	}
	return l, nil
}
func (p *docLeasePair) close() {
	for i := 1; i >= 0; i-- {
		k := p.order[i]
		if p.byKind[k].lock != nil {
			p.byKind[k].lock.Close()
			p.byKind[k].lock = nil
		}
	}
}
func (p *docLeasePair) permit(c catalogCapture, retire bool) bool {
	if p == nil || c.Kind != 0 || c.TrustState != 0 || c.TrustInc != strings.Repeat("0", 32) || c.TrustEpoch != ustr(0) {
		return false
	}
	if _, shadow := p.byKind[1].t.row(c.ID); shadow {
		return false
	}
	return p.byKind[0].permits(c, retire)
}
func claimCapture(s, cl []any) catalogCapture {
	return catalogCapture{Workspace: s[0].(string), ID: s[1].(string), Kind: cl[0].(int), ScopeKey: cl[1].(string), ScopeInc: cl[2].(string), BindEpoch: cl[3].(string), Projection: cl[4].(string), LegacyFP: cl[5].(string), BindingDigest: cl[6].(string), TrustInc: cl[19].(string), TrustEpoch: cl[20].(string), TrustState: cl[21].(int)}
}

func readBoundedScopeDocument(path string) (map[string]Config, string, error) {
	f, e := os.Open(path)
	if errors.Is(e, os.ErrNotExist) {
		return map[string]Config{}, "", nil
	}
	if e != nil {
		return nil, "", e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() > MaxConfigBytes {
		return nil, "", errAuthorityUnknown
	}
	raw, e := io.ReadAll(io.LimitReader(f, MaxConfigBytes+1))
	if e != nil || len(raw) > MaxConfigBytes {
		return nil, "", errAuthorityUnknown
	}
	c, e := parseConfigBytes(raw)
	return c, configDigest(raw), e
}

type scopeProofSource struct {
	fs   *safefs.Root
	key  string
	kind int
	doc  string
}
type lockedScope struct {
	lock *safefs.CatalogLease
	t    *scopeTableV2
}

func (s scopeProofSource) readFor(recovery bool) (lockedScope, error) {
	if s.fs == nil {
		return lockedScope{}, errAuthorityUnknown
	}
	l, e := s.fs.TryCatalogLease("scope.lock", false, false)
	if e != nil {
		return lockedScope{}, e
	}
	b, e := l.ReadAuthority("scope.v2")
	var t *scopeTableV2
	if e == nil {
		t, e = readScopeV2(b, s.key)
	}
	if e == nil && (t.kind != s.kind || t.quarantine != 0 || t.prep != nil && !recovery) {
		e = errAuthorityUnknown
	}
	if e != nil {
		l.Close()
		return lockedScope{}, e
	}
	if s.doc == "" {
		l.Close()
		return lockedScope{}, errAuthorityUnknown
	}
	if recovery && t.prep != nil {
		return lockedScope{l, t}, nil
	}
	dig, e := scopeDocImage(s.doc)
	if e != nil || dig != t.current {
		l.Close()
		return lockedScope{}, errAuthorityUnknown
	}
	actual, _, e := readBoundedScopeDocument(s.doc)
	if e != nil || len(actual) != len(t.rows) {
		l.Close()
		return lockedScope{}, errAuthorityUnknown
	}
	for id, cfg := range actual {
		row, ok := t.row(id)
		d, er := fullBindingV2(cfg)
		if !ok || er != nil || row.digest != d {
			l.Close()
			return lockedScope{}, errAuthorityUnknown
		}
	}
	return lockedScope{l, t}, nil
}
func (l lockedScope) permits(c catalogCapture, retire bool) bool {
	t := l.t
	if t == nil || t.quarantine != 0 || t.prep != nil || t.kind != c.Kind || t.key != c.ScopeKey || t.inc != c.ScopeInc {
		return false
	}
	// After committed config removal, old claim epoch need not equal the new
	// one. The still-authentic historical Root descriptor limits the exact bytes.
	if retire {
		return true
	}
	row, ok := t.row(c.ID)
	return ok && row.epoch == c.BindEpoch && row.digest == c.BindingDigest
}

var errNoDeploymentGate = errors.New("managed Catalog has no verified deployment admission")
