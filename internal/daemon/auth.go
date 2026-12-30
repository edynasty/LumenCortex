package daemon

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/runlock"
)

const clientsFileName = "clients.json"

var (
	ErrClientNotFound = errors.New("daemon: client not found")
	ErrClientRevoked  = errors.New("daemon: client token revoked")
	ErrUnauthToken    = errors.New("daemon: invalid bearer token")
)

var validClientID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ClientRecord is the durable, file-backed authorization record for one local daemon client.
// Plaintext tokens are never persisted; only a salted SHA-256 hash is stored.
type ClientRecord struct {
	ClientID        string               `json:"clientId"`
	PrincipalName   string               `json:"principalName"`
	TokenSalt       string               `json:"tokenSalt,omitempty"`
	TokenHash       string               `json:"tokenHash,omitempty"`
	ScopeGeneration int64                `json:"scopeGeneration,omitempty"`
	Grants          []string             `json:"grants"`
	WorkspaceScopes []string             `json:"workspaceScopes"`
	IntentAuthority host.IntentAuthority `json:"intentAuthority"`
	GrantGeneration uint64               `json:"grantGeneration"`
	Revoked         bool                 `json:"revoked,omitempty"`
	CreatedAt       time.Time            `json:"createdAt"`
	UpdatedAt       time.Time            `json:"updatedAt"`
}

// PublicClientView is the redacted view of a client record safe for CLI listing/diagnostics.
type PublicClientView struct {
	ClientID        string               `json:"clientId"`
	PrincipalName   string               `json:"principalName"`
	Grants          []string             `json:"grants"`
	WorkspaceScopes []string             `json:"workspaceScopes"`
	IntentAuthority host.IntentAuthority `json:"intentAuthority"`
	GrantGeneration uint64               `json:"grantGeneration"`
	Revoked         bool                 `json:"revoked,omitempty"`
	CreatedAt       time.Time            `json:"createdAt"`
	UpdatedAt       time.Time            `json:"updatedAt"`
}

// AuthenticatedClient is the live authorization handle returned by ClientStore.Authenticate.
type AuthenticatedClient struct {
	ClientID        string
	Principal       host.Principal
	IntentAuthority host.IntentAuthority
	WorkspaceScopes []string
	Gate            *host.GrantGate
}

// WorkspaceAllowed reports whether this client is authorized to access the given canonical
// workspace path or opaque workspace ID.
func (c *AuthenticatedClient) WorkspaceAllowed(canonicalPath, workspaceID string) bool {
	if c == nil || len(c.WorkspaceScopes) == 0 {
		return false
	}
	for _, s := range c.WorkspaceScopes {
		if s == "*" {
			return true
		}
		if workspaceID != "" && s == workspaceID {
			return true
		}
		if canonicalPath != "" && s == canonicalPath {
			return true
		}
	}
	return false
}

type clientFilePayload struct {
	Version int            `json:"version"`
	Clients []ClientRecord `json:"clients"`
}

// RegisterOptions configures a newly provisioned local daemon client.
// Unauthenticated network self-registration is never allowed; clients are provisioned explicitly
// by the local owner CLI or host launcher.
type RegisterOptions struct {
	ClientID        string
	PrincipalName   string
	Grants          []string
	WorkspaceScopes []string
	IntentAuthority *host.IntentAuthority
}

// ClientStore persists client credentials, grants, workspace scopes and revocation state in
// <stateDir>/clients.json (0600 inside 0700 stateDir) and synchronizes live *host.GrantGate
// instances with a ConnTracker so grant changes and revocations sever stale sockets outside
// GrantGate.mu before draining in-flight effects (P2-ENG-03).
type ClientStore struct {
	stateDir string
	path     string
	tracker  *ConnTracker

	mu                sync.RWMutex
	records           map[string]ClientRecord
	gates             map[string]*host.GrantGate
	onRevoke          func(clientID string)
	onAuthorityChange func() // local mutations only, invoked after gate drain and file unlock
	lastStat          fileFingerprint
}

// SetOnRevoke registers a callback invoked after a client is permanently revoked on disk
// (used by Daemon to retire the revoked principal's active command namespace).
func (s *ClientStore) SetOnRevoke(fn func(clientID string)) {
	s.mu.Lock()
	s.onRevoke = fn
	s.mu.Unlock()
}

type fileFingerprint struct {
	exists  bool
	modUnix int64
	size    int64
}

// OpenClientStore opens or initializes <stateDir>/clients.json under strict 0700/0600 permissions.
func OpenClientStore(stateDir string, tracker *ConnTracker) (*ClientStore, error) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, errors.New("daemon: client store stateDir is required")
	}
	if err := ensurePrivateDir(stateDir); err != nil {
		return nil, err
	}
	s := &ClientStore{
		stateDir: stateDir,
		path:     filepath.Join(stateDir, clientsFileName),
		tracker:  tracker,
		records:  map[string]ClientRecord{},
		gates:    map[string]*host.GrantGate{},
	}
	if err := s.SyncFromDisk(); err != nil {
		return nil, err
	}
	return s, nil
}

// CloseAllGates closes every live client GrantGate and severs all tracked connections during
// daemon shutdown.
func (s *ClientStore) CloseAllGates() {
	s.mu.RLock()
	gates := make([]*host.GrantGate, 0, len(s.gates))
	for _, g := range s.gates {
		gates = append(gates, g)
	}
	s.mu.RUnlock()
	for _, g := range gates {
		g.Close()
	}
}

func (s *ClientStore) snapshotCurrent() bool {
	fp, err := statFingerprint(s.path)
	s.mu.RLock()
	defer s.mu.RUnlock()
	return err == nil && fp.exists && fp == s.lastStat
}

// SyncFromDisk reloads clients.json if changed on disk and applies any grant updates or revocations
// to live GrantGates (outside ClientStore.mu to avoid blocking readers during drain).
func (s *ClientStore) SyncFromDisk() error {
	fp, err := statFingerprint(s.path)
	if err != nil {
		return err
	}
	s.mu.RLock()
	unchanged := fp == s.lastStat && (fp.exists || len(s.records) == 0)
	s.mu.RUnlock()
	if unchanged {
		return nil
	}

	lock, err := acquireLockBounded(s.stateDir, "clients", 5*time.Second)
	if err != nil {
		return err
	}
	raw, readErr := os.ReadFile(s.path)
	fpNow, statErr := statFingerprint(s.path)
	_ = lock.Release()
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return fmt.Errorf("daemon: read clients.json: %w", readErr)
	}
	if statErr != nil {
		return statErr
	}

	var payload clientFilePayload
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("daemon: parse clients.json: %w", err)
		}
	}

	type gateAction struct {
		clientID string
		gate     *host.GrantGate
		revoke   bool
		grants   []string
	}
	var actions []gateAction
	var revokedIDs []string

	s.mu.Lock()
	next := make(map[string]ClientRecord, len(payload.Clients))
	for _, rec := range payload.Clients {
		if rec.Grants == nil {
			rec.Grants = []string{}
		}
		next[rec.ClientID] = rec
		prev, existed := s.records[rec.ClientID]
		gate := s.gates[rec.ClientID]
		if gate == nil {
			gate = s.newGateLocked(rec.ClientID, rec.Grants, rec.Revoked)
			s.gates[rec.ClientID] = gate
			if rec.Revoked {
				revokedIDs = append(revokedIDs, rec.ClientID)
			}
			continue
		}
		if rec.Revoked {
			if !gate.Closed() {
				actions = append(actions, gateAction{clientID: rec.ClientID, gate: gate, revoke: true})
			}
			if !existed || !prev.Revoked {
				revokedIDs = append(revokedIDs, rec.ClientID)
			}
		} else if !existed || prev.GrantGeneration != rec.GrantGeneration || prev.ScopeGeneration != rec.ScopeGeneration || !slices.Equal(prev.Grants, rec.Grants) || !slices.Equal(prev.WorkspaceScopes, rec.WorkspaceScopes) {
			actions = append(actions, gateAction{clientID: rec.ClientID, gate: gate, grants: slices.Clone(rec.Grants)})
		}
	}
	// Any client removed from file is closed immediately and its namespaces retired (Opus O05).
	for id, gate := range s.gates {
		if _, ok := next[id]; !ok {
			if !gate.Closed() {
				actions = append(actions, gateAction{clientID: id, gate: gate, revoke: true})
			}
			revokedIDs = append(revokedIDs, id)
			delete(s.gates, id)
		}
	}
	onRevoke := s.onRevoke
	s.records = next
	s.lastStat = fpNow
	s.mu.Unlock()

	for _, act := range actions {
		if act.revoke {
			act.gate.Close()
		} else {
			act.gate.SetGrants(act.grants)
		}
	}
	if onRevoke != nil {
		for _, id := range revokedIDs {
			onRevoke(id)
		}
	}
	return nil
}

// IsActive reports whether clientID currently exists in the client store and has not been revoked.
func (s *ClientStore) IsActive(clientID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.records[clientID]
	return ok && !rec.Revoked
}

// ActiveClientIDs returns all non-revoked registered client IDs (used on startup to reconcile and
// retire any stale active namespaces left by offline/cross-process revocations, Opus O05).
func (s *ClientStore) ActiveClientIDs() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := make([]string, 0, len(s.records))
	for id, rec := range s.records {
		if !rec.Revoked {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// Register creates a new local daemon client with explicit, non-nil Grants, persists it atomically
// to clients.json, and returns the public view plus the one-time plaintext bearer token.
func (s *ClientStore) Register(opts RegisterOptions) (PublicClientView, string, error) {
	principal := strings.TrimSpace(opts.PrincipalName)
	if n := len(principal); n == 0 || n > 40 {
		return PublicClientView{}, "", errors.New("daemon: principalName must be 1-40 bytes")
	}
	authority, err := host.NormalizeIntentAuthority(opts.IntentAuthority)
	if err != nil {
		return PublicClientView{}, "", err
	}
	grants, err := normalizeGrants(opts.Grants)
	if err != nil {
		return PublicClientView{}, "", err
	}
	scopes, err := normalizeScopes(opts.WorkspaceScopes)
	if err != nil {
		return PublicClientView{}, "", err
	}

	clientID := strings.TrimSpace(opts.ClientID)
	if clientID == "" {
		var rnd [8]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return PublicClientView{}, "", err
		}
		clientID = "cli_" + hex.EncodeToString(rnd[:])
	}
	if !validClientID.MatchString(clientID) {
		return PublicClientView{}, "", fmt.Errorf("daemon: invalid clientId %q", clientID)
	}

	var rawTok [32]byte
	if _, err := rand.Read(rawTok[:]); err != nil {
		return PublicClientView{}, "", err
	}
	token := "lcx_tok_" + base64.RawURLEncoding.EncodeToString(rawTok[:])

	var saltBytes [16]byte
	if _, err := rand.Read(saltBytes[:]); err != nil {
		return PublicClientView{}, "", err
	}
	salt := hex.EncodeToString(saltBytes[:])
	hash := hashToken(salt, token)
	now := time.Now().UTC()

	rec := ClientRecord{
		ClientID:        clientID,
		PrincipalName:   principal,
		TokenSalt:       salt,
		TokenHash:       hash,
		Grants:          grants,
		WorkspaceScopes: scopes,
		IntentAuthority: authority,
		GrantGeneration: 1,
		Revoked:         false,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	if err := s.mutateFile(func(records map[string]ClientRecord) error {
		if _, exists := records[clientID]; exists {
			return fmt.Errorf("daemon: clientId %q already exists", clientID)
		}
		records[clientID] = rec
		return nil
	}); err != nil {
		return PublicClientView{}, "", err
	}
	return rec.Public(), token, nil
}

// Authenticate validates a bearer token in constant time against all persisted client records.
// Revoked clients always fail closed even after daemon crash and restart.
func (s *ClientStore) Authenticate(token string) (*AuthenticatedClient, error) {
	if token == "" {
		return nil, ErrUnauthToken
	}
	if err := s.SyncFromDisk(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	var matched *ClientRecord
	for _, rec := range s.records {
		want, err := hex.DecodeString(rec.TokenHash)
		if err != nil || len(want) != sha256.Size {
			continue
		}
		got := hashTokenBytes(rec.TokenSalt, token)
		if subtle.ConstantTimeCompare(got, want) == 1 {
			cp := rec
			matched = &cp
		}
	}
	if matched == nil {
		return nil, ErrUnauthToken
	}
	if matched.Revoked {
		return nil, ErrClientRevoked
	}
	gate := s.gates[matched.ClientID]
	if gate == nil || gate.Closed() {
		return nil, ErrClientRevoked
	}
	return &AuthenticatedClient{
		ClientID:        matched.ClientID,
		Principal:       host.Principal{Name: matched.PrincipalName},
		IntentAuthority: matched.IntentAuthority,
		WorkspaceScopes: slices.Clone(matched.WorkspaceScopes),
		Gate:            gate,
	}, nil
}

// SetGrants updates a client's explicit non-nil capability grants on disk, advances its grant
// generation, severs older-generation live connections outside GrantGate.mu, and waits until every
// older-generation admitted effect has drained (P2-ENG-03).
func (s *ClientStore) SetGrants(clientID string, grants []string) (uint64, error) {
	norm, err := normalizeGrants(grants)
	if err != nil {
		return 0, err
	}
	var (
		newGen uint64
		gate   *host.GrantGate
	)
	if err := s.mutateFile(func(records map[string]ClientRecord) error {
		rec, ok := records[clientID]
		if !ok {
			return ErrClientNotFound
		}
		if rec.Revoked {
			return ErrClientRevoked
		}
		rec.Grants = norm
		rec.GrantGeneration++
		rec.UpdatedAt = time.Now().UTC()
		newGen = rec.GrantGeneration
		records[clientID] = rec
		return nil
	}); err != nil {
		return 0, err
	}

	s.mu.RLock()
	gate = s.gates[clientID]
	s.mu.RUnlock()
	if gate != nil {
		gate.SetGrants(norm)
		newGen = gate.Generation()
	}
	if s.onAuthorityChange != nil {
		s.onAuthorityChange()
	}
	return newGen, nil
}

// Revoke permanently revokes a client token on disk (surviving daemon crash/restart), immediately
// severs all live connections & streams for that client, and drains in-flight admitted effects.
func (s *ClientStore) Revoke(clientID string) error {
	if err := s.mutateFile(func(records map[string]ClientRecord) error {
		rec, ok := records[clientID]
		if !ok {
			return ErrClientNotFound
		}
		rec.Revoked = true
		rec.Grants = []string{}
		rec.GrantGeneration++
		rec.UpdatedAt = time.Now().UTC()
		records[clientID] = rec
		return nil
	}); err != nil {
		return err
	}

	s.mu.RLock()
	gate := s.gates[clientID]
	onRevoke := s.onRevoke
	s.mu.RUnlock()
	if gate != nil {
		gate.Close()
	}
	if onRevoke != nil {
		onRevoke(clientID)
	}
	if s.onAuthorityChange != nil {
		s.onAuthorityChange()
	}
	return nil
}

// SetWorkspaceScopes replaces the allowed canonical workspace paths / IDs for clientID.
func (s *ClientStore) SetWorkspaceScopes(clientID string, scopes []string) error {
	norm, err := normalizeScopes(scopes)
	if err != nil {
		return err
	}
	err = s.mutateFile(func(records map[string]ClientRecord) error {
		rec, ok := records[clientID]
		if !ok {
			return ErrClientNotFound
		}
		if rec.Revoked {
			return ErrClientRevoked
		}
		if !slices.Equal(rec.WorkspaceScopes, norm) {
			rec.ScopeGeneration++
		}
		rec.WorkspaceScopes = norm
		rec.UpdatedAt = time.Now().UTC()
		records[clientID] = rec
		return nil
	})
	if err != nil {
		return err
	}
	// Scope changes invalidate captured gates. The persistent source grant
	// stays intact: only bindings outside the new scope are revoked.
	if gate := s.Gate(clientID); gate != nil {
		gate.Invalidate()
	}
	if s.onAuthorityChange != nil {
		s.onAuthorityChange()
	}
	return nil
}

// List returns redacted public views of all registered clients sorted by ClientID.
func (s *ClientStore) List() ([]PublicClientView, error) {
	if err := s.SyncFromDisk(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]PublicClientView, 0, len(s.records))
	for _, rec := range s.records {
		out = append(out, rec.Public())
	}
	slices.SortFunc(out, func(a, b PublicClientView) int {
		return strings.Compare(a.ClientID, b.ClientID)
	})
	return out, nil
}

// Gate returns the live GrantGate for clientID, if loaded.
func (s *ClientStore) Gate(clientID string) *host.GrantGate {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.gates[clientID]
}

// Public returns a copy of ClientRecord stripped of token salt and hash.
func (r ClientRecord) Public() PublicClientView {
	return PublicClientView{
		ClientID:        r.ClientID,
		PrincipalName:   r.PrincipalName,
		Grants:          slices.Clone(r.Grants),
		WorkspaceScopes: slices.Clone(r.WorkspaceScopes),
		IntentAuthority: r.IntentAuthority,
		GrantGeneration: r.GrantGeneration,
		Revoked:         r.Revoked,
		CreatedAt:       r.CreatedAt,
		UpdatedAt:       r.UpdatedAt,
	}
}

func (s *ClientStore) newGateLocked(clientID string, grants []string, revoked bool) *host.GrantGate {
	// Never pass nil slice to GrantGate for IPC clients: IPC grants are ALWAYS explicit!
	explicit := slices.Clone(grants)
	if explicit == nil {
		explicit = []string{}
	}
	var onAdvance func(uint64)
	if s.tracker != nil {
		onAdvance = func(newGen uint64) {
			s.tracker.SeverOlderThan(clientID, newGen)
		}
	}
	g := host.NewGrantGate(explicit, onAdvance)
	if revoked {
		g.Close()
	}
	return g
}

func (s *ClientStore) mutateFile(fn func(records map[string]ClientRecord) error) error {
	lock, err := acquireLockBounded(s.stateDir, "clients", 5*time.Second)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Release() }()

	records := map[string]ClientRecord{}
	raw, err := os.ReadFile(s.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("daemon: read clients.json: %w", err)
	}
	if len(raw) > 0 {
		var payload clientFilePayload
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fmt.Errorf("daemon: parse clients.json: %w", err)
		}
		for _, rec := range payload.Clients {
			if rec.Grants == nil {
				rec.Grants = []string{}
			}
			records[rec.ClientID] = rec
		}
	}

	if err := fn(records); err != nil {
		return err
	}

	list := make([]ClientRecord, 0, len(records))
	for _, rec := range records {
		list = append(list, rec)
	}
	slices.SortFunc(list, func(a, b ClientRecord) int {
		return strings.Compare(a.ClientID, b.ClientID)
	})
	encoded, err := json.MarshalIndent(clientFilePayload{Version: 1, Clients: list}, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	if err := writeFileAtomicPrivate(s.path, encoded, 0o600); err != nil {
		return err
	}
	fp, err := statFingerprint(s.path)
	if err != nil {
		return err
	}

	s.mu.Lock()
	for id, rec := range records {
		if _, ok := s.gates[id]; !ok {
			s.gates[id] = s.newGateLocked(id, rec.Grants, rec.Revoked)
		}
	}
	s.records = records
	s.lastStat = fp
	s.mu.Unlock()
	return nil
}

func normalizeGrants(grants []string) ([]string, error) {
	supported := make(map[string]bool)
	for _, c := range hostapi.SupportedCapabilities() {
		supported[c] = true
	}
	// Always non-nil slice so IPC clients NEVER inherit nil=all.
	out := make([]string, 0, len(grants))
	seen := make(map[string]bool, len(grants))
	for _, g := range grants {
		g = strings.TrimSpace(g)
		if g == "" {
			continue
		}
		if !supported[g] {
			return nil, fmt.Errorf("daemon: unknown or unsupported capability %q", g)
		}
		if hostapi.IsEmbeddedOnlyCapability(g) {
			return nil, fmt.Errorf("daemon: capability %q is embedded-only and cannot be granted to IPC clients", g)
		}
		if !seen[g] {
			seen[g] = true
			out = append(out, g)
		}
	}
	slices.Sort(out)
	return out, nil
}

func normalizeScopes(scopes []string) ([]string, error) {
	out := make([]string, 0, len(scopes))
	seen := make(map[string]bool, len(scopes))
	for _, raw := range scopes {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if s != "*" && !strings.HasPrefix(s, "ws_") {
			abs, err := filepath.Abs(s)
			if err != nil {
				return nil, fmt.Errorf("daemon: workspace scope %q: %w", s, err)
			}
			if resolved, err := filepath.EvalSymlinks(abs); err == nil {
				abs = resolved
			}
			s = filepath.Clean(abs)
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("daemon: at least one workspace scope is required (e.g. canonical path, workspaceId, or '*')")
	}
	slices.Sort(out)
	return out, nil
}

func hashToken(salt, token string) string {
	return hex.EncodeToString(hashTokenBytes(salt, token))
}

func hashTokenBytes(salt, token string) []byte {
	h := sha256.New()
	h.Write([]byte(salt))
	h.Write([]byte(":"))
	h.Write([]byte(token))
	return h.Sum(nil)
}

func statFingerprint(path string) (fileFingerprint, error) {
	fi, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return fileFingerprint{exists: false}, nil
	}
	if err != nil {
		return fileFingerprint{}, err
	}
	return fileFingerprint{
		exists:  true,
		modUnix: fi.ModTime().UnixNano(),
		size:    fi.Size(),
	}, nil
}

func acquireLockBounded(dir, id string, timeout time.Duration) (*runlock.Lock, error) {
	deadline := time.Now().Add(timeout)
	for {
		lock, err := runlock.TryAcquire(dir, id)
		if err == nil {
			return lock, nil
		}
		if !errors.Is(err, runlock.ErrHeld) || time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func ensurePrivateDir(dir string) error {
	if fi, err := os.Lstat(dir); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("daemon: directory %q must not be a symlink", dir)
		}
		if !fi.IsDir() {
			return fmt.Errorf("daemon: %q exists and is not a directory", dir)
		}
		if fi.Mode().Perm()&0o077 != 0 {
			if err := os.Chmod(dir, 0o700); err != nil {
				return fmt.Errorf("daemon: chmod 0700 %q: %w", dir, err)
			}
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("daemon: mkdir %q: %w", dir, err)
	}
	return os.Chmod(dir, 0o700)
}

func writeFileAtomicPrivate(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := ensurePrivateDir(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
