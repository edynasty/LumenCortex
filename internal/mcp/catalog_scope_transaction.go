package mcp

import (
	"context"
	"errors"
	"github.com/edynasty/LumenCortex/internal/safefs"
)

// Scope transactions below are for a fully enrolled and locked, trust-independent
// Global participant. They do not authorize a deployment or a Project grant.
func (l lockedScope) persist() error {
	b, e := l.t.encode()
	if e != nil {
		return e
	}
	_, e = l.lock.WriteAuthority("scope.v2", b)
	return e
}
func (j rootJournal) saveScope(ctx context.Context, target []byte, expected string) (safefs.Publication, error) {
	p := safefs.NewPublication("", expected, configDigest(target))
	before := func(stage string, e error) (safefs.Publication, error) { return p, p.Rejected(stage, e) }
	if j.docs == nil {
		return before("deployment-admission", errNoDeploymentGate)
	}
	src := j.docs[0]
	p.Document = src.doc
	if len(target) > MaxConfigBytes {
		return before("size", errAuthorityCapacity)
	}
	next, e := parseConfigBytes(target)
	if e != nil {
		return before("validate", e)
	}
	guards, e := j.docs.hold()
	if e != nil {
		return before("document-locks", e)
	}
	defer guards.close()
	l := guards.byKind[0]
	t := l.t
	old, oldDigest, e := readBoundedScopeDocument(src.doc)
	if e != nil {
		return before("read-current", e)
	}
	if oldDigest != expected {
		return p, p.Conflict(ErrConfigConflict)
	}
	prior := t.current
	dest := chash(append([]byte("lc.catalog.config.v2\x00\x01"), target...))
	if e = t.prepare(prior, dest, old, next); e != nil {
		return before("prepare", e)
	}
	q := t.prep
	txn := unum(q.txn)
	p.Transaction = t.inc + ":" + q.txn
	x, e := j.open(ctx)
	if e != nil {
		return before("root-lock", e)
	}
	defer x.lock.Close()
	// Compute the whole in-memory bounded local root delta before persisting
	// any prepare. Pending retirement in an affected lane is not overwritten.
	for _, v := range x.r.slots {
		if v == nil {
			continue
		}
		s := v.([]any)
		if s[4] == nil {
			continue
		}
		d := s[4].([]any)
		if d[0] != 0 || d[1] != t.key || d[2] != t.inc {
			continue
		}
		id := s[1].(string)
		oldrow, ok := t.row(id)
		if !ok {
			continue
		}
		n, exists := next[id]
		if exists {
			dig, err := fullBindingV2(n)
			if err != nil {
				return before("binding-digest", err)
			}
			if oldrow.digest == dig {
				continue
			}
		}
		if _, shadow := guards.byKind[1].t.row(id); shadow || d[12] != 0 {
			return before("trust-dependent-scope", errNoDeploymentGate)
		}
		if d[3] != oldrow.epoch || d[6] != oldrow.digest {
			return before("prior-owner", errAuthorityUnknown)
		}
		if e = x.r.arm(s, 0, txn, prior, dest); e != nil {
			return before("root-capacity-or-owner", e)
		}
		cl := s[6].([]any)
		cl[14], cl[15] = 0, 1 // staged config cause; absolutely no target deletion yet
	}
	if e = l.persist(); e != nil {
		return before("persist-scope-prearm", e)
	}
	if e = x.save(); e != nil {
		return before("persist-root-prearm", e)
	}
	if e = ctx.Err(); e != nil {
		return before("cancel-before-start-tag", e)
	}
	if e = t.advance(q.txn, 1, 2); e != nil {
		return before("scope-start-tag", e)
	}
	if e = l.persist(); e != nil {
		return before("persist-scope-start-tag", e)
	}
	p, e = safefs.PublishDocument(p, target)
	if e != nil {
		var pe *safefs.PublicationError
		if errors.Is(e, safefs.ErrSaveUnpublished) && errors.As(e, &pe) && pe.Evidence.Transaction == p.Transaction && pe.Evidence.NoEffect {
			// The initiating invocation has a positively typed no-rename witness.
			finishScopeClaims(x, t, false)
			re := x.save()
			if re == nil {
				t.prep, t.state = nil, 4
				re = l.persist()
			}
			return p, safefs.WithPublicationDiagnostic(e, re)
		}
		re := t.advance(q.txn, 2, 5)
		if re == nil {
			re = l.persist()
		}
		return p, safefs.WithPublicationDiagnostic(e, re)
	}
	if e = t.advance(q.txn, 2, 3); e == nil {
		e = l.persist()
	}
	if e == nil {
		finishScopeClaims(x, t, true)
		e = x.save()
	}
	if e == nil {
		e = t.fold(q.txn)
	}
	if e == nil {
		e = l.persist()
	}
	if e != nil {
		return p, p.FinalizationFailed(e)
	}
	return p, nil
}

// reconcileScopeOne never substitutes old matching bytes for a positive
// non-publication witness. It owns the original prepared transaction and
// proves the target file and parent durability before moving forward.
func (j rootJournal) reconcileScopeOne(ctx context.Context) error {
	return j.reconcileScopeKind(ctx, 0)
}
func (j rootJournal) reconcileScopeKind(ctx context.Context, k int) error {
	if j.docs == nil {
		return errNoDeploymentGate
	}
	g, e := j.docs.holdFor(k)
	if e != nil {
		return e
	}
	defer g.close()
	l := g.byKind[k]
	t := l.t
	if t.prep == nil {
		return nil
	}
	q := t.prep
	src := j.docs[k]
	pin, e := safefs.PinCatalogDocument(src.doc)
	if e != nil {
		return e
	}
	defer pin.Close()
	raw, present, e := pin.Read(MaxConfigBytes)
	if e != nil {
		return e
	}
	doc := chash([]byte("lc.catalog.config.v2\x00\x00"))
	if present {
		doc = chash(append([]byte("lc.catalog.config.v2\x00\x01"), raw...))
	}
	x, e := j.open(ctx)
	if e != nil {
		return e
	}
	defer x.lock.Close()
	switch t.state {
	case 1:
		if doc != q.prev {
			return errAuthorityUnknown
		}
		finishScopeClaims(x, t, false)
		if e = x.save(); e != nil {
			return e
		}
		if e = t.abortUnattempted(q.txn, doc); e != nil {
			return e
		}
		return l.persist()
	case 2, 3, 5:
		if doc != q.target {
			return errAuthorityUnknown
		}
		if !present {
			return errAuthorityUnknown
		}
		if e = pin.Resync(raw); e != nil {
			return e
		}
		if t.state != 3 {
			if e = t.advance(q.txn, t.state, 3); e != nil {
				return e
			}
			if e = l.persist(); e != nil {
				return e
			}
		}
		finishScopeClaims(x, t, true)
		if e = x.save(); e != nil {
			return e
		}
		if e = t.fold(q.txn); e != nil {
			return e
		}
		return l.persist()
	default:
		return errAuthorityUnknown
	}
}

func finishScopeClaims(x *rootTxn, t *scopeTableV2, commit bool) {
	q := t.prep
	for _, v := range x.r.slots {
		if v == nil {
			continue
		}
		s := v.([]any)
		if s[6+t.kind] == nil {
			continue
		}
		cl := s[6+t.kind].([]any)
		if cl[0] != t.kind || cl[1] != t.key || cl[2] != t.inc || cl[11] != q.prev || cl[12] != q.target || cl[13] != q.txn || cl[14] != 0 || cl[15] != 1 {
			continue
		}
		if commit {
			cl[14] = 1
		} else {
			s[6+t.kind] = nil
		}
	}
}
