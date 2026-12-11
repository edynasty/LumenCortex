package editing

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Snapshot is one file at one revision as a session read it: the decoded document and the set of line
// numbers that were actually shown. Only a line the session was shown may be anchored, so a model
// cannot guess a line number.
type Snapshot struct {
	// Path is the canonical path of the file.
	Path string
	// Rev is the revision the document was decoded from.
	Rev string
	// Doc is the content, lines and terminators.
	Doc Doc
	// Seen holds the 1-based line numbers the session was shown for this revision.
	Seen map[int]bool
	// at is the registration order, used by the LRU.
	at uint64
}

// SeenLine reports whether the session was shown line n of this snapshot.
func (s *Snapshot) SeenLine(n int) bool { return s.Seen != nil && s.Seen[n] }

const (
	// snapshotFilesPerSession and snapshotBytesPerSession bound one session's snapshot store, in
	// memory only: the process restarting loses them, and an edit then has to be based on a fresh read.
	snapshotFilesPerSession = 64
	snapshotBytesPerSession = 16 << 20
	// snapshotRevsPerPath is how many revisions of one path are kept, so an edit computed against the
	// previous read can still be relocated after an unrelated external change.
	snapshotRevsPerPath = 8
)

// SnapshotStore keeps, per session, the documents it has read, bounded by an LRU over (path, rev)
// entries and by bytes. It is safe for concurrent use.
type SnapshotStore struct {
	mu       sync.Mutex
	sessions map[string]*sessionSnapshots
	seq      uint64
}

type sessionSnapshots struct {
	entries []*Snapshot
	bytes   int
	// evicted fences unknown paths after bounded history has been discarded.
	evicted bool
}

// NewSnapshotStore returns an empty store.
func NewSnapshotStore() *SnapshotStore {
	return &SnapshotStore{sessions: map[string]*sessionSnapshots{}}
}

// Register records a read of path: its decoded document, and the line range the session was shown.
// from and to are 1-based and inclusive; a from of 0 records no shown line. It returns the snapshot.
//
// A published *Snapshot is never mutated: the registration installs a fresh Snapshot and replaces the
// entry for (path, rev), carrying the lines shown so far forward. A caller that already holds the
// previous snapshot may read its Doc and Seen without the store lock, so a concurrent registration
// for the same revision (two parallel reads of one file in a session) must not rewrite them in place.
func (s *SnapshotStore) Register(session, path string, doc Doc, from, to int) *Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	ss := s.sessions[session]
	if ss == nil {
		ss = &sessionSnapshots{}
		s.sessions[session] = ss
	}
	prev := s.find(ss, path, doc.Rev)
	snap := &Snapshot{Path: path, Rev: doc.Rev, Doc: doc, Seen: map[int]bool{}, at: s.seq}
	if from < 1 {
		from = 1
	}
	if to <= 0 || to > len(doc.Lines) {
		to = len(doc.Lines)
	}
	if prev != nil {
		for line := range prev.Seen {
			snap.Seen[line] = true
		}
		ss.bytes += len(doc.Raw) - len(prev.Doc.Raw)
		s.replace(ss, prev, snap)
	} else {
		ss.entries = append(ss.entries, snap)
		ss.bytes += len(doc.Raw)
	}
	for line := from; line <= to; line++ {
		snap.Seen[line] = true
	}
	s.prune(ss, path)
	return snap
}

// replace installs snap in place of prev, so the entry order (and the LRU tie at) is unchanged.
func (s *SnapshotStore) replace(ss *sessionSnapshots, prev, snap *Snapshot) {
	for i, entry := range ss.entries {
		if entry == prev {
			ss.entries[i] = snap
			return
		}
	}
	ss.entries = append(ss.entries, snap)
}

// RegisterRev records that a session read path at rev without being shown anchored lines. It is the
// light registration a plain read makes: enough for a whole-file write to notice that the file moved
// on, without keeping the text.
func (s *SnapshotStore) RegisterRev(session, path, rev string) {
	if rev == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	ss := s.sessions[session]
	if ss == nil {
		ss = &sessionSnapshots{}
		s.sessions[session] = ss
	}
	snap := s.find(ss, path, rev)
	if snap == nil {
		snap = &Snapshot{Path: path, Rev: rev, Seen: map[int]bool{}}
		ss.entries = append(ss.entries, snap)
	}
	snap.at = s.seq
	s.prune(ss, path)
}

// Lookup returns the snapshot of path at rev, if this session read it.
func (s *SnapshotStore) Lookup(session, path, rev string) (*Snapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ss := s.sessions[session]
	if ss == nil || rev == "" {
		return nil, false
	}
	snap := s.find(ss, path, rev)
	if snap == nil {
		return nil, false
	}
	return snap, true
}

// Latest returns the most recently registered snapshot of path, whatever its revision: a session's
// last view of the file. It is how a whole-file write learns the version it would overwrite.
func (s *SnapshotStore) Latest(session, path string) (*Snapshot, bool) {
	view, _ := s.writeView(session, path)
	return view, view != nil
}

// writeView returns the latest trusted read or a reread requirement. Empty-revision entries
// are bounded, path-local invalidations, never snapshots handed to callers.
func (s *SnapshotStore) writeView(session, path string) (*Snapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ss := s.sessions[session]
	if ss == nil {
		return nil, false
	}
	var best *Snapshot
	for _, entry := range ss.entries {
		if entry.Path != path {
			continue
		}
		if best == nil || entry.at > best.at {
			best = entry
		}
	}
	if best == nil {
		return nil, ss.evicted
	}
	if best.Rev == "" {
		return nil, true
	}
	return best, false
}

// Forget drops every snapshot of a session. The runtime calls it when a session ends, so a later
// session that reuses the id never inherits stale views.
func (s *SnapshotStore) Forget(session string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, session)
}

// ForgetPath drops every snapshot of one path, e.g. after the file was deleted.
func (s *SnapshotStore) ForgetPath(session, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ss := s.sessions[session]
	if ss == nil {
		return
	}
	dropSnapshots(ss, path)
}

func (s *SnapshotStore) InvalidatePath(session, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ss := s.sessions[session]
	if ss == nil {
		ss = &sessionSnapshots{}
		s.sessions[session] = ss
	}
	dropSnapshots(ss, path)
	s.seq++
	ss.entries = append(ss.entries, &Snapshot{Path: path, at: s.seq})
	s.prune(ss, path)
}

func dropSnapshots(ss *sessionSnapshots, path string) {
	kept := ss.entries[:0]
	for _, entry := range ss.entries {
		if entry.Path == path {
			ss.bytes -= len(entry.Doc.Raw)
			continue
		}
		kept = append(kept, entry)
	}
	clear(ss.entries[len(kept):])
	ss.entries = kept
}

// Reset drops every session's snapshots. Tests use it between independent cases.
func (s *SnapshotStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions = map[string]*sessionSnapshots{}
}

func (s *SnapshotStore) find(ss *sessionSnapshots, path, rev string) *Snapshot {
	for _, entry := range ss.entries {
		if entry.Path == path && entry.Rev == rev {
			return entry
		}
	}
	return nil
}

// prune protects only the newly registered revision, never every revision of its
// path. Compaction drops backing references and accounts every byte exactly once.
func (s *SnapshotStore) prune(ss *sessionSnapshots, keepPath string) {
	sort.Slice(ss.entries, func(i, j int) bool { return ss.entries[i].at > ss.entries[j].at })
	counts := make(map[string]int)
	kept := ss.entries[:0]
	bytes := 0
	droppedPaths := make(map[string]bool)
	for _, entry := range ss.entries {
		_, known := counts[entry.Path]
		if droppedPaths[entry.Path] || counts[entry.Path] >= snapshotRevsPerPath ||
			(!known && len(counts) >= snapshotFilesPerSession) ||
			bytes+len(entry.Doc.Raw) > snapshotBytesPerSession {
			ss.evicted = true
			droppedPaths[entry.Path] = true
			continue
		}
		counts[entry.Path]++
		bytes += len(entry.Doc.Raw)
		kept = append(kept, entry)
	}
	clear(ss.entries[len(kept):])
	ss.entries, ss.bytes = kept, bytes
}

// Lease is a write lease: a path or directory prefix one holder may write for a bounded time. It is
// the way two agents that share one work tree avoid overwriting each other. The default execution
// model gives each writing agent its own work tree, so a lease is only needed when a work tree is
// really shared.
type Lease struct {
	// ID is an opaque lease generation identity allocated when a lease is created and preserved on renewal.
	ID string `json:"id,omitempty"`
	// Root is the workspace the target was resolved in.
	Root string `json:"root"`
	// Target is the canonical absolute path or directory the lease covers.
	Target string `json:"target"`
	// Holder is the actor holding it, normally a session id.
	Holder string `json:"holder"`
	// Prefix is true when Target is a directory whose whole subtree the lease covers.
	Prefix bool `json:"prefix"`
	// AcquiredAt and Expires bound the lease.
	AcquiredAt time.Time `json:"acquiredAt"`
	Expires    time.Time `json:"expires"`
}

// ErrLeaseNotFound reports a lease ID that does not exist or has expired.
var ErrLeaseNotFound = errors.New("write lease not found or expired")

func newLeaseID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return "wlease_" + hex.EncodeToString(b[:])
}

// Covers reports whether the lease covers path.
func (l Lease) Covers(path string) bool {
	if l.Target == path {
		return true
	}
	return l.Prefix && strings.HasPrefix(path, strings.TrimSuffix(l.Target, string(filepath.Separator))+string(filepath.Separator))
}

// DefaultLeaseTTL is how long a lease lives without a renewal.
const DefaultLeaseTTL = 10 * time.Minute

// maxLeaseTTL bounds a renewal so a holder that dies cannot keep a path locked forever.
const maxLeaseTTL = 24 * time.Hour

// LeaseConflict reports a write refused because another holder holds the path's lease.
type LeaseConflict struct {
	Path   string
	Holder string
	Until  time.Time
}

func (c *LeaseConflict) Error() string {
	return "lease_conflict: " + c.Holder + " holds a write lease on " + c.Path + " until " + c.Until.UTC().Format(time.RFC3339)
}

// LeaseStore keeps the active write leases. It is safe for concurrent use; expired leases are
// dropped when they are next examined.
type LeaseStore struct {
	mu     sync.Mutex
	leases []Lease
	now    func() time.Time
}

// NewLeaseStore returns an empty store.
func NewLeaseStore() *LeaseStore { return &LeaseStore{now: time.Now} }

// Acquire takes or renews the lease on target for holder. A lease held by another holder on an
// overlapping path is a conflict. The returned lease is a copy with its expiry resolved.
func (s *LeaseStore) Acquire(root, target, holder string, prefix bool, ttl time.Duration) (Lease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.pruneLocked(now)
	if ttl <= 0 {
		ttl = DefaultLeaseTTL
	}
	if ttl > maxLeaseTTL {
		ttl = maxLeaseTTL
	}
	for i := range s.leases {
		held := &s.leases[i]
		if held.Target == target && held.Prefix == prefix {
			if held.Holder != holder {
				return Lease{}, &LeaseConflict{Path: target, Holder: held.Holder, Until: held.Expires}
			}
			if held.ID == "" {
				held.ID = newLeaseID()
			}
			held.Expires = now.Add(ttl)
			return *held, nil
		}
	}
	candidate := Lease{ID: newLeaseID(), Root: root, Target: target, Holder: holder, Prefix: prefix, AcquiredAt: now, Expires: now.Add(ttl)}
	for _, held := range s.leases {
		if held.Holder == holder {
			continue
		}
		if candidate.Covers(held.Target) || held.Covers(candidate.Target) {
			return Lease{}, &LeaseConflict{Path: candidate.Target, Holder: held.Holder, Until: held.Expires}
		}
	}
	s.leases = append(s.leases, candidate)
	return candidate, nil
}

// Renew extends a lease the holder already has.
func (s *LeaseStore) Renew(target, holder string, ttl time.Duration) (Lease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.pruneLocked(now)
	if ttl <= 0 || ttl > maxLeaseTTL {
		ttl = DefaultLeaseTTL
	}
	for i := range s.leases {
		held := &s.leases[i]
		if held.Target != target {
			continue
		}
		if held.Holder != holder {
			return Lease{}, &LeaseConflict{Path: target, Holder: held.Holder, Until: held.Expires}
		}
		held.Expires = now.Add(ttl)
		return *held, nil
	}
	return Lease{}, &LeaseConflict{Path: target, Holder: "", Until: time.Time{}}
}

// RenewByID extends an active lease identified by id, enforcing exact holder ownership.
func (s *LeaseStore) RenewByID(id, holder string, ttl time.Duration) (Lease, error) {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(holder) == "" {
		return Lease{}, ErrLeaseNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.pruneLocked(now)
	if ttl <= 0 {
		ttl = DefaultLeaseTTL
	}
	if ttl > maxLeaseTTL {
		ttl = maxLeaseTTL
	}
	for i := range s.leases {
		held := &s.leases[i]
		if held.ID != id {
			continue
		}
		if held.Holder != holder {
			return Lease{}, &LeaseConflict{Path: held.Target, Holder: held.Holder, Until: held.Expires}
		}
		held.Expires = now.Add(ttl)
		return *held, nil
	}
	return Lease{}, ErrLeaseNotFound
}

// Release drops a lease the holder has. Releasing a lease that is not held is not an error: a run
// that ends twice must not fail its second cleanup.
func (s *LeaseStore) Release(target, holder string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.leases[:0]
	for _, held := range s.leases {
		if held.Target == target && held.Holder == holder {
			continue
		}
		kept = append(kept, held)
	}
	s.leases = kept
}

// ReleaseByID drops an active lease identified by id when owned by holder. If another holder owns
// that lease ID, it returns a LeaseConflict without releasing it. Releasing a missing or already
// expired lease returns released=false, err=nil (idempotent cleanup).
func (s *LeaseStore) ReleaseByID(id, holder string) (bool, error) {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(holder) == "" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(s.now())
	for i, held := range s.leases {
		if held.ID != id {
			continue
		}
		if held.Holder != holder {
			return false, &LeaseConflict{Path: held.Target, Holder: held.Holder, Until: held.Expires}
		}
		s.leases = append(s.leases[:i], s.leases[i+1:]...)
		return true, nil
	}
	return false, nil
}

// Check refuses a write by holder to path when another holder's lease covers it.
func (s *LeaseStore) Check(holder, path string) error {
	return s.CheckRequired(holder, "", path)
}

// CheckRequired refuses a write by holder to path when another holder's lease covers it or, when
// requiredLeaseID is non-empty, when that exact lease ID is missing/expired, owned by another
// holder, or does not cover path.
func (s *LeaseStore) CheckRequired(holder, requiredLeaseID, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(s.now())
	return s.checkLocked(holder, requiredLeaseID, []string{path})
}

func (s *LeaseStore) checkLocked(holder, requiredLeaseID string, paths []string) error {
	for _, path := range paths {
		for _, held := range s.leases {
			if held.Holder != holder && held.Covers(path) {
				return &LeaseConflict{Path: path, Holder: held.Holder, Until: held.Expires}
			}
		}
	}
	if requiredLeaseID == "" {
		return nil
	}
	var matched *Lease
	for i := range s.leases {
		if s.leases[i].ID == requiredLeaseID {
			matched = &s.leases[i]
			break
		}
	}
	firstPath := ""
	if len(paths) > 0 {
		firstPath = paths[0]
	}
	if matched == nil {
		return &Error{Code: CodeLeaseConflict, Path: firstPath, Detail: "required write lease is missing or expired"}
	}
	if matched.Holder != holder {
		return &LeaseConflict{Path: firstPath, Holder: matched.Holder, Until: matched.Expires}
	}
	for _, path := range paths {
		if !matched.Covers(path) {
			return &Error{Code: CodeLeaseConflict, Path: path, Detail: "required write lease does not cover target path"}
		}
	}
	return nil
}

// admit holds the lease mutation lock from the final admission check through
// mutation/rollback. A lease cannot be acquired or reassigned during that window.
func (s *LeaseStore) admit(holder string, paths []string) (func(), error) {
	return s.admitWithLeaseID(holder, "", paths)
}

// admitWithLeaseID atomically verifies both non-conflict and optional requiredLeaseID ownership/coverage
// while holding LeaseStore.mu across the commit publication window.
func (s *LeaseStore) admitWithLeaseID(holder, requiredLeaseID string, paths []string) (func(), error) {
	s.mu.Lock()
	s.pruneLocked(s.now())
	if err := s.checkLocked(holder, requiredLeaseID, paths); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	return s.mu.Unlock, nil
}

// List returns the active leases, sorted by target then holder.
func (s *LeaseStore) List() []Lease {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(s.now())
	out := append([]Lease(nil), s.leases...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Target != out[j].Target {
			return out[i].Target < out[j].Target
		}
		return out[i].Holder < out[j].Holder
	})
	return out
}

func (s *LeaseStore) pruneLocked(now time.Time) {
	kept := s.leases[:0]
	for _, held := range s.leases {
		if held.Expires.After(now) {
			kept = append(kept, held)
		}
	}
	s.leases = kept
}
