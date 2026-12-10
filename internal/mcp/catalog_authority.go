package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"syscall"
	"time"

	"github.com/edynasty/LumenCortex/internal/safefs"
)

// rootJournal is only one participant in v2. Callers that capture or grant
// output also hold directory-ordered scope/trust authority. It has no Host,
// shell or MCP entrypoint to enroll or activate a deployment.
type rootJournal struct {
	fs   *safefs.Root
	key  string
	docs *catalogDocPair
}
type rootTxn struct {
	rootJournal
	lock     *safefs.CatalogLease
	r        *rootV2
	docLocks *docLeasePair
}

func (j rootJournal) open(ctx context.Context) (*rootTxn, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	l, e := j.fs.TryCatalogLease("v2/.meta/root.lock", false, false)
	if e != nil {
		return nil, e
	}
	b, e := l.ReadAuthority("manifest.v2")
	if e == nil {
		var r *rootV2
		r, e = readRootV2(b, j.key)
		if e == nil && r.quarantine == 0 {
			return &rootTxn{rootJournal: j, lock: l, r: r}, nil
		}
		if e == nil {
			e = errAuthorityUnknown
		}
	}
	l.Close()
	return nil, e
}

// Acquire GTA -> ordered Scope -> Root as one restartable read-set. No lock
// survives a retry sleep, and no target/staging action is replayed.
func (j rootJournal) acquireWork(ctx context.Context, kind int) (*docLeasePair, *rootTxn, error) {
	var g *docLeasePair
	var x *rootTxn
	e := safefs.RetryCatalogContention(ctx, func() error {
		var err error
		if kind == -2 {
			g, err = j.docs.forWork()
		} else {
			g, err = j.docs.holdFor(kind)
		}
		if err != nil {
			return err
		}
		x, err = j.open(ctx)
		if err != nil {
			g.close()
			g = nil
		}
		return err
	})
	return g, x, e
}
func (x *rootTxn) save() error {
	b, e := x.r.encode()
	if e != nil {
		return e
	}
	_, e = x.lock.WriteAuthority("manifest.v2", b)
	return e
}
func (j rootJournal) bootstrap() error {
	l, e := j.fs.TryCatalogLease("v2/.meta/root.lock", true, false)
	if e != nil {
		return e
	}
	defer l.Close()
	if _, e = l.ReadAuthority("manifest.v2"); !errors.Is(e, os.ErrNotExist) {
		return errAuthorityUnknown
	}
	for i := range 256 {
		bank, err := j.fs.TryCatalogLease(fmt.Sprintf("v2/.meta/lease-%02x.lock", i), true, false)
		if err != nil {
			return err
		}
		if err = bank.Close(); err != nil {
			return err
		}
	}
	r, e := freshRoot(j.key)
	if e != nil {
		return e
	}
	return (&rootTxn{rootJournal: j, lock: l, r: r}).save()
}

type catalogCapture struct {
	Workspace, ID, ScopeKey, ScopeInc, BindEpoch, Projection, LegacyFP, BindingDigest string
	TrustInc, TrustEpoch                                                              string
	Kind, TrustState                                                                  int
	// Process/lifetime and publication guards are sampled before this call. A
	// changing live generation cannot be relabeled onto an earlier stage.
	Instance, Generation, LiveFence uint64
	observed                        catalogObservedSlot // in-memory pre-network ownership only, never serialized
}

// A response cannot delete a different cross-process publication that landed
// after the network observation began, even under an unchanged binding epoch.
type catalogObservedSlot struct{ root, slot, retire, seq, hash, stage string }

func (x *rootTxn) observed(ws, id string) (catalogObservedSlot, error) {
	z := catalogObservedSlot{root: x.r.inc}
	_, s, e := x.r.slot(ws, id, false)
	if errors.Is(e, errAuthorityFenced) {
		return z, nil
	}
	if e != nil {
		return z, e
	}
	z.slot = s[2].(string)
	z.retire = s[3].(string)
	if s[4] != nil {
		d := s[4].([]any)
		z.seq = d[7].(string)
		z.hash = d[8].(string)
	}
	if s[5] != nil {
		z.stage = s[5].([]any)[1].(string)
	}
	return z, nil
}

type catalogV2Image struct {
	Version                                  int `json:"v"`
	Root, Incarnation, Slot, Sequence, Owner string
	Capture                                  catalogCapture
	Tools                                    json.RawMessage
}

func (c catalogCapture) owner(inc, slot string) string {
	raw, _ := json.Marshal([]any{"lc.catalog.owner.v2", inc, slot, c.Workspace, c.ID, c.Kind, c.ScopeKey, c.ScopeInc, c.BindEpoch, c.Projection, c.LegacyFP, c.BindingDigest, c.TrustInc, c.TrustEpoch, c.TrustState, ustr(c.Instance), ustr(c.Generation), ustr(c.LiveFence)})
	return chash(raw)
}
func (c catalogCapture) desc(seq, bytes string, n int) []any {
	return []any{c.Kind, c.ScopeKey, c.ScopeInc, c.BindEpoch, c.Projection, c.LegacyFP, c.BindingDigest, seq, bytes, fmt.Sprintf("%08x", n), c.TrustInc, c.TrustEpoch, c.TrustState}
}
func positiveRel(ws, id string) string { b, _ := v2Base(id); return "v2/" + ws[:16] + "/" + b }
func stageRel(ws, token, seq string) string {
	return "v2/" + ws[:16] + "/.stage-" + token + "-" + seq + ".tmp"
}
func v2len(v any) int { n, _ := strconv.ParseUint(v.(string), 16, 32); return int(n) }

type catalogStager struct {
	j                      rootJournal
	cap                    catalogCapture
	index                  int
	token, inc, seq, owner string
	image                  []byte
	descriptor             []any
	stage, bank            *safefs.CatalogLease
	wrote                  bool
}

// Close never unlinks a positive or another writer's name. Accounting remains
// in the durable reservation or stale lane until exact owner recovery.
func (s *catalogStager) close() error { return errors.Join(s.stage.Close(), s.bank.Close()) }
func (s *catalogStager) stagePayload(ctx context.Context) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if s.wrote {
		return errAuthorityFenced
	}
	if e := s.stage.StageBytes(s.image, MaxCatalogBytes); e != nil {
		return e
	}
	s.wrote = true
	return nil
}
func (j rootJournal) begin(ctx context.Context, c catalogCapture, tools json.RawMessage) (*catalogStager, error) {
	if len(tools) == 0 || len(tools) > MaxCatalogBytes || !json.Valid(tools) {
		return nil, errAuthorityUnknown
	}
	// Only a positive discovery enters staging; a verified empty result uses arm.
	var list []json.RawMessage
	if e := json.Unmarshal(tools, &list); e != nil || len(list) == 0 {
		return nil, errAuthorityUnknown
	}
	if !goodDesc(c.desc(ustr(1), chash(tools), len(tools)), 1) {
		return nil, errAuthorityUnknown
	}
	guards, x, e := j.acquireWork(ctx, -2)
	if e != nil {
		return nil, e
	}
	defer guards.close()
	defer x.lock.Close()
	if !guards.permit(c, false) {
		return nil, errAuthorityFenced
	}
	i, a, e := x.r.slot(c.Workspace, c.ID, true)
	if e != nil {
		return nil, e
	}
	if x.r.high == ^uint64(0) {
		return nil, errAuthorityCapacity
	}
	seq, slot := ustr(x.r.high+1), a[2].(string)
	owner := c.owner(x.r.inc, slot)
	raw, e := json.Marshal(catalogV2Image{21, j.key, x.r.inc, slot, seq, owner, c, tools})
	if e != nil || len(raw) > MaxCatalogBytes {
		return nil, errAuthorityCapacity
	}
	sum := chash(raw)
	res, e := x.r.prepareWrite(a, c.Kind, owner, c.TrustInc, c.TrustEpoch, sum, len(raw))
	if e != nil {
		return nil, e
	}
	if res[1] != seq {
		return nil, errAuthorityFenced
	}
	// Persist one atomic current/stale transfer BEFORE creating the temp, and
	// keep root exclusion until both close-on-exec descriptor leases are held.
	if e = x.save(); e != nil {
		return nil, e
	}
	bank, e := j.fs.TryCatalogLease(fmt.Sprintf("v2/.meta/lease-%02x.lock", res[10].(int)), false, false)
	if e != nil {
		return nil, e
	}
	st, e := j.fs.TryCatalogLease(stageRel(c.Workspace, slot, seq), true, true)
	if e != nil {
		bank.Close()
		return nil, e
	}
	return &catalogStager{j: j, cap: c, index: i, token: slot, inc: x.r.inc, seq: seq, owner: owner, image: raw, descriptor: c.desc(seq, sum, len(raw)), stage: st, bank: bank}, nil
}
func (s *catalogStager) finish(ctx context.Context, current catalogCapture) error {
	return s.finishWith(ctx, current, nil)
}

// The outer durable share is established before the short-lived Registry/server
// commit guard. No policy callback or network I/O occurs inside this nesting.
func (s *catalogStager) finishWith(ctx context.Context, current catalogCapture, guard func() (func(), error)) error {
	if !s.wrote || current != s.cap {
		return errAuthorityFenced
	}
	guards, x, e := s.j.acquireWork(ctx, -2)
	if e != nil {
		return e
	}
	defer guards.close()
	defer x.lock.Close()
	if !guards.permit(current, false) {
		return errAuthorityFenced
	}
	if x.r.inc != s.inc || s.index < 0 || s.index >= len(x.r.slots) || x.r.slots[s.index] == nil {
		return errAuthorityFenced
	}
	a := x.r.slots[s.index].([]any)
	if a[0] != current.Workspace || a[1] != current.ID || a[2] != s.token || a[5] == nil {
		return errAuthorityFenced
	}
	res := a[5].([]any)
	if res[1] != s.seq || res[2] != current.owner(x.r.inc, s.token) || res[4] != a[3] || res[7] != s.descriptor[8] || res[8] != s.descriptor[9] {
		return errAuthorityFenced
	}
	if guard != nil {
		unlock, e := guard()
		if e != nil {
			return e
		}
		defer unlock()
	}
	prev := ""
	pn := 0
	if a[4] != nil {
		d := a[4].([]any)
		if d[7] != res[3] {
			return errAuthorityFenced
		}
		prev, pn = d[8].(string), v2len(d[9])
	} else if unum(res[3]) != 0 {
		return errAuthorityFenced
	}
	p, e := s.j.fs.InstallCatalogImage(positiveRel(current.Workspace, current.ID), s.stage, prev, pn, s.descriptor[8].(string), len(s.image))
	if e != nil {
		return e
	}
	a[4], a[5] = s.descriptor, nil
	// Supersede only independently identified claims older than the exact newly
	// installed, fully synchronized publication; never remove another image.
	for k := 6; k <= 7; k++ {
		if a[k] != nil && unum(a[k].([]any)[7]) < unum(s.seq) {
			a[k] = nil
		}
	}
	if e = x.save(); e != nil {
		return p.FinalizationFailed(e)
	}
	return nil
}

type recoverySlice struct {
	Slots, Entries, Settled, Stages int
	Cursor                          int
	Start, DiskStart                int
	Incarnation                     string
	CursorPersisted                 bool
}

func (x *rootTxn) completeUnsettledPositive(s, res []any) error {
	rel := positiveRel(s[0].(string), s[1].(string))
	raw, e := x.fs.ReadAndSyncCatalog(rel, res[7].(string), v2len(res[8]))
	if e != nil {
		return e
	}
	var image catalogV2Image
	if e = json.Unmarshal(raw, &image); e != nil {
		return e
	}
	c := image.Capture
	// Exact already-landed bytes may be described historically, provided their
	// source incarnation is still proven. This does not offer them: ordinary
	// readers recheck current authority; the same pass materializes retirement.
	if !x.docLocks.permit(c, false) && !x.docLocks.permit(c, true) {
		return errAuthorityUnknown
	}
	if image.Version != 21 || image.Root != x.r.key || image.Incarnation != x.r.inc || image.Slot != s[2] || image.Sequence != res[1] || image.Owner != res[2] || image.Owner != c.owner(x.r.inc, image.Slot) || c.Workspace != s[0] || c.ID != s[1] || c.Kind != res[0] || c.TrustInc != res[5] || c.TrustEpoch != res[6] || s[3] != res[4] {
		return errAuthorityUnknown
	}
	base := ustr(0)
	if s[4] != nil {
		base = s[4].([]any)[7].(string)
	}
	if base != res[3] {
		return errAuthorityUnknown
	}
	desc := c.desc(image.Sequence, res[7].(string), len(raw))
	if !goodDesc(desc, x.r.high) {
		return errAuthorityUnknown
	}
	s[4] = desc
	// This records the positive previously installed by the exact reservation;
	// no current live or cold access is granted by recovery.
	for i := 6; i <= 7; i++ {
		if s[i] != nil && unum(s[i].([]any)[7]) < unum(image.Sequence) {
			s[i] = nil
		}
	}
	return nil
}

func (x *rootTxn) reclaimLane(s []any, i int) error {
	if s[i] == nil {
		return nil
	}
	v := s[i].([]any)
	var seq string
	var idx int
	if i == 8 {
		seq, idx = v[0].(string), v[1].(int)
	} else {
		seq, idx = v[1].(string), v[10].(int)
	}
	// A live writer owns the bank lease as well as its temp FD. EWOULDBLOCK
	// is finite backpressure: never await the process under the root lock.
	bank, e := x.fs.TryCatalogLease(fmt.Sprintf("v2/.meta/lease-%02x.lock", idx), false, false)
	if e != nil {
		return e
	}
	defer bank.Close()
	p := stageRel(s[0].(string), s[2].(string), seq)
	l, e := x.fs.TryCatalogLease(p, false, true)
	if errors.Is(e, os.ErrNotExist) {
		// A current reservation can be absent because the positive rename took
		// place before settlement. Never delete/reclassify that outcome as an abort.
		if i == 5 {
			d := v
			rel := positiveRel(s[0].(string), s[1].(string))
			b, inspect := x.fs.ReadFile(rel, MaxCatalogBytes)
			if inspect == nil && chash(b) == d[7] && len(b) == v2len(d[8]) {
				if er := x.completeUnsettledPositive(s, d); er != nil {
					return er
				}
				if er := x.fs.SyncAbsentStage(p); er != nil {
					return er
				}
				s[i] = nil
				return nil
			}
			if inspect != nil && !errors.Is(inspect, os.ErrNotExist) {
				return inspect
			}
			if inspect == nil {
				if s[4] == nil || s[4].([]any)[8] != chash(b) {
					return errAuthorityUnknown
				}
			}
		}
		e = x.fs.SyncAbsentStage(p)
	} else if e == nil {
		defer l.Close()
		e = l.DiscardOwnedStage()
	}
	if e != nil {
		return e
	}
	s[i] = nil
	return nil
}

// A root may have been inactive for the entire configuration transaction. The
// committed per-binding authority, not current server enumeration or absence of
// a file, determines obsolescence. This local observation is a NEW intent:
// identical prev/target hashes name the now verified document, not a made-up CAS.
func (x *rootTxn) observeRetiredOwner(s []any) error {
	if s[4] == nil {
		return nil
	}
	d := s[4].([]any)
	k := d[0].(int)
	if s[6+k] != nil {
		return nil
	}
	c := catalogCapture{Workspace: s[0].(string), ID: s[1].(string), Kind: k, ScopeKey: d[1].(string), ScopeInc: d[2].(string), BindEpoch: d[3].(string), Projection: d[4].(string), LegacyFP: d[5].(string), BindingDigest: d[6].(string), TrustInc: d[10].(string), TrustEpoch: d[11].(string), TrustState: d[12].(int)}
	if x.docLocks.permit(c, false) {
		return nil
	}
	if !x.docLocks.permit(c, true) {
		return errAuthorityUnknown
	}
	t := x.docLocks.byKind[k].t
	if e := x.r.arm(s, k, 0, t.current, t.current); e != nil {
		return e
	}
	claim := s[6+k].([]any)
	claim[13], claim[15] = claim[10], 2
	return x.save() // must succeed before a physical settle
}

// recoverOne always walks 32 physical positions maximum, including holes; it
// never enumerates current servers, runs providers, or recursively scans trees.
// Failed positions do not starve the tail when cursor publication succeeds.
func (j rootJournal) recoverOne(ctx context.Context, deadline time.Time) (recoverySlice, error) {
	return j.recoverFrom(ctx, deadline, nil)
}

type cursorResume struct {
	inc        string
	disk, next int
}

func (j rootJournal) recoverFrom(ctx context.Context, deadline time.Time, resume *cursorResume) (recoverySlice, error) {
	var report recoverySlice
	guards, x, e := j.acquireWork(ctx, -2)
	if e != nil {
		return report, e
	}
	defer guards.close()
	defer x.lock.Close()
	if deadline.IsZero() || time.Until(deadline) > 2*time.Second {
		deadline = time.Now().Add(2 * time.Second)
	}
	x.docLocks = guards
	disk := x.r.cursor[0].(int)
	start := disk
	if resume != nil && resume.inc == x.r.inc && resume.disk == disk {
		start = resume.next
	}
	report.Start, report.DiskStart, report.Incarnation = start, disk, x.r.inc
	var failures []error
	for n := 0; n < safefs.CatalogRecoverySlots; n++ {
		if e = ctx.Err(); e != nil {
			failures = append(failures, e)
			break
		}
		if !time.Now().Before(deadline) {
			failures = append(failures, context.DeadlineExceeded)
			break
		}
		pos := (start + n) % 256
		report.Slots++
		val := x.r.slots[pos]
		if val == nil {
			continue
		}
		s := val.([]any)
		for _, i := range []int{8, 5} {
			if s[i] == nil {
				continue
			}
			report.Entries += 2
			if er := x.reclaimLane(s, i); er != nil {
				// A live owner is normal contention, not a failed cleanup receipt.
				if !errors.Is(er, syscall.EWOULDBLOCK) && !errors.Is(er, syscall.EAGAIN) {
					failures = append(failures, er)
				}
			} else {
				report.Stages++
			}
		}
		if er := x.observeRetiredOwner(s); er != nil {
			failures = append(failures, er)
			continue
		}
		for i := 6; i <= 7; i++ {
			if s[i] == nil {
				continue
			}
			report.Entries++
			cl := s[i].([]any)
			if !guards.permit(claimCapture(s, cl), true) {
				failures = append(failures, errAuthorityUnknown)
				continue
			}
			// Only already committed/elected claims can retire. Uncertainties
			// from config preparation are never converted into deletion.
			if cl[14] != 1 && cl[14] != 2 && cl[14] != 3 {
				continue
			}
			if s[4] == nil {
				failures = append(failures, errAuthorityUnknown)
				continue
			}
			d := s[4].([]any)
			if d[0] != cl[0] || d[1] != cl[1] || d[2] != cl[2] || d[3] != cl[3] || d[4] != cl[4] || d[5] != cl[5] || d[6] != cl[6] || d[12] != cl[21] || d[7] != cl[7] || d[8] != cl[8] || d[9] != cl[9] || d[10] != cl[19] || d[11] != cl[20] {
				failures = append(failures, errAuthorityUnknown)
				continue
			}
			rel := positiveRel(s[0].(string), s[1].(string))
			if er := x.fs.SettleCatalogImage(rel, cl[8].(string), v2len(cl[9])); er != nil {
				cl[14], cl[16] = 3, 1
				failures = append(failures, er)
				continue
			}
			s[i], s[4] = nil, nil
			report.Settled++
		}
		// Returning a physical position does not reuse its slot token.
		if s[4] == nil && s[5] == nil && s[6] == nil && s[7] == nil && s[8] == nil {
			x.r.slots[pos] = nil
		}
	}
	report.Cursor = (start + report.Slots) % 256
	x.r.cursor[0] = report.Cursor
	if report.Entries > safefs.CatalogRecoveryEntries {
		return report, errAuthorityCapacity
	}
	if e = x.save(); e != nil {
		failures = append(failures, e)
	} else {
		report.CursorPersisted = true
	}
	return report, errors.Join(failures...)
}
