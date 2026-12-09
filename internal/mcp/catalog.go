package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

// catalogFile is the persisted tool list of one server, written when a start discovered it. It lets a
// run offer a server's tools without starting the server, and it is keyed by a fingerprint of the
// server definition so an edited command never reuses the old list.
type catalogFile struct {
	Version     int       `json:"version"`
	ServerID    string    `json:"serverId"`
	Fingerprint string    `json:"fingerprint"`
	RecordedAt  time.Time `json:"recordedAt"`
	Tools       []Tool    `json:"tools"`
}

const (
	catalogVersion            = 1
	maxPositiveWritersPerSlot = 3
)

// errCatalogPersist marks advisory catalog persistence and retirement failures so callers and tests
// can distinguish them cleanly from external-resource cleanup failures (e.g. shell.ErrCleanup).
var errCatalogPersist = errors.New("mcp catalog persistence error")

// persistOutcome classifies the internal semantic result of a catalog persistence transition
// without altering any public API signature.
type persistOutcome int

const (
	persistOutcomeLivePublished persistOutcome = iota
	persistOutcomePending
	persistOutcomeDiskCommitted
	persistOutcomeRetirementCommitted
	persistOutcomeSupersededByNewerCommit
	persistOutcomePersistenceFailed
	persistOutcomeConfigurationInvalidated
)

func (o persistOutcome) String() string {
	switch o {
	case persistOutcomeLivePublished:
		return "LIVE_PUBLISHED"
	case persistOutcomePending:
		return "PERSISTENCE_PENDING"
	case persistOutcomeDiskCommitted:
		return "DISK_COMMITTED"
	case persistOutcomeRetirementCommitted:
		return "RETIREMENT_COMMITTED"
	case persistOutcomeSupersededByNewerCommit:
		return "SUPERSEDED_BY_NEWER_COMMIT"
	case persistOutcomePersistenceFailed:
		return "PERSISTENCE_FAILED"
	case persistOutcomeConfigurationInvalidated:
		return "CONFIGURATION_INVALIDATED"
	default:
		return fmt.Sprintf("UNKNOWN(%d)", int(o))
	}
}

// catalogReadStatus distinguishes a valid managed catalog file, verified absence, and
// corrupt/oversized/unreadable storage state (which must never be treated as absent).
type catalogReadStatus int

const (
	catalogReadOK catalogReadStatus = iota
	catalogReadAbsent
	catalogReadUnreadable
)

// catalogRetirement is a Registry-owned, per-scope cache-retirement obligation born atomically when
// an authoritative empty catalog is published (or when a configuration lifecycle transition cannot
// immediately remove a superseded predecessor cache file). It survives fetch invalidation,
// notification, caller cancellation, Stop, StopWorkspace, and instance replacement, and is
// discharged only by verified removal/absence/non-applicability, a qualifying newer disk commit on
// the same physical path, or a verified configuration-lifecycle forget.
type catalogRetirement struct {
	rev          uint64 // global Registry catalog revision that created or updated this debt
	life         uint64 // configuration lifetime token (0 => predecessor-lifetime transition permit)
	bindSerial   uint64 // effective binding serial at creation
	scope        string // normalized ScopeGlobal or ScopeProject
	serverID     string
	fingerprint  string // expected fingerprint of the obsolete file to retire
	unclassified bool   // true when ambiguous storage prevented trusting non-matching bytes
	lastErr      string
}

// catalogRecord holds Registry-owned per-physical-file persistence authority, guarded exclusively
// by the leaf mutex Registry.catalogAuthMu (zero outgoing lock edges).
type catalogRecord struct {
	path     string
	key      string
	serverID string

	// Disk commit witness for this physical file across all server instances in this Registry.
	commitRev         uint64
	commitLife        uint64
	commitScope       string
	commitInstanceID  uint64
	commitFingerprint string
	commitPresent     bool

	// Monotonic per-scope publish and start-claim watermarks across detached and active server
	// instances sharing this physical file, closing cross-instance overwrite races (OPUS-D5-DESIGN-F2)
	// and pre-connect start-claim races (Sol Schedule F).
	latestPubGlobalRev         uint64
	latestPubProjectRev        uint64
	latestStartGlobalLife      uint64
	latestStartGlobalInstance  uint64
	latestStartProjectLife     uint64
	latestStartProjectInstance uint64

	// Pending retirement obligations keyed by normalized scope (at most 2: global, project).
	retire map[string]*catalogRetirement

	// Bounded active writer & pre-spawn slot accounting; record is reclaimed once all counts and
	// unresolved debt/diagnostics reach zero.
	writers           int
	positiveWriters   int
	startReservations int
	retireOwner       bool
	retireDone        chan struct{}

	// Slot-level persistence diagnostic surviving detach; cleared on verified settlement or
	// superseded by a newer applicable failure for this slot.
	lastPersistErr      string
	lastPersistErrRev   uint64
	lastPersistErrLife  uint64
	lastPersistErrScope string

	// Set when unreadable/ambiguous disk state prevents trusting in-process fallback for this slot.
	unclassifiedFallback bool
}

func normalizeCatalogScope(scope string) string {
	if scope == ScopeGlobal {
		return ScopeGlobal
	}
	return ScopeProject
}

func catalogPathForDir(dir, key, serverID string) string {
	if dir == "" {
		return ""
	}
	workspace := key
	if index := lastIndexByte(key, 0); index >= 0 {
		workspace = key[:index]
	}
	digest := sha256.Sum256([]byte(workspace))
	return filepath.Clean(filepath.Join(dir, hex.EncodeToString(digest[:])[:16], serverID+".json"))
}

// catalogPath is where one server's catalog lives: <stateDir>/<workspace key>/<server id>.json.
// This pure read does not freeze stateDir (safe for read-only inspection and tests).
func (r *Registry) catalogPath(key string, cfg Config) string {
	if r.liveOnly.Load() {
		return ""
	}
	if d := r.managed.Load(); d != nil {
		return d.path(key, cfg)
	}
	r.stateMu.RLock()
	dir := r.stateDir
	r.stateMu.RUnlock()
	return catalogPathForDir(dir, key, cfg.ID)
}

// catalogPathFreeze returns the normalized physical catalog path and freezes stateDir on first
// managed catalog use so a later SetStateDir retarget cannot redirect admitted work or clear debt.
// Lock order: takes only r.stateMu (strictly below r.mu -> s.mu -> r.catalogDiskMu, never inside
// r.catalogAuthMu).
func (r *Registry) catalogPathFreeze(key string, cfg Config) string {
	if r.liveOnly.Load() {
		return ""
	}
	if d := r.managed.Load(); d != nil {
		return d.path(key, cfg)
	}
	r.stateMu.RLock()
	dir := r.stateDir
	frozen := r.stateDirFrozen
	r.stateMu.RUnlock()
	if dir == "" {
		return ""
	}
	if !frozen {
		r.stateMu.Lock()
		dir = r.stateDir
		if dir != "" {
			r.stateDirFrozen = true
			dirCopy := dir
			r.frozenStateDir.Store(&dirCopy)
		}
		r.stateMu.Unlock()
		if dir == "" {
			return ""
		}
	}
	return catalogPathForDir(dir, key, cfg.ID)
}

// catalogPathFast returns the physical catalog path lock-free once stateDir has been frozen,
// falling back to catalogPathFreeze on first managed use. This prevents publish/commit authority
// critical sections from blocking on r.stateMu once the state directory is immutable.
func (r *Registry) catalogPathFast(key string, cfg Config) string {
	if r.liveOnly.Load() {
		return ""
	}
	if d := r.managed.Load(); d != nil {
		return d.path(key, cfg)
	}
	if p := r.frozenStateDir.Load(); p != nil {
		return catalogPathForDir(*p, key, cfg.ID)
	}
	return r.catalogPathFreeze(key, cfg)
}

func lastIndexByte(value string, b byte) int {
	for i := len(value) - 1; i >= 0; i-- {
		if value[i] == b {
			return i
		}
	}
	return -1
}

func (r *Registry) catalogSlotLimit() int {
	if r.maxCatalogSlots > 0 {
		return r.maxCatalogSlots
	}
	return maxTrackedServers
}

// getOrCreateCatalogRecAuthLocked returns the catalogRecord for physical path.
// Caller MUST hold r.catalogAuthMu (leaf).
func (r *Registry) getOrCreateCatalogRecAuthLocked(path, key, serverID string) *catalogRecord {
	if r.catalogRecs == nil {
		r.catalogRecs = make(map[string]*catalogRecord)
	}
	rec := r.catalogRecs[path]
	if rec == nil {
		rec = &catalogRecord{
			path:     path,
			key:      key,
			serverID: serverID,
		}
		r.catalogRecs[path] = rec
	} else {
		if rec.key == "" && key != "" {
			rec.key = key
		}
		if rec.serverID == "" && serverID != "" {
			rec.serverID = serverID
		}
	}
	return rec
}

func isCatalogRecCleanAuthLocked(rec *catalogRecord) bool {
	if rec == nil {
		return true
	}
	return rec.writers == 0 &&
		rec.positiveWriters == 0 &&
		rec.startReservations == 0 &&
		!rec.retireOwner &&
		len(rec.retire) == 0 &&
		!rec.unclassifiedFallback &&
		rec.lastPersistErr == ""
}

// reclaimCatalogRecAuthLocked deletes rec from r.catalogRecs iff no writer, start reservation,
// retirement obligation, or unresolved slot diagnostic remains. Caller holds r.catalogAuthMu (leaf).
func (r *Registry) reclaimCatalogRecAuthLocked(path string) {
	if r.catalogRecs == nil || path == "" {
		return
	}
	rec := r.catalogRecs[path]
	if rec != nil && isCatalogRecCleanAuthLocked(rec) {
		delete(r.catalogRecs, path)
	}
}

// hasStateDir reports whether this registry is configured with a non-empty disk stateDir.
// Takes only r.stateMu.RLock (never inside r.catalogAuthMu).
func (r *Registry) hasStateDir() bool {
	if r == nil {
		return false
	}
	r.stateMu.RLock()
	has := r.stateDir != ""
	r.stateMu.RUnlock()
	return has
}

// catalogRecordSnapshot is a point-in-time read of a physical slot's authority witness taken under
// leaf r.catalogAuthMu so evaluatePersistAuthorityLocked never holds catalogAuthMu across other locks.
type catalogRecordSnapshot struct {
	exists              bool
	commitRev           uint64
	commitLife          uint64
	commitScope         string
	commitInstanceID    uint64
	commitPresent       bool
	latestPubRev        uint64
	latestStartLife     uint64
	latestStartInstance uint64
	hasScopeRetire      bool
	scopeRetireRev      uint64
	scopeRetireLife     uint64
}

func (r *Registry) readCatalogRecordSnapshot(path, scope string) catalogRecordSnapshot {
	if r == nil || path == "" {
		return catalogRecordSnapshot{}
	}
	normScope := normalizeCatalogScope(scope)
	r.catalogAuthMu.Lock()
	defer r.catalogAuthMu.Unlock()
	rec := r.catalogRecs[path]
	if rec == nil {
		return catalogRecordSnapshot{}
	}
	snap := catalogRecordSnapshot{
		exists:           true,
		commitRev:        rec.commitRev,
		commitLife:       rec.commitLife,
		commitScope:      rec.commitScope,
		commitInstanceID: rec.commitInstanceID,
		commitPresent:    rec.commitPresent,
	}
	if normScope == ScopeGlobal {
		snap.latestPubRev = rec.latestPubGlobalRev
		snap.latestStartLife = rec.latestStartGlobalLife
		snap.latestStartInstance = rec.latestStartGlobalInstance
	} else {
		snap.latestPubRev = rec.latestPubProjectRev
		snap.latestStartLife = rec.latestStartProjectLife
		snap.latestStartInstance = rec.latestStartProjectInstance
	}
	if ret := rec.retire[normScope]; ret != nil && rec.commitRev < ret.rev {
		snap.hasScopeRetire = true
		snap.scopeRetireRev = ret.rev
		snap.scopeRetireLife = ret.life
	}
	return snap
}

// reserveCatalogSlot reserves a bounded disk authority slot for (key, cfg) before spawning a
// transport and records the start-claim instance watermark for (scope, life). Memory-only
// registries (stateDir == "") require no disk slot. Already admitted paths always reuse their
// existing slot so pending debt can settle and free capacity.
func (r *Registry) reserveCatalogSlot(key string, cfg Config, scope string, life, instanceID uint64) (string, error) {
	if r == nil {
		return "", nil
	}
	path := r.catalogPathFreeze(key, cfg)
	if path == "" {
		return "", nil
	}
	normScope := normalizeCatalogScope(scope)
	r.catalogAuthMu.Lock()
	defer r.catalogAuthMu.Unlock()
	if r.catalogRecs == nil {
		r.catalogRecs = make(map[string]*catalogRecord)
	}
	rec := r.catalogRecs[path]
	if rec == nil {
		limit := r.catalogSlotLimit()
		if len(r.catalogRecs) >= limit {
			return "", fmt.Errorf("%w: %s disk catalog authority slot limit (%d) reached", errCatalogPersist, catalogPersistErrPrefix, limit)
		}
		rec = &catalogRecord{
			path:     path,
			key:      key,
			serverID: cfg.ID,
		}
		r.catalogRecs[path] = rec
	} else {
		if rec.key == "" {
			rec.key = key
		}
		if rec.serverID == "" {
			rec.serverID = cfg.ID
		}
	}
	rec.startReservations++
	if instanceID != 0 && life != 0 {
		if normScope == ScopeGlobal {
			if rec.latestStartGlobalLife != life || instanceID > rec.latestStartGlobalInstance {
				rec.latestStartGlobalLife = life
				rec.latestStartGlobalInstance = instanceID
			}
		} else {
			if rec.latestStartProjectLife != life || instanceID > rec.latestStartProjectInstance {
				rec.latestStartProjectLife = life
				rec.latestStartProjectInstance = instanceID
			}
		}
	}
	return path, nil
}

// releaseCatalogStartReservation releases one pre-spawn slot reservation and reclaims the record
// if no writers, retirements, or unresolved diagnostics remain.
func (r *Registry) releaseCatalogStartReservation(path string) {
	if r == nil || path == "" {
		return
	}
	r.catalogAuthMu.Lock()
	if rec := r.catalogRecs[path]; rec != nil {
		if rec.startReservations > 0 {
			rec.startReservations--
		}
		r.reclaimCatalogRecAuthLocked(path)
	}
	r.catalogAuthMu.Unlock()
}

// admitPersistWriter enforces the bounded 4-slot per-path storage budget (at most 3 concurrent
// positive writers plus 1 reserved retirement owner). Acquires only leaf r.catalogAuthMu.
func (r *Registry) admitPersistWriter(path, key, serverID string, isEmpty bool) (admitted bool, waitCh <-chan struct{}) {
	if r == nil || path == "" {
		return true, nil
	}
	r.catalogAuthMu.Lock()
	defer r.catalogAuthMu.Unlock()
	rec := r.getOrCreateCatalogRecAuthLocked(path, key, serverID)
	if isEmpty {
		if !rec.retireOwner {
			rec.retireOwner = true
			rec.retireDone = make(chan struct{})
			rec.writers++
			return true, nil
		}
		return false, rec.retireDone
	}
	if rec.positiveWriters < maxPositiveWritersPerSlot {
		rec.positiveWriters++
		rec.writers++
		return true, nil
	}
	return false, nil
}

// releasePersistWriter releases one admitted storage slot and reclaims the catalogRecord once all
// active writers, start reservations, retirements, and unresolved diagnostics reach zero.
// Acquires only leaf r.catalogAuthMu.
func (r *Registry) releasePersistWriter(path string, isEmpty bool) {
	if r == nil || path == "" {
		return
	}
	r.catalogAuthMu.Lock()
	if rec := r.catalogRecs[path]; rec != nil {
		if rec.writers > 0 {
			rec.writers--
		}
		if isEmpty {
			rec.retireOwner = false
			if rec.retireDone != nil {
				close(rec.retireDone)
				rec.retireDone = nil
			}
		} else if rec.positiveWriters > 0 {
			rec.positiveWriters--
		}
		r.reclaimCatalogRecAuthLocked(path)
	}
	r.catalogAuthMu.Unlock()
}

// recordCatalogPublish atomically advances path's per-scope published revision watermark and, when
// empty is true, creates or coalesces an independent Registry-owned retirement obligation in the
// same leaf r.catalogAuthMu critical section. Non-empty publishes NEVER delete pending retirements;
// only an actual disk commit (recordDiskCommit) or checked retirement discharges debt.
func (r *Registry) recordCatalogPublish(path, key, serverID, scope, fingerprint string, rev, life, bindSerial uint64, empty bool) {
	if r == nil || path == "" {
		return
	}
	normScope := normalizeCatalogScope(scope)
	r.catalogAuthMu.Lock()
	rec := r.getOrCreateCatalogRecAuthLocked(path, key, serverID)
	if normScope == ScopeGlobal {
		if rev > rec.latestPubGlobalRev {
			rec.latestPubGlobalRev = rev
		}
	} else {
		if rev > rec.latestPubProjectRev {
			rec.latestPubProjectRev = rev
		}
	}
	if empty && rec.commitRev < rev {
		if rec.retire == nil {
			rec.retire = make(map[string]*catalogRetirement)
		}
		existing := rec.retire[normScope]
		if existing == nil || existing.life != life || existing.rev < rev {
			unclassified := existing != nil && existing.unclassified
			keepFP := fingerprint
			if existing != nil && existing.life == life && existing.lastErr != "" && existing.fingerprint != "" && existing.fingerprint != fingerprint {
				keepFP = existing.fingerprint
				unclassified = true
			}
			rec.retire[normScope] = &catalogRetirement{
				rev:          rev,
				life:         life,
				bindSerial:   bindSerial,
				scope:        normScope,
				serverID:     serverID,
				fingerprint:  keepFP,
				unclassified: unclassified,
			}
		} else if existing.rev == rev && existing.bindSerial != bindSerial {
			existing.bindSerial = bindSerial
		}
	}
	r.catalogAuthMu.Unlock()
}

// recordDiskCommit records a verified atomic Rename commit on physical path, advancing commitRev
// monotonically and discharging any pending retirements superseded by rev.
// Acquires only leaf r.catalogAuthMu.
func (r *Registry) recordDiskCommit(path, key, serverID, scope, fingerprint string, rev, life, instanceID uint64) {
	r.recordCatalogCommit(path, key, serverID, scope, fingerprint, rev, life, instanceID, true)
}
func (r *Registry) recordCatalogCommit(path, key, serverID, scope, fingerprint string, rev, life, instanceID uint64, present bool) {
	if r == nil || path == "" {
		return
	}
	normScope := normalizeCatalogScope(scope)
	r.catalogAuthMu.Lock()
	rec := r.getOrCreateCatalogRecAuthLocked(path, key, serverID)
	if rev > rec.commitRev {
		rec.commitRev = rev
		rec.commitLife = life
		rec.commitScope = normScope
		rec.commitInstanceID = instanceID
		rec.commitFingerprint = fingerprint
		rec.commitPresent = present
	}
	for sc, ret := range rec.retire {
		if ret != nil && rec.commitRev >= ret.rev {
			delete(rec.retire, sc)
		}
	}
	if len(rec.retire) == 0 {
		rec.unclassifiedFallback = false
	}
	if rec.lastPersistErrRev <= rev && (rec.lastPersistErrScope == "" || rec.lastPersistErrScope == normScope) {
		rec.lastPersistErr = ""
		rec.lastPersistErrRev = 0
	}
	r.catalogAuthMu.Unlock()
}

// hasPendingRetirementForScope reports whether path currently holds an unsettled retirement
// obligation for scope under life (or a predecessor-lifetime transition debt).
func (r *Registry) hasPendingRetirementForScope(path, scope string, life uint64) bool {
	if r == nil || path == "" {
		return false
	}
	normScope := normalizeCatalogScope(scope)
	r.catalogAuthMu.Lock()
	defer r.catalogAuthMu.Unlock()
	rec := r.catalogRecs[path]
	if rec == nil || len(rec.retire) == 0 {
		return false
	}
	ret := rec.retire[normScope]
	if ret == nil {
		return false
	}
	if rec.commitRev >= ret.rev {
		return false
	}
	return ret.life == life || ret.life == 0
}

// isCatalogFallbackSuppressed implements U4: while a retirement obligation or unclassified storage
// error remains pending for path/scope, in-process discovery must not expose the retired catalog
// through disk fallback, even when the originating server is detached.
// Acquires only leaf r.catalogAuthMu.
func (r *Registry) isCatalogFallbackSuppressed(path, scope string) bool {
	if r == nil || path == "" {
		return false
	}
	normScope := normalizeCatalogScope(scope)
	r.catalogAuthMu.Lock()
	defer r.catalogAuthMu.Unlock()
	if r.unverifiedScopeFallback != nil && r.unverifiedScopeFallback[normScope] {
		return true
	}
	rec := r.catalogRecs[path]
	if rec == nil {
		return false
	}
	if rec.unclassifiedFallback {
		return true
	}
	if ret := rec.retire[normScope]; ret != nil && rec.commitRev < ret.rev {
		return true
	}
	return false
}

// isCatalogMemorySuppressed reports whether an older stopped server's in-memory catalog at memRev
// is superseded by a pending or committed retirement cut on the same physical slot.
// Acquires only leaf r.catalogAuthMu.
func (r *Registry) isCatalogMemorySuppressed(path, scope string, memRev uint64) bool {
	if r != nil && (r.liveOnly.Load() || r.managed.Load() != nil) {
		return true
	}
	if r == nil || path == "" {
		return false
	}
	normScope := normalizeCatalogScope(scope)
	r.catalogAuthMu.Lock()
	defer r.catalogAuthMu.Unlock()
	rec := r.catalogRecs[path]
	if rec == nil {
		return false
	}
	if rec.unclassifiedFallback {
		return true
	}
	if ret := rec.retire[normScope]; ret != nil && ret.rev >= memRev {
		return true
	}
	if !rec.commitPresent && rec.commitScope == normScope && rec.commitRev > memRev {
		return true
	}
	return false
}

// catalogSlotDiagnostic returns any unresolved slot-level catalog persistence diagnostic applicable
// to (path, scope, curLife) so States/Status continue reporting persistence health even after detach.
// Acquires only leaf r.catalogAuthMu.
func (r *Registry) catalogSlotDiagnostic(path, scope string, curLife uint64) string {
	if r == nil || path == "" {
		return ""
	}
	normScope := normalizeCatalogScope(scope)
	r.catalogAuthMu.Lock()
	defer r.catalogAuthMu.Unlock()
	rec := r.catalogRecs[path]
	if rec == nil {
		return ""
	}
	if rec.lastPersistErr != "" &&
		(rec.lastPersistErrScope == "" || rec.lastPersistErrScope == normScope) &&
		(rec.lastPersistErrLife == 0 || rec.lastPersistErrLife == curLife) {
		return rec.lastPersistErr
	}
	if ret := rec.retire[normScope]; ret != nil && ret.lastErr != "" && (ret.life == 0 || ret.life == curLife) {
		return ret.lastErr
	}
	return ""
}

// catalogHealthDiagnostic returns the Registry's bounded terminal/root catalog health diagnostic.
func (r *Registry) catalogHealthDiagnostic() string {
	if r == nil {
		return ""
	}
	r.catalogAuthMu.Lock()
	defer r.catalogAuthMu.Unlock()
	if r.managedHealthErr != "" {
		return r.managedHealthErr
	}
	return r.catalogHealthErr
}

// recordSlotPersistError records a persistence failure diagnostic on path's catalogRecord if rev is
// at least as new as the slot's last recorded diagnostic. Acquires only leaf r.catalogAuthMu.
func (r *Registry) recordSlotPersistError(path, key, serverID, scope string, life, rev uint64, err error) {
	if r == nil || path == "" || err == nil {
		return
	}
	normScope := normalizeCatalogScope(scope)
	msg := err.Error()
	if !strings.HasPrefix(msg, catalogPersistErrPrefix) {
		msg = fmt.Sprintf("%s %v", catalogPersistErrPrefix, err)
	}
	r.catalogAuthMu.Lock()
	rec := r.getOrCreateCatalogRecAuthLocked(path, key, serverID)
	if rev >= rec.lastPersistErrRev || rec.lastPersistErrLife != life {
		rec.lastPersistErr = msg
		rec.lastPersistErrRev = rev
		rec.lastPersistErrLife = life
		rec.lastPersistErrScope = normScope
	}
	r.catalogAuthMu.Unlock()
}

// loadCatalog reads the catalog a previous start recorded, when its fingerprint still matches the
// definition in scope and no pending retirement or unclassified slot error suppresses fallback (U4).
// Serialized with catalogDiskMu so readers never observe half-committed, half-rerecorded, or
// concurrently forgotten state.
func (r *Registry) loadCatalog(key string, cfg Config, scope string) ([]Tool, bool) {
	if r.liveOnly.Load() {
		return nil, false
	}
	if d := r.managed.Load(); d != nil {
		if !r.enterManaged(d) {
			return nil, false
		}
		defer r.managedOps.Done()
		tools, ok, e := d.read(context.Background(), key, cfg, scope)
		r.noteManagedFailure(e)
		return tools, ok
	}
	r.catalogDiskMu.Lock()
	defer r.catalogDiskMu.Unlock()
	path := r.catalogPathFreeze(key, cfg)
	if path == "" {
		return nil, false
	}
	if r.isCatalogFallbackSuppressed(path, scope) {
		return nil, false
	}
	file, status, _ := readCatalogFileChecked(path)
	if status != catalogReadOK || file.ServerID != cfg.ID || file.Fingerprint != catalogFingerprint(cfg, scope) {
		return nil, false
	}
	return file.Tools, len(file.Tools) > 0
}

// stagedCatalogFile holds a private, fully written temporary catalog file ready for atomic Rename
// inside the persistence commit boundary (or marks an empty-catalog deletion for checked Remove).
type stagedCatalogFile struct {
	path        string
	tmpPath     string
	fingerprint string
	projRev     uint64
	empty       bool
}

func (st *stagedCatalogFile) cleanup() {
	if st != nil && st.tmpPath != "" {
		_ = os.Remove(st.tmpPath)
		st.tmpPath = ""
	}
}

// stageCatalog prepares a private temp file (or empty deletion intent with zero temp file)
// completely outside r.mu, s.mu, r.catalogDiskMu, and r.catalogAuthMu so slow encoding/disk I/O
// never blocks authority transitions while keeping final publication strictly serialized inside the
// atomic commit boundary.
func (r *Registry) stageCatalog(key string, cfg Config, scope string, tools []Tool) (*stagedCatalogFile, error) {
	fp := catalogFingerprint(cfg, scope)
	path := r.catalogPathFreeze(key, cfg)
	if path == "" {
		return &stagedCatalogFile{fingerprint: fp, empty: len(tools) == 0}, nil
	}
	if len(tools) == 0 {
		return &stagedCatalogFile{
			path:        path,
			fingerprint: fp,
			empty:       true,
		}, nil
	}
	tmp, err := stageCatalogFile(path, catalogFile{
		Version:     catalogVersion,
		ServerID:    cfg.ID,
		Fingerprint: fp,
		RecordedAt:  time.Now().UTC(),
		Tools:       tools,
	})
	if err != nil {
		return nil, err
	}
	return &stagedCatalogFile{
		path:        path,
		tmpPath:     tmp,
		fingerprint: fp,
	}, nil
}

// commitStagedCatalogLocked executes the final atomic Rename for a non-empty staged catalog file
// (or checked removal for an empty staged descriptor). Caller holds r.catalogDiskMu.
func (r *Registry) commitStagedCatalogLocked(st *stagedCatalogFile) error {
	if st == nil || st.path == "" {
		return nil
	}
	if st.empty {
		if err := os.Remove(st.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.Rename(st.tmpPath, st.path); err != nil {
		st.cleanup()
		return err
	}
	st.tmpPath = ""
	return nil
}

// removeCatalogCheckedLocked verifies path with a size-bounded regular-file read before removing:
//   - verified absence -> (true, nil)
//   - corrupt, oversized, non-regular, or unreadable file -> (false, err) (never treated as absent!)
//   - valid file matching (serverID, any of fingerprints) -> os.Remove, propagating OS error
//   - valid file belonging to another serverID/fingerprint -> (true, nil) iff !unclassified,
//     preserving another scope's cache on the same physical path; else (false, err).
//
// Caller holds r.catalogDiskMu.
func (r *Registry) removeCatalogCheckedLocked(path, serverID string, fingerprints []string, unclassified bool) (bool, error) {
	if path == "" {
		return true, nil
	}
	file, status, readErr := readCatalogFileChecked(path)
	switch status {
	case catalogReadAbsent:
		return true, nil
	case catalogReadUnreadable:
		return false, readErr
	case catalogReadOK:
		matched := file.ServerID == serverID && slices.Contains(fingerprints, file.Fingerprint)
		if matched {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return false, err
			}
			return true, nil
		}
		if unclassified {
			return false, fmt.Errorf("catalog file at %s does not match unclassified retirement target for %s", filepath.Base(path), serverID)
		}
		// Valid catalog file belonging to another scope/fingerprint on the same physical path:
		// non-applicable for this scoped retirement; never delete the other scope's cache.
		return true, nil
	default:
		return false, fmt.Errorf("unexpected catalog read status %d", status)
	}
}

// settlePendingRetirementsLocked executes any authorized pending retirement obligations on physical
// path. Caller holds r.mu and r.catalogDiskMu (and optionally s.mu between them). Takes
// r.catalogAuthMu only as a strict leaf (never across I/O or r.mu reads).
func (r *Registry) settlePendingRetirementsLocked(path string) error {
	if r == nil || path == "" || r.managed.Load() != nil || r.liveOnly.Load() {
		return nil
	}
	type pendingItem struct {
		ret          catalogRetirement
		unclassified bool
	}
	r.catalogAuthMu.Lock()
	rec := r.catalogRecs[path]
	if rec == nil || len(rec.retire) == 0 {
		r.catalogAuthMu.Unlock()
		return nil
	}
	commitRev := rec.commitRev
	slotUnclassified := rec.unclassifiedFallback
	items := make([]pendingItem, 0, len(rec.retire))
	for _, sc := range []string{ScopeGlobal, ScopeProject} {
		if ret := rec.retire[sc]; ret != nil {
			items = append(items, pendingItem{ret: *ret, unclassified: ret.unclassified || slotUnclassified})
		}
	}
	r.catalogAuthMu.Unlock()

	var errs []error
	for _, item := range items {
		ret := item.ret
		if commitRev >= ret.rev {
			// Already superseded by a newer committed revision on this path; discharge cleanly.
			r.catalogAuthMu.Lock()
			if cur := r.catalogRecs[path]; cur != nil && cur.commitRev >= ret.rev {
				if existing := cur.retire[ret.scope]; existing != nil && existing.rev <= ret.rev {
					delete(cur.retire, ret.scope)
					if len(cur.retire) == 0 {
						cur.unclassifiedFallback = false
					}
					if cur.lastPersistErrRev <= ret.rev && (cur.lastPersistErrScope == "" || cur.lastPersistErrScope == ret.scope) {
						cur.lastPersistErr = ""
						cur.lastPersistErrRev = 0
					}
					r.reclaimCatalogRecAuthLocked(path)
				}
			}
			r.catalogAuthMu.Unlock()
			continue
		}

		// Verify retirement authorization under r.mu:
		// - Active lifetime retirement (ret.life != 0): current cfgLife[(scope, id)].life MUST match ret.life.
		// - Predecessor-lifetime transition retirement (ret.life == 0): authorized to clean only its
		//   exact recorded predecessor fingerprint (unless already superseded by commitRev >= ret.rev).
		fps := make([]string, 0, 2)
		if ret.fingerprint != "" {
			fps = append(fps, ret.fingerprint)
		}
		if ret.life != 0 {
			_, curEntry, ok := r.configEntryLocked(ret.scope, ret.serverID)
			if !ok || curEntry.life != ret.life {
				// Lifetime ended; this old retirement cannot act under an ended lifetime.
				continue
			}
			if curEntry.fingerprint != "" && !slices.Contains(fps, curEntry.fingerprint) {
				fps = append(fps, curEntry.fingerprint)
			}
		}

		satisfied, rmErr := r.removeCatalogCheckedLocked(path, ret.serverID, fps, item.unclassified)
		r.catalogAuthMu.Lock()
		cur := r.catalogRecs[path]
		if cur != nil {
			if rmErr == nil && satisfied {
				if ret.rev > cur.commitRev {
					cur.commitRev = ret.rev
					cur.commitLife = ret.life
					cur.commitScope = ret.scope
					cur.commitInstanceID = 0
					cur.commitPresent = false
					cur.commitFingerprint = ""
					commitRev = cur.commitRev
				}
				if existing := cur.retire[ret.scope]; existing != nil && existing.rev <= ret.rev {
					delete(cur.retire, ret.scope)
				}
				if len(cur.retire) == 0 {
					cur.unclassifiedFallback = false
				}
				if cur.lastPersistErrRev <= ret.rev && (cur.lastPersistErrScope == "" || cur.lastPersistErrScope == ret.scope) {
					cur.lastPersistErr = ""
					cur.lastPersistErrRev = 0
				}
				r.reclaimCatalogRecAuthLocked(path)
			} else if rmErr != nil {
				msg := fmt.Sprintf("%s %v", catalogPersistErrPrefix, rmErr)
				if existing := cur.retire[ret.scope]; existing != nil && existing.rev <= ret.rev {
					existing.lastErr = msg
				}
				if ret.rev >= cur.lastPersistErrRev {
					cur.lastPersistErr = msg
					cur.lastPersistErrRev = ret.rev
					cur.lastPersistErrLife = ret.life
					cur.lastPersistErrScope = ret.scope
				}
				errs = append(errs, fmt.Errorf("%w: %s %w", errCatalogPersist, catalogPersistErrPrefix, rmErr))
			}
		}
		r.catalogAuthMu.Unlock()
	}
	return errors.Join(errs...)
}

// retryPendingRetirementsForPaths performs ONE bounded retirement retry pass for paths outside
// authority locks (used as a deliberate trigger after Stop, StopWorkspace, stopIdle, and dropClient).
// Never pollutes HP2 external-resource release failures.
func (r *Registry) retryPendingRetirementsForPaths(paths []string) {
	if r != nil && r.managed.Load() != nil {
		return
	}
	if r == nil || r.liveOnly.Load() || len(paths) == 0 {
		return
	}
	seen := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		if path == "" {
			continue
		}
		if _, dup := seen[path]; dup {
			continue
		}
		seen[path] = struct{}{}
		r.catalogAuthMu.Lock()
		rec := r.catalogRecs[path]
		hasDebt := rec != nil && len(rec.retire) > 0 && !rec.retireOwner
		r.catalogAuthMu.Unlock()
		if !hasDebt {
			continue
		}
		r.mu.Lock()
		r.catalogDiskMu.Lock()
		_ = r.settlePendingRetirementsLocked(path)
		r.catalogDiskMu.Unlock()
		r.mu.Unlock()
	}
}

// settlePendingRetirementsAtClose performs ONE terminal pass over all unresolved retirement
// obligations during Registry.Close after every active writer has been joined. Any remaining
// filesystem failure is recorded in catalogHealthErr and returned as an explicit errCatalogPersist
// error (kept distinct from HP2 external-resource cleanup failures).
func (r *Registry) settlePendingRetirementsAtClose() error {
	if r != nil && (r.managed.Load() != nil || r.liveOnly.Load()) {
		return nil
	}
	if r == nil {
		return nil
	}
	r.catalogAuthMu.Lock()
	paths := make([]string, 0, len(r.catalogRecs))
	for path, rec := range r.catalogRecs {
		if rec != nil && len(rec.retire) > 0 {
			paths = append(paths, path)
		}
	}
	r.catalogAuthMu.Unlock()
	sort.Strings(paths)

	var errs []error
	for _, path := range paths {
		r.mu.Lock()
		r.catalogDiskMu.Lock()
		if err := r.settlePendingRetirementsLocked(path); err != nil {
			errs = append(errs, err)
		}
		r.catalogDiskMu.Unlock()
		r.mu.Unlock()
	}
	err := errors.Join(errs...)
	if err != nil {
		r.catalogAuthMu.Lock()
		r.catalogHealthErr = err.Error()
		r.catalogAuthMu.Unlock()
	}
	return err
}

// saveCatalog persists a tool list (or removes any stale persisted catalog when tools is empty)
// and returns any filesystem or encoding error. Retained for test fixtures and package helpers.
func (r *Registry) saveCatalog(key string, cfg Config, scope string, tools []Tool) error {
	staged, err := r.stageCatalog(key, cfg, scope, tools)
	if err != nil {
		return err
	}
	defer staged.cleanup()
	r.catalogDiskMu.Lock()
	defer r.catalogDiskMu.Unlock()
	return r.commitStagedCatalogLocked(staged)
}

// catalogPathsForServerLocked returns the sorted union of on-disk recorded catalog paths for id and
// any in-memory catalogRecs paths owned by id. Caller holds r.mu and r.catalogDiskMu.
func (r *Registry) catalogPathsForServerLocked(id string) []string {
	set := make(map[string]struct{})
	for _, p := range r.recordedCatalogPaths(id) {
		set[filepath.Clean(p)] = struct{}{}
	}
	r.catalogAuthMu.Lock()
	for p, rec := range r.catalogRecs {
		if rec != nil && rec.serverID == id {
			set[p] = struct{}{}
		}
	}
	r.catalogAuthMu.Unlock()
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// rerecordCatalogs moves the catalogs recorded for before, in every workspace, to after's fingerprint
// when the host's edit through the registry changed only what the fingerprint covers beyond the spawn
// (a project entry's exposure). Retired caches are NEVER re-recorded: if a retirement obligation is
// pending for this scope on a path, rerecordCatalogs attempts checked retirement instead.
// When lifeChanged is true (e.g. Include/Session/Disabled changed), any failed retirement converts
// to a predecessor-lifetime transition permit (life=0) so it is never stranded under an ended life.
// Caller holds r.mu.
func (r *Registry) rerecordCatalogs(before, after Config, scope string, prevLife uint64, lifeChanged bool) error {
	if r.managed.Load() != nil || r.liveOnly.Load() {
		return nil
	}
	normScope := normalizeCatalogScope(scope)
	from, to := catalogFingerprint(before, normScope), catalogFingerprint(after, normScope)
	if from == to || catalogFingerprint(before, ScopeGlobal) != catalogFingerprint(after, ScopeGlobal) {
		return nil
	}
	r.catalogDiskMu.Lock()
	defer r.catalogDiskMu.Unlock()

	paths := r.catalogPathsForServerLocked(after.ID)
	var errs []error
	for _, path := range paths {
		// Check whether this slot has an unsettled retirement for normScope; never relabel retired bytes!
		r.catalogAuthMu.Lock()
		rec := r.catalogRecs[path]
		var pendingRet *catalogRetirement
		slotUnclassified := false
		if rec != nil {
			slotUnclassified = rec.unclassifiedFallback
			if ret := rec.retire[normScope]; ret != nil && rec.commitRev < ret.rev {
				cp := *ret
				pendingRet = &cp
			}
		}
		r.catalogAuthMu.Unlock()

		if pendingRet != nil {
			fps := []string{from}
			if pendingRet.fingerprint != "" && !slices.Contains(fps, pendingRet.fingerprint) {
				fps = append(fps, pendingRet.fingerprint)
			}
			satisfied, rmErr := r.removeCatalogCheckedLocked(path, after.ID, fps, pendingRet.unclassified || slotUnclassified)
			r.catalogAuthMu.Lock()
			cur := r.catalogRecs[path]
			if cur != nil {
				if rmErr == nil && satisfied {
					if pendingRet.rev > cur.commitRev {
						cur.commitRev = pendingRet.rev
						cur.commitLife = pendingRet.life
						cur.commitScope = normScope
						cur.commitInstanceID = 0
						cur.commitPresent = false
						cur.commitFingerprint = ""
					}
					if existing := cur.retire[normScope]; existing != nil && existing.rev <= pendingRet.rev {
						delete(cur.retire, normScope)
					}
					if len(cur.retire) == 0 {
						cur.unclassifiedFallback = false
					}
					if cur.lastPersistErrRev <= pendingRet.rev && (cur.lastPersistErrScope == "" || cur.lastPersistErrScope == normScope) {
						cur.lastPersistErr = ""
						cur.lastPersistErrRev = 0
					}
					r.reclaimCatalogRecAuthLocked(path)
				} else if rmErr != nil {
					msg := fmt.Sprintf("%s %v", catalogPersistErrPrefix, rmErr)
					if existing := cur.retire[normScope]; existing != nil {
						existing.unclassified = true
						existing.lastErr = msg
						if lifeChanged && existing.life == prevLife {
							existing.life = 0
						}
					}
					cur.unclassifiedFallback = true
					cur.lastPersistErr = msg
					cur.lastPersistErrRev = pendingRet.rev
					if lifeChanged && pendingRet.life == prevLife {
						cur.lastPersistErrLife = 0
					} else {
						cur.lastPersistErrLife = pendingRet.life
					}
					cur.lastPersistErrScope = normScope
					r.catalogHealthErr = msg
					errs = append(errs, fmt.Errorf("%w: %s %w", errCatalogPersist, catalogPersistErrPrefix, rmErr))
				}
			}
			r.catalogAuthMu.Unlock()
			continue
		}

		file, status, readErr := readCatalogFileChecked(path)
		switch status {
		case catalogReadAbsent:
			continue
		case catalogReadUnreadable:
			msg := fmt.Sprintf("%s %v", catalogPersistErrPrefix, readErr)
			r.catalogAuthMu.Lock()
			if r.unverifiedScopeFallback == nil {
				r.unverifiedScopeFallback = make(map[string]bool)
			}
			r.unverifiedScopeFallback[normScope] = true
			cur := r.getOrCreateCatalogRecAuthLocked(path, "", after.ID)
			cur.unclassifiedFallback = true
			cur.lastPersistErr = msg
			cur.lastPersistErrScope = normScope
			r.catalogHealthErr = msg
			r.catalogAuthMu.Unlock()
			errs = append(errs, fmt.Errorf("%w: %s %w", errCatalogPersist, catalogPersistErrPrefix, readErr))
			continue
		case catalogReadOK:
			if file.ServerID != after.ID || file.Fingerprint != from {
				continue
			}
			file.Fingerprint = to
			if werr := writeCatalogFile(path, file); werr != nil {
				msg := fmt.Sprintf("%s %v", catalogPersistErrPrefix, werr)
				r.catalogAuthMu.Lock()
				cur := r.getOrCreateCatalogRecAuthLocked(path, "", after.ID)
				cur.lastPersistErr = msg
				cur.lastPersistErrScope = normScope
				r.catalogHealthErr = msg
				r.catalogAuthMu.Unlock()
				errs = append(errs, fmt.Errorf("%w: %s %w", errCatalogPersist, catalogPersistErrPrefix, werr))
				continue
			}
			r.catalogAuthMu.Lock()
			if cur := r.catalogRecs[path]; cur != nil && cur.commitScope == normScope && cur.commitFingerprint == from {
				cur.commitFingerprint = to
			}
			r.catalogAuthMu.Unlock()
		}
	}
	return errors.Join(errs...)
}

// settleEndedLifeRetirementsLocked handles the rare case where a spawn-level limit edit rotated
// life (!sameSpawnConfig) without changing catalogFingerprint: any healthy non-empty cache stays
// intact, while any pending retirement bound to endedLife is attempted and, on I/O failure,
// converted to a predecessor-lifetime transition permit (life=0) so it is never stranded.
// Caller holds r.mu.
func (r *Registry) settleEndedLifeRetirementsLocked(cfg Config, scope string, endedLife uint64) error {
	if r.managed.Load() != nil || r.liveOnly.Load() {
		return nil
	}
	normScope := normalizeCatalogScope(scope)
	want := catalogFingerprint(cfg, normScope)
	r.catalogDiskMu.Lock()
	defer r.catalogDiskMu.Unlock()

	paths := r.catalogPathsForServerLocked(cfg.ID)
	var errs []error
	for _, path := range paths {
		r.catalogAuthMu.Lock()
		rec := r.catalogRecs[path]
		var pendingRet *catalogRetirement
		slotUnclassified := false
		if rec != nil {
			slotUnclassified = rec.unclassifiedFallback
			if ret := rec.retire[normScope]; ret != nil && rec.commitRev < ret.rev && (ret.life == endedLife || ret.life == 0) {
				cp := *ret
				pendingRet = &cp
			}
		}
		r.catalogAuthMu.Unlock()
		if pendingRet == nil {
			continue
		}
		fps := []string{want}
		if pendingRet.fingerprint != "" && !slices.Contains(fps, pendingRet.fingerprint) {
			fps = append(fps, pendingRet.fingerprint)
		}
		satisfied, rmErr := r.removeCatalogCheckedLocked(path, cfg.ID, fps, pendingRet.unclassified || slotUnclassified)
		r.catalogAuthMu.Lock()
		cur := r.catalogRecs[path]
		if cur != nil {
			if rmErr == nil && satisfied {
				if pendingRet.rev > cur.commitRev {
					cur.commitRev = pendingRet.rev
					cur.commitLife = pendingRet.life
					cur.commitScope = normScope
					cur.commitInstanceID = 0
					cur.commitPresent = false
					cur.commitFingerprint = ""
				}
				if existing := cur.retire[normScope]; existing != nil && existing.rev <= pendingRet.rev {
					delete(cur.retire, normScope)
				}
				if len(cur.retire) == 0 {
					cur.unclassifiedFallback = false
				}
				if cur.lastPersistErrRev <= pendingRet.rev && (cur.lastPersistErrScope == "" || cur.lastPersistErrScope == normScope) {
					cur.lastPersistErr = ""
					cur.lastPersistErrRev = 0
				}
				r.reclaimCatalogRecAuthLocked(path)
			} else if rmErr != nil {
				msg := fmt.Sprintf("%s %v", catalogPersistErrPrefix, rmErr)
				if existing := cur.retire[normScope]; existing != nil {
					existing.life = 0
					existing.unclassified = true
					existing.lastErr = msg
				}
				cur.unclassifiedFallback = true
				cur.lastPersistErr = msg
				cur.lastPersistErrRev = pendingRet.rev
				cur.lastPersistErrLife = 0
				cur.lastPersistErrScope = normScope
				r.catalogHealthErr = msg
				errs = append(errs, fmt.Errorf("%w: %s %w", errCatalogPersist, catalogPersistErrPrefix, rmErr))
			}
		}
		r.catalogAuthMu.Unlock()
	}
	return errors.Join(errs...)
}

// forgetCatalogsFor removes only the recorded catalogs whose fingerprint matches (cfg, scope),
// preserving catalogs recorded for a different scope shadowing the same server id (MCP-002).
// If removal fails due to a filesystem error, a predecessor-lifetime transition retirement debt is
// retained so an eventual return to the same fingerprint (A->B->A) never revives obsolete bytes.
// Caller holds r.mu.
func (r *Registry) forgetCatalogsFor(cfg Config, scope string, endedLife uint64) error {
	if r.managed.Load() != nil || r.liveOnly.Load() {
		return nil
	}
	normScope := normalizeCatalogScope(scope)
	want := catalogFingerprint(cfg, normScope)
	r.catalogDiskMu.Lock()
	defer r.catalogDiskMu.Unlock()

	paths := r.catalogPathsForServerLocked(cfg.ID)
	var errs []error
	for _, path := range paths {
		r.catalogAuthMu.Lock()
		rec := r.catalogRecs[path]
		fps := []string{want}
		unclassified := false
		if rec != nil {
			if ret := rec.retire[normScope]; ret != nil && (ret.life == endedLife || ret.life == 0) {
				if ret.fingerprint != "" && !slices.Contains(fps, ret.fingerprint) {
					fps = append(fps, ret.fingerprint)
				}
				unclassified = ret.unclassified
			}
		}
		r.catalogAuthMu.Unlock()

		satisfied, rmErr := r.removeCatalogCheckedLocked(path, cfg.ID, fps, unclassified)
		if rmErr == nil && satisfied {
			r.catalogAuthMu.Lock()
			if cur := r.catalogRecs[path]; cur != nil {
				if ret := cur.retire[normScope]; ret != nil && (ret.life == endedLife || ret.life == 0) {
					delete(cur.retire, normScope)
				}
				if cur.commitScope == normScope && (cur.commitLife == endedLife || cur.commitFingerprint == want) {
					cur.commitPresent = false
					cur.commitFingerprint = ""
				}
				if cur.lastPersistErrScope == normScope && (cur.lastPersistErrLife == endedLife || cur.lastPersistErrLife == 0) {
					cur.lastPersistErr = ""
					cur.lastPersistErrRev = 0
				}
				if len(cur.retire) == 0 {
					cur.unclassifiedFallback = false
				}
				r.reclaimCatalogRecAuthLocked(path)
			}
			r.catalogAuthMu.Unlock()
			continue
		}

		// Removal or classification failed: retain predecessor-lifetime transition retirement debt
		// and suppress in-process fallback so A->B->A cannot silently revive the obsolete file.
		nextRev := r.catalogRev.Add(1)
		msg := fmt.Sprintf("%s %v", catalogPersistErrPrefix, rmErr)
		r.catalogAuthMu.Lock()
		cur := r.getOrCreateCatalogRecAuthLocked(path, "", cfg.ID)
		if cur.retire == nil {
			cur.retire = make(map[string]*catalogRetirement)
		}
		keepFP := want
		if existing := cur.retire[normScope]; existing != nil && existing.fingerprint != "" {
			keepFP = existing.fingerprint
		}
		cur.retire[normScope] = &catalogRetirement{
			rev:          nextRev,
			life:         0, // predecessor-lifetime transition permit
			scope:        normScope,
			serverID:     cfg.ID,
			fingerprint:  keepFP,
			unclassified: true,
			lastErr:      msg,
		}
		cur.unclassifiedFallback = true
		cur.lastPersistErr = msg
		cur.lastPersistErrRev = nextRev
		cur.lastPersistErrLife = 0
		cur.lastPersistErrScope = normScope
		r.catalogHealthErr = msg
		if r.unverifiedScopeFallback == nil {
			r.unverifiedScopeFallback = make(map[string]bool)
		}
		r.unverifiedScopeFallback[normScope] = true
		r.catalogAuthMu.Unlock()
		errs = append(errs, fmt.Errorf("%w: %s %w", errCatalogPersist, catalogPersistErrPrefix, rmErr))
	}
	return errors.Join(errs...)
}

// recordedCatalogPaths lists the catalog files of a server id in every workspace, none without a state
// directory. Freezes stateDir on first managed catalog use.
func (r *Registry) recordedCatalogPaths(id string) []string {
	r.stateMu.RLock()
	dir := r.stateDir
	frozen := r.stateDirFrozen
	r.stateMu.RUnlock()
	if dir == "" || !serverIDPattern.MatchString(id) {
		return nil
	}
	if !frozen {
		r.stateMu.Lock()
		dir = r.stateDir
		if dir != "" {
			r.stateDirFrozen = true
			dirCopy := dir
			r.frozenStateDir.Store(&dirCopy)
		}
		r.stateMu.Unlock()
		if dir == "" {
			return nil
		}
	}
	// A server id matches [A-Za-z0-9._-], so it is a literal in the pattern.
	paths, _ := filepath.Glob(filepath.Join(dir, "*", id+".json"))
	return paths
}

// readCatalogFileChecked performs a bounded regular-file read and JSON validation, cleanly
// separating verified absence from corrupt, oversized, non-regular, or unreadable files.
func readCatalogFileChecked(path string) (catalogFile, catalogReadStatus, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return catalogFile{}, catalogReadAbsent, nil
		}
		return catalogFile{}, catalogReadUnreadable, err
	}
	if !info.Mode().IsRegular() {
		return catalogFile{}, catalogReadUnreadable, fmt.Errorf("mcp catalog path %s is not a regular file", filepath.Base(path))
	}
	if info.Size() > MaxCatalogBytes {
		return catalogFile{}, catalogReadUnreadable, fmt.Errorf("mcp catalog file %s exceeds %d bytes", filepath.Base(path), MaxCatalogBytes)
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return catalogFile{}, catalogReadAbsent, nil
		}
		return catalogFile{}, catalogReadUnreadable, err
	}
	raw, readErr := io.ReadAll(io.LimitReader(f, MaxCatalogBytes+1))
	_ = f.Close()
	if readErr != nil {
		return catalogFile{}, catalogReadUnreadable, readErr
	}
	if len(raw) > MaxCatalogBytes {
		return catalogFile{}, catalogReadUnreadable, fmt.Errorf("mcp catalog file %s exceeds %d bytes", filepath.Base(path), MaxCatalogBytes)
	}
	var file catalogFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return catalogFile{}, catalogReadUnreadable, fmt.Errorf("corrupt mcp catalog json in %s: %w", filepath.Base(path), err)
	}
	if file.Version != catalogVersion || len(file.Tools) > MaxTools {
		return catalogFile{}, catalogReadUnreadable, fmt.Errorf("invalid mcp catalog metadata in %s", filepath.Base(path))
	}
	return file, catalogReadOK, nil
}

// readCatalogFile reads one recorded catalog within the runtime's bounds.
func readCatalogFile(path string) (catalogFile, bool) {
	file, status, _ := readCatalogFileChecked(path)
	return file, status == catalogReadOK
}

// stageCatalogFile marshals and writes one recorded catalog into a private 0600 temporary file in
// path's directory without renaming it into place; any failure removes the temporary file.
func stageCatalogFile(path string, file catalogFile) (string, error) {
	raw, err := json.Marshal(file)
	if err != nil {
		return "", err
	}
	if len(raw) > MaxCatalogBytes {
		return "", fmt.Errorf("mcp catalog for %s exceeds %d bytes", file.ServerID, MaxCatalogBytes)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmpFile, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return "", err
	}
	tmp := tmpFile.Name()
	cleanupTmp := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
	}
	if _, err := tmpFile.Write(raw); err != nil {
		cleanupTmp()
		return "", err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

// writeCatalogFile replaces one recorded catalog atomically; a failure cleans up any temporary
// file, leaves any previous catalog intact, and returns the error.
func writeCatalogFile(path string, file catalogFile) error {
	tmp, err := stageCatalogFile(path, file)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// toolDeadline is the run's tool deadline, when ctx carries one.
func toolDeadline(ctx context.Context) (time.Time, bool) {
	return protocol.ToolDeadline(ctx)
}
