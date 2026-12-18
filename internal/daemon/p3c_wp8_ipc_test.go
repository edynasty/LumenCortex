//go:build darwin || linux

package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

type wp8IPCQuery struct {
	method       string
	grants       []string // exact conjunction; the first entry is the new primary grant
	scopeSession bool
	params       string // additional request fields, including initial comma when nonempty
}

var wp8IPCQueries = []wp8IPCQuery{
	{"subagents.tree.detail", []string{"agents.subagents.detail.v1", "sessions.read.v1", "agents.subagents.read.v1"}, true, ""},
	{"plugins.catalog.inspect", []string{"plugins.catalog.detail.v1", "plugins.catalog.v1"}, false, ""},
	{"files.readScoped", []string{"files.read.scoped.v1", "sessions.read.v1", "files.read.v1"}, true, `,"path":"wp8.txt"`},
	{"checks.sessionDetail", []string{"checks.session.detail.v1", "sessions.read.v1", "checks.session.read.v1"}, true, ""},
	{"task.contextView", []string{"tasks.context.read.v1", "sessions.read.v1", "tasks.view.read.v1"}, true, ""},
	{"events.history.search", []string{"events.session.search.v1", "sessions.read.v1", "events.session.history.v1"}, true, `,"search":"fixture needle"`},
	{"workspace.storageHealth", []string{"workspace.storage.health.v1", "workspace.describe.v1"}, false, ""},
	{"hub.view", []string{"hub.view.read.v1", "sessions.read.v1", "agents.subagents.read.v1", "tasks.view.read.v1"}, true, ""},
	{"hub.messages", []string{"hub.messages.read.v1", "sessions.read.v1"}, true, ""},
	{"files.inventory", []string{"files.inventory.read.v1"}, false, `,"operation":"list"`},
	{"files.revision", []string{"files.revision.read.v1", "files.read.v1"}, false, `,"path":"wp8.txt"`},
	{"files.editDiff", []string{"files.edit-diff.read.v1", "files.read.v1"}, false, `,"path":"wp8.txt"`},
	{"git.status", []string{"git.status.read.v1"}, false, ""},
	{"git.patch", []string{"git.patch.read.v1", "files.read.v1"}, false, `,"staged":true`},
	{"worktrees.inspect", []string{"worktrees.inspect.v1", "sessions.read.v1", "files.read.v1"}, true, `,"kind":"runtime"`},
	{"skills.list", []string{"skills.catalog.read.v1"}, false, ""},
	{"skills.content", []string{"skills.content.read.v1", "skills.catalog.read.v1"}, false, `,"catalogScope":"effective","skillScope":"global","source":"lumencortex","id":"wp8-fixture","basis":"0000000000000000000000000000000000000000000000000000000000000000"`},
}

func wp8IPCParams(workspace, session, extra string) string {
	s := fmt.Sprintf(`"workspaceId":%q`, workspace)
	if session != "" {
		s += fmt.Sprintf(`,"sessionId":%q`, session)
	}
	return `{"scope":{` + s + `}` + extra + `}`
}

type wp8Wire struct {
	code   hostapi.Code
	raw    []byte
	result json.RawMessage
}

func wp8IPCPost(t *testing.T, h *ipcTestHarness, token, method, version, params, command string) wp8Wire {
	t.Helper()
	route := "/host/v1/rpc/" + method
	if method == hostapi.MethodHandshake {
		route = "/host/handshake"
	}
	body := `{"params":` + params + command + `}`
	req, err := http.NewRequest(http.MethodPost, "http://"+ExpectedIPCHost+route, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Close = true // Version is pinned for a physical connection.
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(hostapi.IPCHostAPIVersionHeader, version)
	res, err := h.httpCli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		var hostErr hostapi.Error
		if err := json.Unmarshal(raw, &hostErr); err != nil || hostErr.Code == "" {
			t.Fatalf("expected Host error: HTTP %d: %s: %v", res.StatusCode, raw, err)
		}
		var outer map[string]json.RawMessage
		if err := json.Unmarshal(raw, &outer); err != nil || outer["result"] != nil || outer["receipt"] != nil {
			t.Fatalf("denial unexpectedly emitted an RPC result or receipt: %s", raw)
		}
		return wp8Wire{code: hostErr.Code, raw: raw}
	}
	var env hostapi.IPCResponse
	if err := json.Unmarshal(raw, &env); err != nil || env.Receipt != nil || len(env.Result) == 0 || bytes.Equal(env.Result, []byte("null")) {
		t.Fatalf("invalid read-only response/receipt: %s: %v", raw, err)
	}
	return wp8Wire{raw: raw, result: env.Result}
}

func wp8RequireCode(t *testing.T, got wp8Wire, want hostapi.Code) {
	t.Helper()
	if got.code != want {
		t.Fatalf("code %q, want %q: %s", got.code, want, got.raw)
	}
}

func wp8IPCClient(t *testing.T, h *ipcTestHarness, grants []string) string {
	t.Helper()
	_, token, err := h.clients.Register(RegisterOptions{
		PrincipalName: "wp8-fixture", Grants: grants, WorkspaceScopes: []string{h.facade.WorkspaceID()},
	})
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// A logical digest includes schema and every row (including worker_messages and event rows)
// in a single read transaction. Physical WAL/checkpoint changes are not row mutations.
func wp8IPCDatabaseDigest(t *testing.T, ctx context.Context, db *sql.DB) [32]byte {
	t.Helper()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	type table struct{ name, schema string }
	var tables []table
	idx, err := tx.QueryContext(ctx, "SELECT name, coalesce(sql, '') FROM sqlite_schema WHERE type = 'table' ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	for idx.Next() {
		var x table
		if err := idx.Scan(&x.name, &x.schema); err != nil {
			idx.Close()
			t.Fatal(err)
		}
		tables = append(tables, x)
	}
	if err := idx.Err(); err != nil {
		idx.Close()
		t.Fatal(err)
	}
	if err := idx.Close(); err != nil {
		t.Fatal(err)
	}
	if len(tables) == 0 {
		t.Fatal("empty Workspace Store fixture")
	}
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, table := range tables {
		if err := enc.Encode([]string{table.name, table.schema}); err != nil {
			t.Fatal(err)
		}
		rows, err := tx.QueryContext(ctx, `SELECT * FROM "`+strings.ReplaceAll(table.name, `"`, `""`)+`"`)
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			rows.Close()
			t.Fatal(err)
		}
		values, args := make([]any, len(columns)), make([]any, len(columns))
		for i := range values {
			args[i] = &values[i]
		}
		var records []string
		for rows.Next() {
			if err := rows.Scan(args...); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			raw, err := json.Marshal(values)
			if err != nil {
				rows.Close()
				t.Fatal(err)
			}
			records = append(records, string(raw))
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
		slices.Sort(records)
		if err := enc.Encode(records); err != nil {
			t.Fatal(err)
		}
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

func wp8IPCFixture(t *testing.T) (*ipcTestHarness, string, *sql.DB) {
	t.Helper()
	h := newIPCTestHarness(t, nil)
	doc := fmt.Sprintf(`{"trustedWorkspaces":[%q],"model":"test/m0","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"m0":{"modelID":"m0"}}}}}`, h.wsDir)
	if err := os.WriteFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "lumencortex", config.FileName), []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-b", "main"}, {"add", "wp8.txt"}} {
		if err := os.WriteFile(filepath.Join(h.wsDir, "wp8.txt"), []byte("sealed fixture text\n"), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("git", args...)
		cmd.Dir = h.wsDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture git %v: %v: %s", args, err, out)
		}
	}
	session, err := h.engine.NewSession(context.Background(), runtime.SessionOptions{Goal: "Ordinary WP8 fixture"})
	if err != nil {
		t.Fatal(err)
	}
	path := (&url.URL{Scheme: "file", Path: filepath.Join(h.engine.StateInfo().Path, "lumencortex.db"), RawQuery: "mode=ro&_busy_timeout=5000"}).String()
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return h, session.ID, db
}

func TestWP8DaemonIPCAdmissionOrder(t *testing.T) {
	h, session, db := wp8IPCFixture(t)
	ws := h.facade.WorkspaceID()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for _, query := range wp8IPCQueries {
		t.Run(query.method, func(t *testing.T) {
			granted := wp8IPCClient(t, h, query.grants)
			denyToken := wp8IPCClient(t, h, query.grants[1:])
			wantSession := ""
			if query.scopeSession {
				wantSession = session
			}
			missingWS, missingSession := "ws_wp8_unopened", "wp8-no-session"
			if !query.scopeSession {
				missingSession = ""
			}
			positiveScope := wp8IPCParams(ws, wantSession, query.params)
			absentScope := wp8IPCParams(missingWS, missingSession, query.params)
			// Known older-version handshake excludes the new capability, even when granted.
			handshake := wp8IPCPost(t, h, granted, hostapi.MethodHandshake, "1.4", `{"hostApi":"1.4","clientName":"fixture"}`, "")
			wp8RequireCode(t, handshake, "")
			var hs hostapi.HandshakeResponse
			if err := json.Unmarshal(handshake.result, &hs); err != nil || hs.HostAPI != "1.4" || hs.WireProtocol != "1.0" {
				t.Fatalf("unexpected legacy handshake: %s: %v", handshake.result, err)
			}
			for _, capability := range hs.Capabilities {
				if capability.Name == query.grants[0] {
					t.Fatal("1.4 handshake listed new WP8 capability")
				}
			}
			// The first legacy handshake may create a namespace. Neither a query nor
			// its refusal may change the store after that independent operation.
			before := wp8IPCDatabaseDigest(t, ctx, db)
			legacyA := wp8IPCPost(t, h, granted, query.method, "1.4", positiveScope, "")
			legacyB := wp8IPCPost(t, h, granted, query.method, "1.4", absentScope, "")
			wp8RequireCode(t, legacyA, hostapi.CodeNotSupported)
			wp8RequireCode(t, legacyB, hostapi.CodeNotSupported)
			if !bytes.Equal(legacyA.raw, legacyB.raw) {
				t.Fatal("different version refusal for an unavailable workspace/session")
			}

			for _, field := range []string{`,"fixtureUnknown":true`, `,"scope":null`, `,"scope":{}`} {
				for _, target := range []struct{ workspace, session string }{{ws, wantSession}, {missingWS, missingSession}} {
					malformed := wp8IPCParams(target.workspace, target.session, query.params+field)
					wp8RequireCode(t, wp8IPCPost(t, h, denyToken, query.method, "1.5", malformed, ""), hostapi.CodeInvalidArgument)
				}
			}
			denyA := wp8IPCPost(t, h, denyToken, query.method, "1.5", positiveScope, "")
			denyB := wp8IPCPost(t, h, denyToken, query.method, "1.5", absentScope, "")
			wp8RequireCode(t, denyA, hostapi.CodePermissionDenied)
			wp8RequireCode(t, denyB, hostapi.CodePermissionDenied)
			if !bytes.Equal(denyA.raw, denyB.raw) {
				t.Fatal("different grant refusal for an unavailable workspace/session")
			}
			for i := 1; i < len(query.grants); i++ {
				caps := slices.Delete(slices.Clone(query.grants), i, i+1)
				token := wp8IPCClient(t, h, caps)
				wp8RequireCode(t, wp8IPCPost(t, h, token, query.method, "1.5", positiveScope, ""), hostapi.CodePermissionDenied)
			}
			if after := wp8IPCDatabaseDigest(t, ctx, db); before != after {
				t.Fatalf("admission changed DB contents: %x -> %x", before, after)
			}
		})
	}
}

func TestWP8DaemonIPCOrdinaryReads(t *testing.T) {
	h, sessionID, db := wp8IPCFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ws := h.facade.WorkspaceID()
	rev, err := h.engine.FileRevision(ctx, "wp8.txt")
	if err != nil || rev == "" {
		t.Fatalf("fixture revision: %s: %v", rev, err)
	}
	principal, err := runtime.FormatHostWritePrincipal("daemon", "wp8-author", "wp8-author")
	if err != nil {
		t.Fatal(err)
	}
	edit, err := h.engine.WriteWorkspaceFileCAS(ctx, runtime.WriteWorkspaceFileRequest{Principal: principal, Path: "wp8.txt", ExpectedRevision: rev, Content: "changed fixture text\n"})
	if err != nil {
		t.Fatal(err)
	}
	if !edit.Changed {
		t.Fatal("fixture edit did not produce history")
	}
	if err := h.engine.SaveSkill("project", "demo", "# Demo\n\nSample content\n"); err != nil {
		t.Fatal(err)
	}
	for _, q := range wp8IPCQueries {
		t.Run(q.method, func(t *testing.T) {
			token := wp8IPCClient(t, h, q.grants)
			session := ""
			if q.scopeSession {
				session = sessionID
			}
			params := q.params
			if q.method == "files.editDiff" {
				params = fmt.Sprintf(`,"path":"wp8.txt","beforeRev":%q,"afterRev":%q`, rev, edit.Revision)
			}
			if q.method == "skills.content" {
				raw := wp8IPCPost(t, h, token, "skills.list", "1.5", wp8IPCParams(ws, "", `,"catalogScope":"project"`), "")
				wp8RequireCode(t, raw, "")
				var list struct{ Basis string }
				if err := json.Unmarshal(raw.result, &list); err != nil || list.Basis == "" {
					t.Fatalf("missing skill selection basis: %s: %v", raw.result, err)
				}
				params = fmt.Sprintf(`,"catalogScope":"project","skillScope":"project","source":"lumencortex","id":"demo","basis":%q`, list.Basis)
			}
			before := wp8IPCDatabaseDigest(t, ctx, db)
			maxAgents := h.engine.StorageHealthSnapshot().Budget.MaxAgents
			got := wp8IPCPost(t, h, token, q.method, "1.5", wp8IPCParams(ws, session, params), "")
			wp8RequireCode(t, got, "")
			for _, private := range []string{h.wsDir, h.engine.StateInfo().Path} {
				if bytes.Contains(got.result, []byte(private)) {
					t.Fatal("query exposed a physical workspace/store path")
				}
			}
			if q.method == "skills.content" && !bytes.Contains(got.result, []byte("Sample content")) {
				t.Fatalf("skill payload did not contain the selected test skill: %s", got.result)
			}
			if q.method == "files.readScoped" && !bytes.Contains(got.result, []byte("changed fixture text")) {
				t.Fatalf("scoped file bytes not present: %s", got.result)
			}
			if after := wp8IPCDatabaseDigest(t, ctx, db); before != after {
				t.Fatalf("read changed Workspace Store contents: %x -> %x", before, after)
			}
			if after := h.engine.StorageHealthSnapshot().Budget.MaxAgents; after != maxAgents {
				t.Fatalf("read changed MaxAgents: %d -> %d", maxAgents, after)
			}
		})
	}
}

func TestWP8DaemonIPCWorkspaceScopeAndCommandMetadata(t *testing.T) {
	h, session, _ := wp8IPCFixture(t)
	ws := h.facade.WorkspaceID()

	// Unsupported capability in IPCCommandMeta.RequiredCapabilities returns NOT_SUPPORTED before workspace resolution.
	storageToken := wp8IPCClient(t, h, []string{"workspace.storage.health.v1", "workspace.describe.v1"})
	unsupReal := wp8IPCPost(t, h, storageToken, "workspace.storageHealth", "1.5", wp8IPCParams(ws, "", ""), `,"command":{"requiredCapabilities":["lsp.v1"]}`)
	unsupFake := wp8IPCPost(t, h, storageToken, "workspace.storageHealth", "1.5", wp8IPCParams("ws_wp8_not_open", "", ""), `,"command":{"requiredCapabilities":["lsp.v1"]}`)
	wp8RequireCode(t, unsupReal, hostapi.CodeNotSupported)
	wp8RequireCode(t, unsupFake, hostapi.CodeNotSupported)
	if !bytes.Equal(unsupReal.raw, unsupFake.raw) {
		t.Fatalf("unsupported requiredCapabilities leaked workspace existence: %s vs %s", unsupReal.raw, unsupFake.raw)
	}

	wp8RequireCode(t, wp8IPCPost(t, h, storageToken, "workspace.storageHealth", "1.5", wp8IPCParams(ws, "", ""), `,"command":{"commandId":"ordinary-query"}`), hostapi.CodeInvalidArgument)
	wp8RequireCode(t, wp8IPCPost(t, h, storageToken, "workspace.storageHealth", "1.5", wp8IPCParams(ws, "", ""), `,"command":{"commandNamespace":"ordinary-query"}`), hostapi.CodeInvalidArgument)
	wp8RequireCode(t, wp8IPCPost(t, h, storageToken, "workspace.storageHealth", "1.5", wp8IPCParams("ws_wp8_not_open", "", ""), ""), hostapi.CodeNotFound)

	// Every W-only method must reject a non-empty scope.sessionId with byte-identical INVALID_ARGUMENT;
	// every S-only method must reject an empty scope.sessionId with byte-identical INVALID_ARGUMENT.
	for _, q := range wp8IPCQueries {
		switch q.method {
		case "files.inventory", "git.status", "git.patch":
			// Dual W/S methods accept both forms (when granted sessions.read.v1 for S).
			continue
		}
		token := wp8IPCClient(t, h, q.grants)
		if !q.scopeSession {
			badReal := wp8IPCPost(t, h, token, q.method, "1.5", wp8IPCParams(ws, session, q.params), "")
			badFake := wp8IPCPost(t, h, token, q.method, "1.5", wp8IPCParams("ws_wp8_not_open", "wp8-no-session", q.params), "")
			wp8RequireCode(t, badReal, hostapi.CodeInvalidArgument)
			wp8RequireCode(t, badFake, hostapi.CodeInvalidArgument)
			if !bytes.Equal(badReal.raw, badFake.raw) {
				t.Fatalf("%s W-scope sessionId rejection differed across workspaces", q.method)
			}
		} else {
			badReal := wp8IPCPost(t, h, token, q.method, "1.5", wp8IPCParams(ws, "", q.params), "")
			badFake := wp8IPCPost(t, h, token, q.method, "1.5", wp8IPCParams("ws_wp8_not_open", "", q.params), "")
			wp8RequireCode(t, badReal, hostapi.CodeInvalidArgument)
			wp8RequireCode(t, badFake, hostapi.CodeInvalidArgument)
			if !bytes.Equal(badReal.raw, badFake.raw) {
				t.Fatalf("%s S-scope missing sessionId rejection differed across workspaces", q.method)
			}
		}
	}

	// worktrees.inspect(kind="conflicts") is W-scoped: must reject non-empty sessionId and accept empty sessionId.
	wtToken := wp8IPCClient(t, h, []string{"worktrees.inspect.v1", "sessions.read.v1", "files.read.v1"})
	wp8RequireCode(t, wp8IPCPost(t, h, wtToken, "worktrees.inspect", "1.5", wp8IPCParams(ws, session, `,"kind":"conflicts"`), ""), hostapi.CodeInvalidArgument)
	wp8RequireCode(t, wp8IPCPost(t, h, wtToken, "worktrees.inspect", "1.5", wp8IPCParams(ws, "", `,"kind":"conflicts"`), ""), "")
	for _, kind := range []string{"runtime", "inspection", "plan"} {
		wp8RequireCode(t, wp8IPCPost(t, h, wtToken, "worktrees.inspect", "1.5", wp8IPCParams(ws, "", fmt.Sprintf(`,"kind":%q`, kind)), ""), hostapi.CodeInvalidArgument)
	}
}
