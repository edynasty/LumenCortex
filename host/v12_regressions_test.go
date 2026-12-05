package host

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

func openRawSQLite(t *testing.T, stateDir string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite3", filepath.Join(stateDir, "lumencortex.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// V12-01: Concurrent runtime.UpdateSessionUI (delegation) and host session.presentation.patch /
// session.updateUi must apply atomic JSON merge patches in SQLite so neither path loses the
// other's disjoint fields, resurrects cleared fields, or clobbers unknown keys under $.ui.
func TestV12_01_ConcurrentSessionUIAndPresentationPatchAtomicity(t *testing.T) {
	f := newLinearFixture(t)
	ctx := context.Background()
	sid := f.session("v12-01")

	db := openRawSQLite(t, f.engine.StateInfo().Path)
	if _, err := db.ExecContext(ctx, `UPDATE sessions SET metadata_json = ? WHERE id = ?`,
		`{"ui":{"customKey":"preserve-me","title":"seed"},"other":"keep"}`, sid); err != nil {
		t.Fatal(err)
	}

	scope := hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: sid}
	var wg sync.WaitGroup
	errs := make(chan error, 96)
	for i := range 20 {
		wg.Add(3)
		go func(n int) {
			defer wg.Done()
			del := "isolated"
			if _, err := f.engine.UpdateSessionUI(ctx, sid, runtime.SessionUIPatch{Delegation: &del}); err != nil {
				errs <- fmt.Errorf("engine.UpdateSessionUI %d: %w", n, err)
			}
		}(i)
		go func(n int) {
			defer wg.Done()
			title := fmt.Sprintf("title-%d", n)
			pinned := true
			archived := false
			if _, err := f.h.Call(ctx, hostapi.MethodPatchPresentation, mustJSON(t, hostapi.UpdateSessionUIRequest{
				Scope:    scope,
				Title:    &title,
				Pinned:   &pinned,
				Archived: &archived,
			})); err != nil {
				errs <- fmt.Errorf("patchPresentation %d: %w", n, err)
			}
		}(i)
		go func(n int) {
			defer wg.Done()
			pinned := true
			if _, err := f.h.Call(ctx, hostapi.MethodUpdateSessionUI, mustJSON(t, hostapi.UpdateSessionUIRequest{
				Scope:  scope,
				Pinned: &pinned,
			})); err != nil {
				errs <- fmt.Errorf("updateUi %d: %w", n, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	var metaRaw string
	if err := db.QueryRowContext(ctx, `SELECT metadata_json FROM sessions WHERE id = ?`, sid).Scan(&metaRaw); err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(metaRaw), &meta); err != nil {
		t.Fatal(err)
	}
	if meta["other"] != "keep" {
		t.Fatalf("top-level non-ui key lost: %s", metaRaw)
	}
	uiObj, ok := meta["ui"].(map[string]any)
	if !ok {
		t.Fatalf("missing ui object: %s", metaRaw)
	}
	if uiObj["customKey"] != "preserve-me" {
		t.Fatalf("unknown $.ui key lost: %s", metaRaw)
	}
	if uiObj["delegation"] != "isolated" {
		t.Fatalf("delegation lost under concurrent presentation patch: %s", metaRaw)
	}
	if uiObj["pinned"] != true {
		t.Fatalf("pinned lost under concurrent updateUi: %s", metaRaw)
	}
	if title, _ := uiObj["title"].(string); !strings.HasPrefix(title, "title-") {
		t.Fatalf("title clobbered: %s", metaRaw)
	}

	// Clearing delegation to "none" while presentation.patch updates title must NEVER resurrect
	// delegation.
	none := "none"
	if _, err := f.engine.UpdateSessionUI(ctx, sid, runtime.SessionUIPatch{Delegation: &none}); err != nil {
		t.Fatal(err)
	}
	finalTitle := "final-title"
	if _, err := f.h.Call(ctx, hostapi.MethodPatchPresentation, mustJSON(t, hostapi.UpdateSessionUIRequest{
		Scope: scope,
		Title: &finalTitle,
	})); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT metadata_json FROM sessions WHERE id = ?`, sid).Scan(&metaRaw); err != nil {
		t.Fatal(err)
	}
	meta = nil
	if err := json.Unmarshal([]byte(metaRaw), &meta); err != nil {
		t.Fatal(err)
	}
	uiObj = meta["ui"].(map[string]any)
	if _, exists := uiObj["delegation"]; exists {
		t.Fatalf("cleared delegation was resurrected: %s", metaRaw)
	}
	if uiObj["title"] != "final-title" || uiObj["customKey"] != "preserve-me" {
		t.Fatalf("unexpected ui after clear+patch: %s", metaRaw)
	}

	// On a fresh session with no unknown keys, clearing all known fields removes empty "ui".
	sid2 := f.session("v12-01-empty-ui")
	scope2 := hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: sid2}
	t1 := "temp"
	p1 := true
	if _, err := f.h.Call(ctx, hostapi.MethodUpdateSessionUI, mustJSON(t, hostapi.UpdateSessionUIRequest{
		Scope: scope2, Title: &t1, Pinned: &p1,
	})); err != nil {
		t.Fatal(err)
	}
	emptyTitle := ""
	p0 := false
	if _, err := f.h.Call(ctx, hostapi.MethodUpdateSessionUI, mustJSON(t, hostapi.UpdateSessionUIRequest{
		Scope: scope2, Title: &emptyTitle, Pinned: &p0,
	})); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT metadata_json FROM sessions WHERE id = ?`, sid2).Scan(&metaRaw); err != nil {
		t.Fatal(err)
	}
	meta = nil
	if err := json.Unmarshal([]byte(metaRaw), &meta); err != nil {
		t.Fatal(err)
	}
	if _, exists := meta["ui"]; exists {
		t.Fatalf("empty ui object was not removed: %s", metaRaw)
	}
}

// V12-03: metadata_json='null' normalizes cleanly to '{}', while non-object roots ('[]', '123')
// fail explicitly with ErrInvalidMetadataValue rather than reporting false success.
func TestV12_03_MetadataRootNullAndNonObjectHandling(t *testing.T) {
	f := newLinearFixture(t)
	ctx := context.Background()
	db := openRawSQLite(t, f.engine.StateInfo().Path)

	sidNull := f.session("root-null")
	if _, err := db.ExecContext(ctx, `UPDATE sessions SET metadata_json = 'null' WHERE id = ?`, sidNull); err != nil {
		t.Fatal(err)
	}
	title := "recovered-from-null"
	if err := f.engine.PatchHostPresentation(ctx, sidNull, &title, nil, nil); err != nil {
		t.Fatalf("PatchHostPresentation on root null failed: %v", err)
	}
	_, info, err := f.engine.Session(ctx, sidNull)
	if err != nil || sessionRow(info).Session.Title != title {
		t.Fatalf("after root-null patch: title=%q err=%v", sessionRow(info).Session.Title, err)
	}

	for _, bad := range []string{`[]`, `123`, `"scalar"`} {
		sidBad := f.session("root-bad-" + bad)
		if _, err := db.ExecContext(ctx, `UPDATE sessions SET metadata_json = ? WHERE id = ?`, bad, sidBad); err != nil {
			t.Fatal(err)
		}
		err := f.engine.PatchHostPresentation(ctx, sidBad, &title, nil, nil)
		if !errors.Is(err, session.ErrInvalidMetadataValue) {
			t.Fatalf("PatchHostPresentation on root %s: got %v, want ErrInvalidMetadataValue", bad, err)
		}
		_, err = f.engine.UpdateSessionUI(ctx, sidBad, runtime.SessionUIPatch{Title: &title})
		if !errors.Is(err, session.ErrInvalidMetadataValue) {
			t.Fatalf("UpdateSessionUI on root %s: got %v, want ErrInvalidMetadataValue", bad, err)
		}
	}
}

// V12-05: v1.0 execution.start never leaks raw refusal detail when CapStartRefusals is absent, and
// execution.startIntent refuses cleanly without starting a Run when CapStartRefusals is revoked.
func TestV12_05_RefusalCapabilityInvariants(t *testing.T) {
	f := newLinearFixture(t)
	ctx := context.Background()
	sid := f.session("v12-05")
	scope := hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: sid}

	// Revoke CapStartRefusals on Embedded and request it via startIntent.
	f.h.SetGrants(allBut(hostapi.CapStartRefusals))
	req := mustJSON(t, hostapi.StartIntentRequest{
		Scope:                scope,
		CommandID:            "v12-05-intent",
		Mode:                 hostapi.ModeNonInteractive,
		Policy:               hostapi.PolicyReadOnly,
		Delegation:           "none",
		RequiredCapabilities: []string{hostapi.CapStartRefusals},
	})
	if _, err := f.h.Call(ctx, hostapi.MethodStartIntent, req); err == nil {
		t.Fatal("startIntent succeeded after CapStartRefusals was revoked")
	}
	id, err := f.engine.RunIdentity(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if id.RunID != "" || f.provider.calls.Load() != 0 {
		t.Fatalf("refused startIntent started a run: id=%+v calls=%d", id, f.provider.calls.Load())
	}

	// v1.0 execution.start with unknown agent must NOT emit v1.2 StartRefusalDetails.
	f.h.SetGrants(nil)
	startReq := mustJSON(t, hostapi.StartExecutionRequest{
		Scope:            scope,
		CommandNamespace: f.h.facade.receipts.current(),
		CommandID:        "v12-05-v10-start",
		AgentID:          "no-such-agent",
		Policy:           hostapi.PolicyReadOnly,
	})
	_, err = f.h.Call(ctx, hostapi.MethodStartExecution, startReq)
	he, ok := hostapi.AsError(err)
	if !ok || he.Code != hostapi.CodeInvalidArgument || len(he.Details) != 0 {
		t.Fatalf("v1.0 execution.start refusal leaked details or wrong code: %+v", he)
	}
}

// V12-07: Under daemon IPC (AllowEmbeddedLegacy=false), fenced/deleted sessions must be refused
// uniformly across session.get, session.updateUi, session.rows.get, session.presentation.patch,
// events.query, and events.history.
func TestV12_07_IPCFencedSessionRefused(t *testing.T) {
	f := newLinearFixture(t)
	ctx := context.Background()
	sid := f.session("v12-07-fenced")

	if _, err := f.engine.DeleteHostSession(ctx, sid, runtime.WorktreeCleanup{}, nil); err != nil {
		t.Fatal(err)
	}

	gate := NewGrantGate(hostapi.SupportedCapabilities(), nil)
	cc := &CallContext{
		ClientID:            "ipc-fenced",
		Principal:           Principal{Name: "ipc"},
		Gate:                gate,
		AllowEmbeddedLegacy: false,
		TransportKind:       hostapi.TransportDaemon,
		HostAPIMinor:        2,
		StrictGrantErrors:   true,
	}
	scope := hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: sid}
	title := "should-not-write"
	calls := []struct {
		method string
		body   json.RawMessage
	}{
		{hostapi.MethodGetSession, mustJSON(t, hostapi.GetSessionRequest{Scope: scope})},
		{hostapi.MethodUpdateSessionUI, mustJSON(t, hostapi.UpdateSessionUIRequest{Scope: scope, Title: &title})},
		{hostapi.MethodGetSessionRow, mustJSON(t, hostapi.GetSessionRequest{Scope: scope})},
		{hostapi.MethodPatchPresentation, mustJSON(t, hostapi.UpdateSessionUIRequest{Scope: scope, Title: &title})},
		{hostapi.MethodEventsHistory, mustJSON(t, hostapi.EventsHistoryRequest{Scope: scope})},
	}
	nsFenced, err := f.engine.EnsureActiveHostNamespace(ctx, cc.ClientID, f.h.WorkspaceID())
	if err != nil {
		t.Fatal(err)
	}
	for i, tc := range calls {
		cc.CommandMeta = &hostapi.IPCCommandMeta{CommandNamespace: nsFenced.Namespace, CommandID: fmt.Sprintf("fenced-%d", i)}
		_, err := f.h.facade.Call(ctx, cc, tc.method, tc.body)
		code := hostapi.CodeOf(err)
		if err == nil || (code != hostapi.CodeNotFound && code != hostapi.CodePermissionDenied) {
			t.Fatalf("IPC %s on fenced session: err=%v (code=%q), want NOT_FOUND or PERMISSION_DENIED", tc.method, err, code)
		}
	}
}

type funcCredResolver func(name string) (string, error)

func (f funcCredResolver) Resolve(name string) (string, error) { return f(name) }

// V12-09: Unset {env:NAME}, nil secret resolver, and empty secret value all wrap
// config.ErrCredentialNotFound so refusal classification surfaces credential_missing cleanly.
func TestV12_09_CredentialNotFoundWrapping(t *testing.T) {
	t.Setenv("LCX_V12_09_UNSET", "")
	mEnv := config.ResolvedModel{ProviderID: "test", ModelID: "m", APIKeyRef: "{env:LCX_V12_09_UNSET}"}
	if _, err := mEnv.ResolveAPIKey(nil); !errors.Is(err, config.ErrCredentialNotFound) {
		t.Fatalf("unset env credential: got %v, want ErrCredentialNotFound", err)
	}
	mSec := config.ResolvedModel{ProviderID: "test", ModelID: "m", APIKeyRef: "{secret:v12-09-key}"}
	if _, err := mSec.ResolveAPIKey(nil); !errors.Is(err, config.ErrCredentialNotFound) {
		t.Fatalf("nil secret resolver: got %v, want ErrCredentialNotFound", err)
	}
	if _, err := mSec.ResolveAPIKey(funcCredResolver(func(string) (string, error) { return "", nil })); !errors.Is(err, config.ErrCredentialNotFound) {
		t.Fatalf("empty secret value: got %v, want ErrCredentialNotFound", err)
	}
}

// V12-10: consumerID rejects path traversal, credential-bearing URLs/user@host strings, and
// SCP-style git specs while preserving legitimate model IDs and git branch names.
func TestV12_10_ConsumerIDSanitization(t *testing.T) {
	rejected := []string{
		"../etc/passwd",
		"foo/../bar",
		"https://user:pass@github.com/org/repo",
		"user:secret@host",
		"git@github.com:org/repo.git",
		"alice@example.com:path/to/repo",
		"/absolute/path",
		`C:\windows\path`,
		"line1\nline2",
	}
	for _, raw := range rejected {
		if got := consumerID(raw); got != "" {
			t.Errorf("consumerID(%q) = %q, want empty (redacted)", raw, got)
		}
	}
	allowed := []string{
		"deepseek-v4.1:flash",
		"openai/gpt-5.4",
		"feat/core-host-daemon-p2",
		"release/v1.3.0-rc1",
		"main",
	}
	for _, raw := range allowed {
		if got := consumerID(raw); got != raw {
			t.Errorf("consumerID(%q) = %q, want preserved", raw, got)
		}
	}
}
