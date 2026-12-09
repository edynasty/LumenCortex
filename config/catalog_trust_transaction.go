package config

import (
	"context"
	"errors"
	"fmt"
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
	return decodeTrust(b, j.key)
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
func scopeDoc(path string) ([]byte, bool, error) {
	p, e := safefs.PinCatalogDocument(path)
	if e != nil {
		return nil, false, e
	}
	defer p.Close()
	return p.Read(maxFileBytes)
}
func planMembership(raw []byte, present bool, key string) (map[string]bool, error) {
	if !present {
		return map[string]bool{}, nil
	}
	f, e := Parse(raw)
	if e != nil {
		return nil, e
	}
	return physicalMembership(f.TrustedWorkspaces, key)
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
	if prevDigest != expected {
		return p, p.Conflict(ErrConflict)
	}
	t, e := j.read()
	if e != nil {
		return eb("read-trust", e)
	}
	oldSet, e := planMembership(old, present, j.key)
	if e != nil {
		return eb("previous-membership", e)
	}
	newSet, e := planMembership(newRaw, true, j.key)
	if e != nil {
		return eb("target-membership", e)
	}
	prevDoc, targetDoc := docWitness(old, present), docWitness(newRaw, true)
	if e = t.prepare(prevDoc, targetDoc, oldSet, newSet); e != nil {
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
	if t.prep == nil && t.doc != doc {
		t.quarantine = 1
		return errors.Join(errTrustUnknown, j.store(t))
	}
	keys, e := planMembership(raw, present, j.key)
	if e != nil {
		return e
	}
	d, e := setWitness(keys)
	if e != nil {
		return e
	}
	if t.prep == nil {
		if doc != t.doc || d != t.set {
			t.quarantine = 1
			return errors.Join(errTrustUnknown, j.store(t))
		}
		return nil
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
