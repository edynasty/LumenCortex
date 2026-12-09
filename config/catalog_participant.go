package config

import (
	"context"
	"errors"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"os"
	"path/filepath"
	"runtime"
)

// CatalogTrustParticipant is bookkeeping for an already-enrolled, independently
// selected deployment. Neither its constructor nor a persisted document grants
// workspace trust or permission to enable managed deployment.
type CatalogTrustParticipant struct {
	root                *safefs.Root
	doc, key, workspace string
	docParent           string
}
type CatalogTrustSnapshot struct {
	Incarnation, Epoch string
	Granted, Tracked   bool
	lock               *safefs.CatalogLease
}

func (s *CatalogTrustSnapshot) Close() {
	if s != nil && s.lock != nil {
		s.lock.Close()
		s.lock = nil
	}
}
func OpenCatalogTrustParticipant(meta, doc, workspace string) (*CatalogTrustParticipant, error) {
	r, e := safefs.Open(meta)
	if e != nil {
		return nil, e
	}
	p := &CatalogTrustParticipant{root: r, doc: doc, workspace: workspace}
	parent, e := safefs.PhysicalCatalogDirectory(filepath.Dir(doc))
	if e != nil {
		r.Close()
		return nil, e
	}
	install, e := safefs.PhysicalCatalogDirectory(meta)
	if e != nil {
		r.Close()
		return nil, e
	}
	p.docParent = parent
	p.key = trustH([]byte("lc.catalog.trust-document.v2\x00" + install + "\x00" + parent + "\x00" + filepath.Base(doc)))
	return p, nil
}
func (p *CatalogTrustParticipant) Close() {
	if p != nil {
		p.root.Close()
	}
}
func (p *CatalogTrustParticipant) original() bool {
	if p == nil {
		return false
	}
	k, e := safefs.PhysicalCatalogDirectory(filepath.Dir(p.doc))
	return e == nil && k == p.docParent
}
func (p *CatalogTrustParticipant) Hold(ctx context.Context) (*CatalogTrustSnapshot, error) {
	if !p.original() {
		return nil, errTrustUnknown
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	l, e := p.root.TryCatalogLease("trust.lock", false, false)
	if e != nil {
		return nil, e
	}
	bad := func(e error) (*CatalogTrustSnapshot, error) { l.Close(); return nil, e }
	j := trustJournal{l, p.key}
	t, e := j.read()
	if e != nil {
		return bad(e)
	}
	raw, present, e := scopeDoc(p.doc)
	if e != nil {
		return bad(e)
	}
	if t.quarantine != 0 {
		return bad(errTrustUnknown)
	}
	d := docWitness(raw, present)
	if t.prep == nil && d != t.doc {
		t.quarantine = 1
		return bad(errors.Join(errTrustUnknown, j.store(t)))
	}
	keys, e := planMembership(raw, present, p.key)
	if e != nil {
		return bad(e)
	}
	h, e := setWitness(keys)
	if e != nil {
		return bad(e)
	}
	if t.prep == nil {
		if t.doc != d || t.set != h {
			t.quarantine = 1
			return bad(errors.Join(errTrustUnknown, j.store(t)))
		}
	} else if !((t.prep.prevDoc == d && t.prep.prevSet == h) || (t.prep.targetDoc == d && t.prep.targetSet == h)) {
		return bad(errTrustUnknown)
	}
	ws, e := physicalMembership([]string{p.workspace}, p.key)
	if e != nil || len(ws) != 1 {
		return bad(errTrustUnknown)
	}
	for k := range ws {
		row, ok := t.witness(k, keys[k])
		if !ok {
			return &CatalogTrustSnapshot{lock: l}, nil
		}
		return &CatalogTrustSnapshot{t.inc, trustU(row.epoch), row.member == 1, true, l}, nil
	}
	return bad(errTrustUnknown)
}
func (p *CatalogTrustParticipant) Reconcile(ctx context.Context) error {
	if !p.original() {
		return errTrustUnknown
	}
	l, e := p.root.TryCatalogLease("trust.lock", false, false)
	if e != nil {
		return e
	}
	defer l.Close()
	return (trustJournal{l, p.key}).recover(ctx, p.doc)
}
func (p *CatalogTrustParticipant) save(ctx context.Context, raw []byte, expected string) (safefs.Publication, error) {
	if !p.original() {
		q := safefs.NewPublication(p.doc, expected, Digest(raw))
		return q, q.Rejected("trust-parent-changed", errTrustUnknown)
	}
	l, e := p.root.TryCatalogLease("trust.lock", false, false)
	if e != nil {
		q := safefs.NewPublication(p.doc, expected, Digest(raw))
		return q, q.Rejected("trust-lock", e)
	}
	defer l.Close()
	j := trustJournal{l, p.key}
	pinned, er := safefs.PinCatalogDocument(p.doc)
	if er != nil {
		q := safefs.NewPublication(p.doc, expected, Digest(raw))
		return q, q.Rejected("pin-trust-document", er)
	}
	defer pinned.Close()
	return j.saveWith(ctx, p.doc, raw, expected, trustWrites{pinned.Publish, j.store})
}

// Never enroll on open/inspection. A domain is provisioned only by an independently
// controlled operator; this code does not infer a new grant from namespace presence.
func (p *CatalogTrustParticipant) MatchesDocument(path string) bool {
	if p == nil {
		return false
	}
	a, e := os.Stat(filepath.Dir(path))
	b, e2 := os.Stat(filepath.Dir(p.doc))
	return e == nil && e2 == nil && os.SameFile(a, b) && filepath.Base(path) == filepath.Base(p.doc)
}

// participatingGlobal routes a previously enrolled Global config writer only. It
// cannot enroll a domain or offer/disclose persistent MCP data.
func participatingGlobal(path string) (*CatalogTrustParticipant, bool, error) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return nil, false, nil
	}
	gd, e := GlobalDir()
	if e != nil {
		return nil, false, nil
	}
	if canonical, e := filepath.EvalSymlinks(gd); e == nil {
		gd = canonical
	}
	global := filepath.Join(gd, FileName)
	if filepath.Base(path) != filepath.Base(global) {
		return nil, false, nil
	}
	a, ae := os.Stat(filepath.Dir(path))
	b, be := os.Stat(filepath.Dir(global))
	if ae != nil || be != nil {
		if filepath.Clean(path) != filepath.Clean(global) {
			return nil, false, nil
		}
	} else if !os.SameFile(a, b) {
		return nil, false, nil
	}
	meta, _, e := safefs.CatalogDocumentAddress(global, "trust")
	if os.IsNotExist(e) {
		return nil, false, nil
	}
	if e != nil {
		return nil, false, e
	}
	found, e := safefs.CatalogParticipantExists(meta)
	if !found || e != nil {
		return nil, false, e
	}
	p, e := OpenCatalogTrustParticipant(meta, global, "")
	return p, true, e
}
