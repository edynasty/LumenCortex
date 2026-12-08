package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

const catalogVersion = 1

// catalogPath is where one server's catalog lives: <stateDir>/<workspace key>/<server id>.json.
func (r *Registry) catalogPath(key string, cfg Config) string {
	r.stateMu.RLock()
	dir := r.stateDir
	r.stateMu.RUnlock()
	if dir == "" {
		return ""
	}
	workspace := key
	if index := lastIndexByte(key, 0); index >= 0 {
		workspace = key[:index]
	}
	digest := sha256.Sum256([]byte(workspace))
	return filepath.Join(dir, hex.EncodeToString(digest[:])[:16], cfg.ID+".json")
}

func lastIndexByte(value string, b byte) int {
	for i := len(value) - 1; i >= 0; i-- {
		if value[i] == b {
			return i
		}
	}
	return -1
}

// loadCatalog reads the catalog a previous start recorded, when its fingerprint still matches the
// definition in scope. Serialized with catalogDiskMu so readers never observe half-committed,
// half-rerecorded, or concurrently forgotten state.
func (r *Registry) loadCatalog(key string, cfg Config, scope string) ([]Tool, bool) {
	r.catalogDiskMu.Lock()
	defer r.catalogDiskMu.Unlock()
	path := r.catalogPath(key, cfg)
	if path == "" {
		return nil, false
	}
	file, ok := readCatalogFile(path)
	if !ok || file.ServerID != cfg.ID || file.Fingerprint != catalogFingerprint(cfg, scope) {
		return nil, false
	}
	return file.Tools, len(file.Tools) > 0
}

// stagedCatalogFile holds a private, fully written temporary catalog file ready for atomic Rename
// inside the persistence commit boundary (or marks an empty-catalog deletion for os.Remove).
type stagedCatalogFile struct {
	path        string
	tmpPath     string
	fingerprint string
	empty       bool
}

func (st *stagedCatalogFile) cleanup() {
	if st != nil && st.tmpPath != "" {
		_ = os.Remove(st.tmpPath)
		st.tmpPath = ""
	}
}

// stageCatalog prepares a private temp file (or empty deletion intent) completely outside r.mu,
// s.mu, and r.catalogDiskMu so slow encoding/disk I/O never blocks authority transitions while
// keeping final publication strictly serialized inside commitStagedCatalogLocked.
func (r *Registry) stageCatalog(key string, cfg Config, scope string, tools []Tool) (*stagedCatalogFile, error) {
	fp := catalogFingerprint(cfg, scope)
	path := r.catalogPath(key, cfg)
	if path == "" {
		return &stagedCatalogFile{fingerprint: fp}, nil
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

// commitStagedCatalogLocked executes the final atomic publication (Rename or Remove) of a staged
// catalog file. Caller holds r.catalogDiskMu (and in flushCatalogPersistence, r.mu -> s.mu ->
// r.catalogDiskMu) so final publication is atomic with authority verification.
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

// removeCatalogIfFingerprintLocked removes path only when it holds a catalog recorded for the
// exact (serverID, fingerprint), preventing retired tools from resurrecting after an authoritative
// empty catalog without risking another scope's or configuration's cache. Caller holds r.catalogDiskMu.
func (r *Registry) removeCatalogIfFingerprintLocked(path, serverID, fingerprint string) {
	if path == "" {
		return
	}
	file, ok := readCatalogFile(path)
	if !ok || file.ServerID != serverID || file.Fingerprint != fingerprint {
		return
	}
	_ = os.Remove(path)
}

// saveCatalog persists a tool list (or removes any stale persisted catalog when tools is empty)
// and returns any filesystem or encoding error so callers can surface durable persistence failures
// without silently treating an unpersisted update as durable.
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

// rerecordCatalogs moves the catalogs recorded for before, in every workspace, to after's fingerprint
// when the host's edit through the registry changed only what the fingerprint covers beyond the spawn
// (a project entry's exposure): the tool list a start reported is still the server's, and the host
// chose the new exposure. A catalog recorded for any other definition — one a file edit outside the
// registry produced, or an older spawn — is left as it is. scope "" is the project file, as in
// scopeLocked. The caller holds r.mu, so no other edit of the entry interleaves.
func (r *Registry) rerecordCatalogs(before, after Config, scope string) {
	if scope == "" {
		scope = ScopeProject
	}
	from, to := catalogFingerprint(before, scope), catalogFingerprint(after, scope)
	if from == to || catalogFingerprint(before, ScopeGlobal) != catalogFingerprint(after, ScopeGlobal) {
		return
	}
	r.catalogDiskMu.Lock()
	defer r.catalogDiskMu.Unlock()
	for _, path := range r.recordedCatalogPaths(after.ID) {
		file, ok := readCatalogFile(path)
		if !ok || file.ServerID != after.ID || file.Fingerprint != from {
			continue
		}
		file.Fingerprint = to
		_ = writeCatalogFile(path, file)
	}
}

// forgetCatalogsFor removes only the recorded catalogs whose fingerprint matches (cfg, scope),
// preserving catalogs recorded for a different scope shadowing the same server id (MCP-002).
// The caller holds r.mu, so no edit of the entry interleaves.
func (r *Registry) forgetCatalogsFor(cfg Config, scope string) {
	if scope == "" {
		scope = ScopeProject
	}
	want := catalogFingerprint(cfg, scope)
	r.catalogDiskMu.Lock()
	defer r.catalogDiskMu.Unlock()
	for _, path := range r.recordedCatalogPaths(cfg.ID) {
		file, ok := readCatalogFile(path)
		if !ok || file.ServerID != cfg.ID || file.Fingerprint != want {
			continue
		}
		_ = os.Remove(path)
	}
}

// recordedCatalogPaths lists the catalog files of a server id in every workspace, none without a state
// directory.
func (r *Registry) recordedCatalogPaths(id string) []string {
	r.stateMu.RLock()
	dir := r.stateDir
	r.stateMu.RUnlock()
	if dir == "" || !serverIDPattern.MatchString(id) {
		return nil
	}
	// A server id matches [A-Za-z0-9._-], so it is a literal in the pattern.
	paths, _ := filepath.Glob(filepath.Join(dir, "*", id+".json"))
	return paths
}

// readCatalogFile reads one recorded catalog within the runtime's bounds.
func readCatalogFile(path string) (catalogFile, bool) {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) > MaxCatalogBytes {
		return catalogFile{}, false
	}
	var file catalogFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return catalogFile{}, false
	}
	if file.Version != catalogVersion || len(file.Tools) > MaxTools {
		return catalogFile{}, false
	}
	return file, true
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
