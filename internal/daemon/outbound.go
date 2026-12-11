package daemon

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// Bounded IPC write & stream limits (HP-05, P2-ENG-03).
	DefaultHeaderReadTimeout  = 5 * time.Second
	DefaultIdleTimeout        = 60 * time.Second
	DefaultUnaryWriteTimeout  = 5 * time.Second
	DefaultStreamWriteTimeout = 5 * time.Second

	MaxStreamQueueItems  = 256
	MaxStreamQueueBytes  = 4 << 20 // 4 MiB per stream
	MaxGlobalStreams     = 64
	MaxGlobalStreamBytes = 64 << 20 // 64 MiB total queued bytes across all active streams
)

type trackedConnKey struct{}

// TrackedConn wraps one accepted Unix socket connection so the IPC server can bind it to an
// authenticated (clientID, grantGeneration) and sever it immediately if that client's grants are
// replaced or revoked (P2-ENG-03).
type TrackedConn struct {
	conn         net.Conn
	creds        PeerCredentials
	hostAPIMinor atomic.Int32 // zero until the HTTP connection selects a version
}

// connBinding represents one active unary response write or open stream bound to a client's grant
// generation.
type connBinding struct {
	id       uint64
	clientID string
	gen      uint64
	tc       *TrackedConn
	cancel   context.CancelFunc
}

// ConnTracker tracks live IPC connections and stream writers by clientID and grant generation.
//
// Lock ordering invariant (P2-ENG-03):
//   - GrantGate.mu is NEVER held when calling ConnTracker.SeverOlderThan.
//   - ConnTracker.mu NEVER calls GrantGate, SQLite, or blocking network I/O; SetDeadline/Close and
//     cancel run strictly AFTER ConnTracker.mu.Unlock().
//   - minGen[clientID] closes the race window between GrantGate.Capture (returning gen) and
//     ConnTracker.Bind(gen): if SeverOlderThan(clientID, newGen) already ran with newGen > gen,
//     Bind immediately rejects the stale binding and refuses outbound delivery.
type ConnTracker struct {
	mu             sync.Mutex
	nextID         uint64
	minGen         map[string]uint64
	byClient       map[string]map[uint64]*connBinding
	maxStreams     int
	maxStreamBytes int64
	streamCount    int
	streamBytes    int64
	closed         atomic.Bool
}

// ConnTrackerConfig configures daemon-wide stream concurrency and queued-byte budgets (HP-14).
// Zero values fall back to MaxGlobalStreams and MaxGlobalStreamBytes.
type ConnTrackerConfig struct {
	MaxGlobalStreams     int
	MaxGlobalStreamBytes int64
}

// NewConnTracker creates an empty ConnTracker with default daemon-wide stream budgets.
func NewConnTracker() *ConnTracker {
	return NewConnTrackerWithConfig(ConnTrackerConfig{})
}

// NewConnTrackerWithConfig creates an empty ConnTracker with explicit stream limits.
func NewConnTrackerWithConfig(cfg ConnTrackerConfig) *ConnTracker {
	maxStreams := cfg.MaxGlobalStreams
	if maxStreams <= 0 {
		maxStreams = MaxGlobalStreams
	}
	maxBytes := cfg.MaxGlobalStreamBytes
	if maxBytes <= 0 {
		maxBytes = MaxGlobalStreamBytes
	}
	return &ConnTracker{
		minGen:         map[string]uint64{},
		byClient:       map[string]map[uint64]*connBinding{},
		maxStreams:     maxStreams,
		maxStreamBytes: maxBytes,
	}
}

// Bind registers an active unary or stream operation for (clientID, gen). It returns a release
// function and ok=true when gen is still current (>= minGen[clientID]). If gen was already
// superseded by a concurrent SeverOlderThan call, Bind returns (nil, false) and immediately invokes
// cancel (if provided) without registering.
func (t *ConnTracker) Bind(tc *TrackedConn, clientID string, gen uint64, cancel context.CancelFunc) (func(), bool) {
	if t == nil {
		return func() {}, true
	}
	t.mu.Lock()
	if t.closed.Load() || gen < t.minGen[clientID] {
		t.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return nil, false
	}
	t.nextID++
	id := t.nextID
	b := &connBinding{
		id:       id,
		clientID: clientID,
		gen:      gen,
		tc:       tc,
		cancel:   cancel,
	}
	m := t.byClient[clientID]
	if m == nil {
		m = map[uint64]*connBinding{}
		t.byClient[clientID] = m
	}
	m[id] = b
	t.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			t.mu.Lock()
			if cur := t.byClient[clientID]; cur != nil {
				delete(cur, id)
				if len(cur) == 0 {
					delete(t.byClient, clientID)
				}
			}
			t.mu.Unlock()
		})
	}, true
}

// SeverOlderThan records newGen as the minimum active generation for clientID and immediately
// cancels and closes every tracked connection/stream of clientID bound to generation < newGen.
// Passing newGen == ^uint64(0) severs all generations unconditionally (e.g., on client revoke).
func (t *ConnTracker) SeverOlderThan(clientID string, newGen uint64) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if newGen > t.minGen[clientID] {
		t.minGen[clientID] = newGen
	}
	var toSever []*connBinding
	if cur := t.byClient[clientID]; cur != nil {
		for id, b := range cur {
			if b.gen < newGen {
				toSever = append(toSever, b)
				delete(cur, id)
			}
		}
		if len(cur) == 0 {
			delete(t.byClient, clientID)
		}
	}
	t.mu.Unlock()

	severBindings(toSever)
}

// SeverAll immediately cancels and closes every tracked connection and stream across all clients.
func (t *ConnTracker) SeverAll() {
	if t == nil {
		return
	}
	t.closed.Store(true)
	t.mu.Lock()
	var toSever []*connBinding
	for clientID, cur := range t.byClient {
		for _, b := range cur {
			toSever = append(toSever, b)
		}
		delete(t.byClient, clientID)
	}
	t.mu.Unlock()

	severBindings(toSever)
}

func severBindings(list []*connBinding) {
	now := time.Now()
	seenConns := make(map[net.Conn]bool, len(list))
	for _, b := range list {
		if b.cancel != nil {
			b.cancel()
		}
		if b.tc != nil && b.tc.conn != nil && !seenConns[b.tc.conn] {
			seenConns[b.tc.conn] = true
			_ = b.tc.conn.SetDeadline(now)
			_ = b.tc.conn.Close()
		}
	}
}

// AcquireStream reserves one global stream slot up to the tracker's configured maxStreams limit.
func (t *ConnTracker) AcquireStream() (func(), bool) {
	t.mu.Lock()
	limit := t.maxStreams
	if limit <= 0 {
		limit = MaxGlobalStreams
	}
	if t.closed.Load() || t.streamCount >= limit {
		t.mu.Unlock()
		return nil, false
	}
	t.streamCount++
	t.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			t.mu.Lock()
			if t.streamCount > 0 {
				t.streamCount--
			}
			t.mu.Unlock()
		})
	}, true
}

// TryReserveStreamBytes reserves n queued bytes against the tracker's configured stream byte budget.
func (t *ConnTracker) TryReserveStreamBytes(n int64) bool {
	if n <= 0 {
		return true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	limit := t.maxStreamBytes
	if limit <= 0 {
		limit = MaxGlobalStreamBytes
	}
	if t.streamBytes+n > limit {
		return false
	}
	t.streamBytes += n
	return true
}

// ReleaseStreamBytes returns n bytes to the global stream queue budget.
func (t *ConnTracker) ReleaseStreamBytes(n int64) {
	if n <= 0 {
		return
	}
	t.mu.Lock()
	t.streamBytes -= n
	if t.streamBytes < 0 {
		t.streamBytes = 0
	}
	t.mu.Unlock()
}

// ActiveStreams reports the current count of open IPC streams.
func (t *ConnTracker) ActiveStreams() int {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.streamCount
}

// ActiveStreamBytes reports the total queued bytes currently reserved across active IPC streams.
func (t *ConnTracker) ActiveStreamBytes() int64 {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.streamBytes
}

// StreamLimits returns the configured global stream slot cap and total queued-byte cap.
func (t *ConnTracker) StreamLimits() (maxStreams int, maxBytes int64) {
	if t == nil {
		return MaxGlobalStreams, MaxGlobalStreamBytes
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.maxStreams, t.maxStreamBytes
}
