package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (s *server) captureDiscovery(ctx context.Context, cfg Config, gen, fence uint64) *catalogCapture {
	r := s.registry
	if r == nil {
		return nil
	}
	d := r.managed.Load()
	if d == nil {
		return nil
	}
	s.mu.Lock()
	key, sc, inst := s.key, s.scope, s.instanceID
	s.mu.Unlock()
	// This managed root belongs only to the primary physical workspace.
	// An auxiliary live server is not a failed managed publication. Genuine
	// transport/lifecycle failures still belong to that server's own LastError.
	if ws, _, ok := strings.Cut(key, "\x00"); ok && ws != d.ws {
		return nil
	}
	c, e := d.capture(ctx, key, cfg, sc, inst, gen, fence)
	if e != nil {
		r.noteManagedFailure(e)
		return nil
	}
	return &c
}
func sameDiscoveryOwner(a, b *catalogCapture) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, y := *a, *b
	x.observed, y.observed = catalogObservedSlot{}, catalogObservedSlot{}
	x.LiveFence = 0
	y.LiveFence = 0
	return x == y
}
func (s *server) flushManaged(parent context.Context, d *CatalogParticipantSet, ticket catalogWriteTicket) error {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	r := s.registry
	seq, tr := r.sampleProjectTrust()
	r.mu.Lock()
	s.mu.Lock()
	first := s.evaluatePersistAuthorityLocked(ticket, r.acceptTrustObservationLocked(seq, tr))
	if first.done {
		s.mu.Unlock()
		r.mu.Unlock()
		return first.err
	}
	snap := *first.snap
	snap.tools = cloneTools(snap.tools)
	s.mu.Unlock()
	r.mu.Unlock()
	fail := func(e error) error {
		if e == nil {
			return nil
		}
		r.noteManagedFailure(e)
		r.recordSlotPersistError(ticket.path, s.key, ticket.cfg.ID, ticket.scope, ticket.cfgLife, snap.rev, e)
		return fmt.Errorf("%w: %s %w", errCatalogPersist, catalogPersistErrPrefix, e)
	}
	if snap.origin == nil {
		return fail(errAuthorityUnknown)
	}
	captured := *snap.origin
	guard := func(seq uint64, tr bool) func() (func(), error) {
		return func() (func(), error) {
			r.mu.Lock()
			s.mu.Lock()
			unlock := func() { s.mu.Unlock(); r.mu.Unlock() }
			ev := s.evaluatePersistAuthorityLocked(ticket, r.acceptTrustObservationLocked(seq, tr))
			if ev.done || ev.snap.rev != snap.rev || ev.snap.origin == nil || *ev.snap.origin != captured || ev.snap.gen != snap.gen || r.managed.Load() != d {
				unlock()
				if ev.err != nil {
					return nil, ev.err
				}
				return nil, errAuthorityFenced
			}
			return unlock, nil
		}
	}
	var e error
	if len(snap.tools) == 0 {
		seq, tr = r.sampleProjectTrust()
		e = d.j.retireEmpty(ctx, captured, guard(seq, tr))
	} else {
		b, er := json.Marshal(snap.tools)
		if er != nil {
			return fail(er)
		}
		st, er := d.j.begin(ctx, captured, b)
		if er != nil {
			return fail(er)
		}
		defer st.close()
		if er = st.stagePayload(ctx); er != nil {
			return fail(er)
		}
		seq, tr = r.sampleProjectTrust()
		e = st.finishWith(ctx, captured, guard(seq, tr))
	}
	if e != nil {
		return fail(e)
	}
	r.mu.Lock()
	s.mu.Lock()
	// Only the exact durable operation advances this revision. A newer completion
	// wins monotonically, including if it lands before this bookkeeping runs.
	r.recordCatalogCommit(ticket.path, s.key, ticket.cfg.ID, ticket.scope, captured.LegacyFP, snap.rev, ticket.cfgLife, ticket.instanceID, len(snap.tools) > 0)
	if s.catalogContentRev == snap.rev && s.instanceID == ticket.instanceID && s.cfgLife == ticket.cfgLife && s.bindSerial == ticket.bindSerial && s.pendingPersist != nil && s.pendingPersist.rev == snap.rev && !s.pendingPersistInvalidated {
		s.persistedContentRev = snap.rev
		s.persistedLife = ticket.cfgLife
		s.persistedBindSerial = ticket.bindSerial
		s.persistedGen = snap.gen
		if strings.HasPrefix(s.lastErr, catalogPersistErrPrefix) {
			s.lastErr = ""
		}
	}
	s.mu.Unlock()
	r.mu.Unlock()
	return nil
}
func (j rootJournal) retireEmpty(ctx context.Context, c catalogCapture, guard func() (func(), error)) error {
	g, x, e := j.acquireWork(ctx, -2)
	if e != nil {
		return e
	}
	defer g.close()
	defer x.lock.Close()
	if !g.permit(c, false) {
		return errAuthorityFenced
	}
	now, e := x.observed(c.Workspace, c.ID)
	if e != nil {
		return e
	}
	if c.observed.root == "" || now != c.observed {
		return errAuthorityFenced
	}
	if guard != nil {
		u, e := guard()
		if e != nil {
			return e
		}
		defer u()
	}
	rel := positiveRel(c.Workspace, c.ID)
	idx, s, e := x.r.slot(c.Workspace, c.ID, false)
	if errors.Is(e, errAuthorityFenced) {
		return j.fs.ConfirmCatalogAbsent(rel)
	}
	if e != nil {
		return e
	}
	if s[4] == nil {
		// Even an empty slot may have an outstanding positive stage. Burn a
		// retirement fence before acknowledging absence; its stage cannot relabel.
		if s[5] != nil {
			n, e := x.r.next()
			if e != nil {
				return e
			}
			s[3] = ustr(n)
			x.r.retire = n
			if e = x.save(); e != nil {
				return e
			}
		}
		return j.fs.ConfirmCatalogAbsent(rel)
	}
	desc := s[4].([]any)
	// Current binding authority validated the fresh empty. The independently
	// authenticated prior Root descriptor supplies the obligation, not a grant.
	kind := desc[0].(int)
	historical := catalogCapture{Workspace: c.Workspace, ID: c.ID, Kind: kind, ScopeKey: desc[1].(string), ScopeInc: desc[2].(string), BindEpoch: desc[3].(string), Projection: desc[4].(string), LegacyFP: desc[5].(string), BindingDigest: desc[6].(string), TrustInc: desc[10].(string), TrustEpoch: desc[11].(string), TrustState: desc[12].(int)}
	if !g.permit(historical, true) {
		return errAuthorityFenced
	}
	lane := 6 + kind
	if s[lane] == nil {
		stamp := g.byKind[kind].t.current
		if e = x.r.arm(s, kind, 0, stamp, stamp); e != nil {
			return e
		}
		cl := s[lane].([]any)
		cl[13] = cl[10]
		if e = x.save(); e != nil {
			return e
		}
	}
	cl := s[lane].([]any)
	if !sameClaimDescriptor(desc, cl) || cl[14] != 1 && cl[14] != 2 && cl[14] != 3 {
		return errAuthorityUnknown
	}
	if e = x.fs.SettleCatalogImage(rel, cl[8].(string), v2len(cl[9])); e != nil {
		return e
	}
	s[lane], s[4] = nil, nil
	if s[5] == nil && s[6] == nil && s[7] == nil && s[8] == nil {
		x.r.slots[idx] = nil
	}
	return x.save()
}
func sameClaimDescriptor(d, cl []any) bool {
	for i := 0; i < 10; i++ {
		if d[i] != cl[i] {
			return false
		}
	}
	return d[10] == cl[19] && d[11] == cl[20] && d[12] == cl[21]
}
