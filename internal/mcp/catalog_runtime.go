package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/configfile"
	"github.com/edynasty/LumenCortex/internal/safefs"
)

// CatalogParticipantSet is an opened operating resource, NOT an authorization
// assertion. The shipped Engine's private deployment resolver returns no set:
// no public option/flag/config value or local marker changes that decision.
type CatalogParticipantSet struct {
	j            rootJournal
	dir, ws, wsH string
	trust        *config.CatalogTrustParticipant
	closeOnce    sync.Once
	resume       atomic.Pointer[cursorResume]
}

func outsideWorkspace(ws, path string) bool {
	r, e := filepath.Rel(ws, path)
	return e == nil && (r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)))
}
func OpenCatalogParticipants(ws, dir, global, project, trustDoc string) (*CatalogParticipantSet, error) {
	if dir == "" || !filepath.IsAbs(dir) || !outsideWorkspace(ws, dir) || global == "" || project == "" || trustDoc == "" {
		return nil, errNoDeploymentGate
	}
	// Select before deriving participant identities: the physical parent and
	// exact leaf (including extension) are both part of each authority key.
	global, e := configfile.Select(global)
	if e != nil {
		return nil, e
	}
	project, e = projectDocument(ws, project)
	if e != nil {
		return nil, e
	}
	if e := checkLayerSeparation(global, project); e != nil {
		return nil, e
	}
	trustDoc, e = configfile.Select(trustDoc)
	if e != nil {
		return nil, e
	}
	// Only the configured application directory is a supported alias here;
	// neither authority directories nor workspace/project leaves are followed.
	if gd, er := config.GlobalDir(); er == nil {
		real, er := safefs.CanonicalCatalogDirectory(gd)
		if er != nil {
			return nil, er
		}
		if filepath.Dir(global) == gd && scopeDocumentName(global) {
			global = filepath.Join(real, filepath.Base(global))
		}
		if filepath.Dir(trustDoc) == gd {
			switch filepath.Base(trustDoc) {
			case config.FileName, "lumencortex.yaml", "lumencortex.yml":
				trustDoc = filepath.Join(real, filepath.Base(trustDoc))
			}
		}
	}
	w, e := safefs.PhysicalCatalogDirectory(ws)
	if e != nil {
		return nil, e
	}
	root, e := safefs.Open(dir)
	if e != nil {
		return nil, e
	}
	d := &CatalogParticipantSet{dir: dir, ws: ws, wsH: chash([]byte("lc.catalog.execution-workspace.v2\x00" + w))}
	d.j.fs = root
	d.j.docs = &catalogDocPair{}
	fail := func(e error) (*CatalogParticipantSet, error) { d.Close(); return nil, e }
	d.j.key, e = catalogRootIdentity(dir)
	if e != nil {
		return fail(e)
	}
	for i, doc := range []string{global, project} {
		m, key, e := safefs.CatalogDocumentAddress(doc, "scope")
		if e != nil {
			return fail(e)
		}
		if !outsideWorkspace(ws, m) {
			return fail(errNoDeploymentGate)
		}
		fs, e := safefs.Open(m)
		if e != nil {
			return fail(e)
		}
		d.j.docs[i] = scopeProofSource{fs: fs, key: key, kind: i, doc: doc, executionWorkspace: d.wsH}
	}
	meta, _, e := safefs.CatalogDocumentAddress(trustDoc, "trust")
	if e != nil {
		return fail(e)
	}
	if !outsideWorkspace(ws, meta) {
		return fail(errNoDeploymentGate)
	}
	d.trust, e = config.OpenCatalogTrustParticipant(meta, trustDoc, ws)
	if e != nil {
		return fail(e)
	}
	d.j.docs[0].trust = d.trust
	d.j.docs[0].executionWorkspace = d.wsH
	return d, nil
}
func (d *CatalogParticipantSet) Close() {
	if d == nil {
		return
	}
	d.closeOnce.Do(func() {
		if d.j.docs != nil {
			for _, s := range d.j.docs {
				if s.fs != nil {
					s.fs.Close()
				}
			}
		}
		d.trust.Close()
		if d.j.fs != nil {
			d.j.fs.Close()
		}
	})
}
func (d *CatalogParticipantSet) path(key string, cfg Config) string {
	ws, id, ok := strings.Cut(key, "\x00")
	if !ok || ws != d.ws || id != cfg.ID || !serverIDPattern.MatchString(id) {
		return ""
	}
	return filepath.Join(d.dir, positiveRel(d.wsH, id))
}
func kindOf(scope string) int {
	if scope == ScopeGlobal {
		return 0
	}
	if scope == ScopeProject {
		return 1
	}
	return -1
}
func (g *docLeasePair) capture(ws string, cfg Config, scope string, inst, gen, fence uint64) (catalogCapture, error) {
	var c catalogCapture
	k := kindOf(scope)
	if k < 0 || cfg.Disabled {
		return c, errAuthorityFenced
	}
	ts := g.byKind[k].t
	if ts == nil || g.byKind[1].t == nil {
		return c, errAuthorityUnknown
	}
	row, ok := ts.row(cfg.ID)
	if !ok {
		return c, errAuthorityFenced
	}
	digest, e := fullBindingV2(cfg)
	if e != nil || digest != row.digest {
		return c, errAuthorityFenced
	}
	c = catalogCapture{Workspace: ws, ID: cfg.ID, ScopeKey: ts.key, ScopeInc: ts.inc, BindEpoch: row.epoch, Projection: row.projection, LegacyFP: catalogFingerprint(cfg, scope), BindingDigest: digest, TrustInc: strings.Repeat("0", 32), TrustEpoch: ustr(0), Kind: k, Instance: inst, Generation: gen, LiveFence: fence}
	if _, shadow := g.byKind[1].t.row(cfg.ID); shadow {
		if g.trust == nil || !g.trust.Tracked {
			return c, errAuthorityUnknown
		}
		c.TrustInc, c.TrustEpoch = g.trust.Incarnation, g.trust.Epoch
		c.TrustState = 1
		if g.trust.Granted {
			c.TrustState = 2
		}
	}
	if !g.permit(c, false) {
		return c, errAuthorityFenced
	}
	return c, nil
}
func (d *CatalogParticipantSet) capture(ctx context.Context, key string, cfg Config, scope string, inst, gen, fence uint64) (catalogCapture, error) {
	if d.path(key, cfg) == "" {
		return catalogCapture{}, errAuthorityFenced
	}
	g, x, e := d.j.acquireWork(ctx, -2)
	if e != nil {
		return catalogCapture{}, e
	}
	defer g.close()
	defer x.lock.Close()
	c, e := g.capture(d.wsH, cfg, scope, inst, gen, fence)
	if e != nil {
		return catalogCapture{}, e
	}
	c.observed, e = x.observed(c.Workspace, c.ID)
	return c, e
}
func matchesOwner(d []any, c catalogCapture) bool {
	return d[0] == c.Kind && d[1] == c.ScopeKey && d[2] == c.ScopeInc && d[3] == c.BindEpoch && d[4] == c.Projection && d[5] == c.LegacyFP && d[6] == c.BindingDigest && d[10] == c.TrustInc && d[11] == c.TrustEpoch && d[12] == c.TrustState
}
func (d *CatalogParticipantSet) read(ctx context.Context, key string, cfg Config, scope string) ([]Tool, bool, error) {
	if d.path(key, cfg) == "" {
		return nil, false, nil
	}
	g, x, e := d.j.acquireWork(ctx, -2)
	if e != nil {
		return nil, false, e
	}
	defer g.close()
	defer x.lock.Close()
	c, e := g.capture(d.wsH, cfg, scope, 0, 0, 0)
	if e != nil {
		return nil, false, e
	}
	_, s, e := x.r.slot(c.Workspace, c.ID, false)
	if e != nil && !errors.Is(e, errAuthorityFenced) {
		return nil, false, e
	}
	if e != nil || s == nil || s[4] == nil {
		return nil, false, nil
	}
	desc := s[4].([]any)
	if s[5] != nil || s[6] != nil || s[7] != nil || !matchesOwner(desc, c) {
		return nil, false, nil
	}
	raw, e := x.fs.ReadFile(positiveRel(c.Workspace, c.ID), MaxCatalogBytes)
	if e != nil {
		return nil, false, e
	}
	if len(raw) != v2len(desc[9]) || chash(raw) != desc[8] {
		return nil, false, errAuthorityUnknown
	}
	var im catalogV2Image
	if e = json.Unmarshal(raw, &im); e != nil {
		return nil, false, e
	}
	if im.Version != 21 || im.Root != x.r.key || im.Incarnation != x.r.inc || im.Slot != s[2] || im.Sequence != desc[7] || im.Capture.Workspace != c.Workspace || im.Capture.ID != c.ID || !matchesOwner(desc, im.Capture) || im.Owner != im.Capture.owner(x.r.inc, im.Slot) {
		return nil, false, errAuthorityUnknown
	}
	var ts []Tool
	if e = json.Unmarshal(im.Tools, &ts); e != nil || len(ts) == 0 || len(ts) > MaxTools {
		return nil, false, errAuthorityUnknown
	}
	return ts, true, nil
}
func (d *CatalogParticipantSet) recover(ctx context.Context) (recoverySlice, error) {
	if d == nil {
		return recoverySlice{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ctx = safefs.WithCatalogRetry(ctx)
	var errs []error
	if e := safefs.RetryCatalogContention(ctx, func() error { return d.trust.Reconcile(ctx) }); e != nil {
		errs = append(errs, e)
	}
	for k := 0; k <= 1; k++ {
		if e := d.j.reconcileScopeKind(ctx, k); e != nil {
			errs = append(errs, e)
		}
	}
	prior := d.resume.Load()
	until, _ := ctx.Deadline()
	report, e := d.j.recoverFrom(ctx, until, prior)
	if report.Incarnation != "" {
		if report.CursorPersisted {
			d.resume.CompareAndSwap(prior, nil)
		} else if report.Slots > 0 {
			d.resume.CompareAndSwap(prior, &cursorResume{report.Incarnation, report.DiskStart, report.Cursor})
		}
	}
	return report, errors.Join(append(errs, e)...)
}
func (r *Registry) noteManagedFailure(e error) {
	if e == nil {
		return
	}
	r.catalogAuthMu.Lock()
	r.managedHealthErr = fmt.Sprintf("%s %v", catalogPersistErrPrefix, e)
	r.managedErrSeq++
	r.managedChecked = [4]uint64{}
	r.catalogAuthMu.Unlock()
}
func (r *Registry) enterManaged(d *CatalogParticipantSet) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || d == nil || r.managed.Load() != d {
		return false
	}
	r.managedOps.Add(1)
	return true
}
func (r *Registry) managedTrigger(ctx context.Context) error {
	d := r.managed.Load()
	if d == nil || !r.enterManaged(d) {
		return nil
	}
	defer r.managedOps.Done()
	return r.recoverManaged(ctx, d)
}
func (r *Registry) recoverManaged(ctx context.Context, d *CatalogParticipantSet) error {
	r.catalogAuthMu.Lock()
	version := r.managedErrSeq
	r.catalogAuthMu.Unlock()
	report, e := d.recover(ctx)
	if e != nil {
		r.noteManagedFailure(e)
		return e
	}
	r.catalogAuthMu.Lock()
	if version == r.managedErrSeq && r.managedHealthErr != "" && report.CursorPersisted {
		for i := 0; i < report.Slots; i++ {
			p := (report.Start + i) % 256
			r.managedChecked[p/64] |= 1 << uint(p%64)
		}
		full := ^uint64(0)
		if r.managedChecked == [4]uint64{full, full, full, full} {
			r.managedHealthErr = ""
			r.managedChecked = [4]uint64{}
		}
	}
	r.catalogAuthMu.Unlock()
	return nil
}

// ActivateCatalog is called before exposing a new Registry. The domain is handed
// down only through Core's private owner-deployment boundary, not looked up from
// a command's input or from detected v2 files. A failed validation stays live-only.
func (r *Registry) ActivateCatalog(ctx context.Context, dir string, d *CatalogParticipantSet) error {
	if d == nil {
		r.SetStateDir(dir)
		return nil
	}
	sameGlobal := d.j.docs[0].doc == r.globalConfigPath
	if !sameGlobal {
		p, name, e := safefs.PinCatalogAliasParticipant(d.j.docs[0].doc)
		if e == nil {
			sameGlobal = safefs.SameCatalogParticipant(p, name, r.globalConfigPath)
			p.Close()
		}
	}
	if d.dir != dir || d.ws != r.workspace || !sameGlobal || d.j.docs[1].doc != r.projectConfigPath {
		d.Close()
		r.SetStateDir("")
		r.liveOnly.Store(true)
		return errAuthorityUnknown
	}
	x, e := d.j.open(ctx)
	if e != nil {
		d.Close()
		r.SetStateDir("")
		r.liveOnly.Store(true)
		r.noteManagedFailure(e)
		return e
	}
	x.lock.Close()
	r.stateMu.Lock()
	r.stateDir = dir
	r.stateDirFrozen = true
	r.frozenStateDir.Store(&d.dir)
	r.stateMu.Unlock()
	r.liveOnly.Store(false)
	r.managed.Store(d)
	return r.managedTrigger(ctx)
}

func (r *Registry) DisableManagedCatalog(e error) {
	r.SetStateDir("")
	r.liveOnly.Store(true)
	r.noteManagedFailure(e)
}
