package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"

	"github.com/edynasty/LumenCortex/internal/safefs"
)

// trustJournal holds a bounded, already-enrolled installation's one physical
// global-document lock. Opening a user-specified directory, an environment
// switch, or merely finding this record is not permission to enter managed mode.
type trustJournal struct {
	lock *safefs.CatalogLease
	key  string
}

func (j trustJournal) read() (*trustTable, error) {
	b, e := j.lock.ReadAuthority("trust.v2")
	if e != nil {
		return nil, e
	}
	t, e := decodeTrust(b, j.key)
	if e == nil && trustVolatile.Denied(j.key, t.inc) {
		return nil, errTrustUnknown
	}
	return t, e
}
func (j trustJournal) store(t *trustTable) error {
	if t == nil || t.key != j.key {
		return errTrustUnknown
	}
	b, e := t.encode()
	if e != nil {
		return e
	}
	_, e = j.lock.WriteAuthority("trust.v2", b)
	return e
}
func (j trustJournal) enroll(key string, actual bool) (trustRow, error) {
	t, e := j.read()
	if e != nil {
		return trustRow{}, e
	}
	r, e := t.enroll(key, actual)
	if e != nil {
		return trustRow{}, e
	}
	if e = j.store(t); e != nil {
		return trustRow{}, e
	}
	return r, nil
}
func physicalMembership(entries []string, authorityKey string) (map[string]bool, error) {
	keys := make(map[string]bool)
	for _, path := range entries {
		if !filepath.IsAbs(path) {
			continue
		} // non-applicable other-OS absolute syntax
		real, e := filepath.EvalSymlinks(path)
		if e != nil {
			return nil, errTrustUnknown
		}
		k, e := safefs.PhysicalCatalogDirectory(real)
		if e != nil {
			return nil, errTrustUnknown
		}
		keys[trustH([]byte("lc.catalog.workspace.v2\x00"+authorityKey+"\x00"+k))] = true
	}
	return keys, nil
}

var trustVolatile safefs.CatalogProcessFences

func fenceTrust(t *trustTable, store func(*trustTable) error) error {
	t.quarantine = 1
	e := store(t)
	if e != nil {
		trustVolatile.Remember(t.key, t.inc)
	}
	return errors.Join(errTrustUnknown, e)
}

type membershipObservation struct{ live, missing, spellings map[string]bool }

func observeMembership(raw []byte, present bool, key string, legacy bool) (membershipObservation, error) {
	o := membershipObservation{map[string]bool{}, map[string]bool{}, map[string]bool{}}
	if !present {
		return o, nil
	}
	f, e := membershipFile(raw, legacy)
	if e != nil {
		return o, e
	}
	for _, path := range f.TrustedWorkspaces {
		if !filepath.IsAbs(path) {
			continue
		}
		path = filepath.Clean(path)
		o.spellings[path] = true
		real, e := filepath.EvalSymlinks(path)
		if errors.Is(e, os.ErrNotExist) {
			o.missing[path] = true
			continue
		}
		if e != nil {
			return o, e
		}
		id, e := safefs.PhysicalCatalogDirectory(real)
		if errors.Is(e, os.ErrNotExist) {
			o.missing[path] = true
			continue
		}
		if e != nil {
			return o, e
		}
		o.live[trustH([]byte("lc.catalog.workspace.v2\x00"+key+"\x00"+id))] = true
	}
	return o, nil
}

// Only a matching digest authenticates a reconstructed previous set. Rows
// are bounded durable evidence, never inferred paths and never proof of a live grant.
func (o membershipObservation) prior(t *trustTable, want string, target bool) (map[string]bool, bool) {
	out := maps.Clone(o.live)
	if h, _ := setWitness(out); h == want {
		return out, true
	}
	if len(o.missing) == 0 {
		return nil, false
	}
	for i, r := range t.rows {
		member := r.member
		if target && t.prep != nil {
			for _, d := range t.prep.deltas {
				if d.index == i {
					member = d.member
					break
				}
			}
		}
		if member == 1 {
			out[r.key] = true
		}
	}
	h, e := setWitness(out)
	return out, e == nil && h == want
}

// settledMembership is a read-only consistency check, not reconstructed grant
// evidence. If a member is opaque, a healthy workspace still needs its own
// physically resolved key and matching enrolled row in TryHold.
func (o membershipObservation) settledMembership(t *trustTable) bool {
	if prior, exact := o.prior(t, t.set, false); exact {
		for _, r := range t.rows {
			if r.member != tmember(prior[r.key]) {
				return false
			}
		}
		return true
	}
	// An opaque vanished identity can explain an unverifiable set digest;
	// it cannot explain a positively observed nonmember becoming a member.
	// Each distinct absent active row also needs its own missing spelling.
	// If those rows account for *all* missing spellings, the reconstruction
	// above would have matched: there is no opaque identity left to explain it.
	unseenActive := 0
	for _, r := range t.rows {
		if o.live[r.key] {
			if r.member != 1 {
				return false
			}
		} else if r.member == 1 {
			unseenActive++
		}
	}
	return unseenActive < len(o.missing)
}

// A missing document is distinguishable from a file containing zero bytes.
// Prearm cannot have published; committed cannot point to the preimage.
// Started/unknown with the preimage remains unresolved, not quarantined by itself.
func (t *trustTable) permitsObservation(doc string, present bool) bool {
	q := t.prep
	if q == nil {
		return doc == t.doc
	}
	switch t.decision {
	case 1:
		return doc == q.prevDoc
	case 2, 5:
		return doc == q.prevDoc || (present && doc == q.targetDoc)
	case 3:
		return present && doc == q.targetDoc
	default:
		return false
	}
}

func (t *trustTable) prepareObservation(oldDoc, newDoc string, old, next membershipObservation) error {
	before, ok := old.prior(t, t.set, false)
	if !ok { // no data can recover an opaque untracked key from a single hash
		if len(old.missing) == 0 {
			return errTrustUnknown
		}
		if !maps.Equal(old.spellings, next.spellings) || !maps.Equal(old.missing, next.missing) || !maps.Equal(old.live, next.live) {
			return ErrTrustMembershipUnresolved
		}
		rows := map[string]bool{}
		for _, r := range t.rows {
			if r.member == 1 {
				rows[r.key] = true
			}
		}
		return t.prepareSets(oldDoc, newDoc, rows, rows, t.set, t.set)
	}
	after := maps.Clone(next.live)
	if len(next.missing) > 0 { // no new unresolved name can confer a grant
		if !maps.Equal(old.missing, next.missing) {
			return ErrTrustMembershipUnresolved
		}
		for k := range before {
			if !old.live[k] {
				after[k] = true
			}
		}
	}
	return t.prepare(oldDoc, newDoc, before, after)
}
func scopeDoc(path string) ([]byte, bool, error) {
	p, e := safefs.PinCatalogDocument(path)
	if e != nil {
		return nil, false, e
	}
	defer p.Close()
	return p.Read(maxFileBytes)
}
func planMembership(raw []byte, present bool, key string) (map[string]bool, error) {
	return planMembershipMode(raw, present, key, false)
}
func planMembershipMode(raw []byte, present bool, key string, legacy bool) (map[string]bool, error) {
	if !present {
		return map[string]bool{}, nil
	}
	f, e := membershipFile(raw, legacy)
	if e != nil {
		return nil, e
	}
	return physicalMembership(f.TrustedWorkspaces, key)
}

// Parse the retired field only for the migration's fingerprinted preimage (or
// that exact prepared preimage on recovery). Normal config parsing is unchanged.
func membershipFile(raw []byte, legacy bool) (File, error) {
	f, e := Parse(raw)
	if !legacy || !errors.Is(e, ErrSubagentModelRetired) {
		return f, e
	}
	v, er := decodeGeneric(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")))
	if er != nil {
		return File{}, er
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return File{}, ErrInvalidConfig
	}
	if _, ok = obj["subagentModel"].(string); !ok {
		return File{}, ErrInvalidConfig
	}
	delete(obj, "subagentModel")
	b, er := json.Marshal(obj)
	if er != nil {
		return File{}, er
	}
	return Parse(b)
}
func (j trustJournal) bootstrap(doc, set string) error {
	raw, e := j.lock.ReadAuthority("trust.v2")
	if e == nil || !errors.Is(e, os.ErrNotExist) || len(raw) > 0 {
		return errTrustUnknown
	}
	t, e := newTrustTable(j.key, doc, set)
	if e != nil {
		return e
	}
	return j.store(t)
}

type trustWrites struct {
	publish func(safefs.Publication, []byte) (safefs.Publication, error)
	store   func(*trustTable) error
}

func (j trustJournal) save(ctx context.Context, path string, newRaw []byte, expected string) (safefs.Publication, error) {
	return j.saveWith(ctx, path, newRaw, expected, trustWrites{safefs.PublishDocument, j.store})
}
func (j trustJournal) saveWith(ctx context.Context, path string, newRaw []byte, expected string, w trustWrites) (safefs.Publication, error) {
	return j.saveWithMode(ctx, path, newRaw, expected, w, false)
}
func (j trustJournal) saveWithMode(ctx context.Context, path string, newRaw []byte, expected string, w trustWrites, legacyMigration bool) (safefs.Publication, error) {
	p := safefs.NewPublication(path, expected, Digest(newRaw))
	eb := func(phase string, err error) (safefs.Publication, error) { return p, p.Rejected(phase, err) }
	if err := ctx.Err(); err != nil {
		return eb("cancel-before-prepare", err)
	}
	old, present, e := scopeDoc(path)
	if e != nil {
		return eb("read-config", e)
	}
	prevDigest := ""
	if present {
		prevDigest = Digest(old)
	}
	t, e := j.read()
	if e != nil {
		return eb("read-trust", e)
	}
	prevDoc, targetDoc := docWitness(old, present), docWitness(newRaw, true)
	if t.quarantine != 0 {
		return eb("quarantined", errTrustUnknown)
	}
	if !t.permitsObservation(prevDoc, present) {
		return eb("observed-trust-drift", fenceTrust(t, w.store))
	}
	if prevDigest != expected {
		return p, p.Conflict(ErrConflict)
	}
	if t.prep != nil {
		return eb("prepare-trust", errTrustBusy)
	}
	before, e := observeMembership(old, present, j.key, legacyMigration)
	if e != nil {
		return eb("previous-membership", e)
	}
	after, e := observeMembership(newRaw, true, j.key, false)
	if e != nil {
		return eb("target-membership", e)
	}
	if e = t.prepareObservation(prevDoc, targetDoc, before, after); e != nil {
		return eb("prepare-trust", e)
	}
	q := t.prep.txn
	p.Transaction = t.inc + ":" + trustU(q)
	if e = w.store(t); e != nil {
		return eb("persist-prearm", e)
	}
	// No target rename can have started while decision 1 is the only
	// durable tag. Cancellation at this boundary is positive non-publication.
	if e = ctx.Err(); e != nil {
		abort := t.abortNeverStarted(q, prevDoc)
		if abort == nil {
			abort = w.store(t)
		}
		return eb("cancel-prearmed", errors.Join(e, abort))
	}
	if e = t.mark(q, 1, 2); e != nil {
		return eb("start-tag", e)
	}
	if e = w.store(t); e != nil {
		return eb("persist-start-tag", e)
	}
	p, e = w.publish(p, newRaw)
	if e != nil {
		if errors.Is(e, safefs.ErrSaveUnpublished) {
			// The *same* physical publication primitive proved it stopped
			// before the target rename, despite a publish-started tag.
			var pe *safefs.PublicationError
			if errors.As(e, &pe) && pe.Evidence.Transaction == t.inc+":"+trustU(q) && pe.Evidence.NoEffect {
				t.prep, t.decision = nil, 4
				return p, safefs.WithPublicationDiagnostic(e, w.store(t))
			}
		}
		if mark := t.mark(q, 2, 5); mark == nil {
			return p, safefs.WithPublicationDiagnostic(e, w.store(t))
		}
		return p, e
	}
	if p.Outcome != safefs.DurablyPublished {
		return p, errTrustUnknown
	}
	if e = t.mark(q, 2, 3); e != nil {
		return p, p.FinalizationFailed(e)
	}
	if e = w.store(t); e != nil {
		return p, p.FinalizationFailed(e)
	}
	if e = t.fold(q); e != nil {
		return p, p.FinalizationFailed(e)
	}
	if e = w.store(t); e != nil {
		return p, p.FinalizationFailed(e)
	}
	return p, nil
}

// recover works under the same lock. Merely seeing yesterday's config bytes
// never restores an epoch after a possible publication.
func (j trustJournal) recover(ctx context.Context, path string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	t, e := j.read()
	if e != nil {
		return e
	}
	if t.quarantine != 0 {
		return errTrustUnknown
	}
	raw, present, e := scopeDoc(path)
	if e != nil {
		return e
	}
	doc := docWitness(raw, present)
	if !t.permitsObservation(doc, present) {
		return fenceTrust(t, j.store)
	}
	if t.prep == nil {
		obs, e := observeMembership(raw, present, j.key, false)
		if e != nil {
			return e
		}
		if !obs.settledMembership(t) {
			return errTrustUnknown
		}
		return nil
	} // No enrollment or grant from reconstructed historical keys.
	obs, e := observeMembership(raw, present, j.key, doc == t.prep.prevDoc)
	if e != nil {
		return e
	}
	target := doc == t.prep.targetDoc
	d := t.prep.prevSet
	if target {
		d = t.prep.targetSet
	}
	if _, ok := obs.prior(t, d, target); !ok && !(len(obs.missing) > 0 && t.prep.kind == 1) {
		return errTrustUnknown
	}
	q := t.prep.txn
	switch t.decision {
	case 1:
		if doc != t.prep.prevDoc || d != t.prep.prevSet {
			return errTrustUnknown
		}
		if e = t.abortNeverStarted(q, doc); e != nil {
			return e
		}
		return j.store(t)
	case 2, 3, 5:
		if !present || doc != t.prep.targetDoc || d != t.prep.targetSet {
			return errTrustUnknown
		}
		// Exclude path substitution, pin exact bytes and positively re-sync
		// the named file and its parent under the physical document lock.
		pin, er := safefs.PinCatalogDocument(path)
		if er != nil {
			return er
		}
		defer pin.Close()
		if e = pin.Resync(raw); e != nil {
			return e
		}
		if t.decision != 3 {
			if e = t.mark(q, t.decision, 3); e != nil {
				return e
			}
			if e = j.store(t); e != nil {
				return e
			}
		}
		if e = t.fold(q); e != nil {
			return e
		}
		return j.store(t)
	default:
		return errTrustUnknown
	}
}
func (t *trustTable) witness(key string, live bool) (trustRow, bool) {
	i := sort.Search(len(t.rows), func(i int) bool { return t.rows[i].key >= key })
	if t.quarantine != 0 || i == len(t.rows) || t.rows[i].key != key || t.rows[i].member != tmember(live) {
		return trustRow{}, false
	}
	if t.prep != nil {
		for _, d := range t.prep.deltas {
			if d.index == i {
				return trustRow{}, false
			}
		}
	}
	return t.rows[i], true
}

// No exported operation grants mutation authority from a generic CLI, shell or
// background callback. Deployment admission and the live trust resolver remain separate.
func (j trustJournal) String() string { return fmt.Sprintf("catalog trust journal %s", j.key) }
