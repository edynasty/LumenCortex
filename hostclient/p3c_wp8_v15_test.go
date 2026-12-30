package hostclient

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestWP8SDKVersionScopeAndOrdinaryDispatch(t *testing.T) {
	ctx := context.Background()
	tr := &p3cSDKTransport{result: json.RawMessage(`{"items":[]}`)}
	c := p3cSDKClient(tr, "1.4", hostapi.TransportDaemon, hostapi.CapWP8FilesInventory)
	r := hostapi.WP8FilesInventoryRequest{Scope: hostapi.Scope{WorkspaceID: "ws"}, Operation: "list"}
	if _, e := c.WP8FilesInventory(ctx, r); hostapi.CodeOf(e) != hostapi.CodeNotSupported || len(tr.calls) != 0 {
		t.Fatalf("pre-1.5 dispatched, calls=%v err=%v", tr.calls, e)
	}
	c.handshake.HostAPI = "1.5"
	if _, e := c.WP8FilesInventory(ctx, r); e != nil || len(tr.calls) != 1 || tr.calls[0] != hostapi.MethodWP8FilesInventory {
		t.Fatalf("workspace inventory not dispatched: %v %v", tr.calls, e)
	}
	r.Operation = "find"
	r.Query = "docs*"
	c.handshake.Capabilities = append(c.handshake.Capabilities, hostapi.CapabilityStatus{Name: hostapi.CapFilesRead, Supported: true, Available: true, Permitted: false}, hostapi.CapabilityStatus{Name: hostapi.CapSessionsRead, Supported: true, Available: true, Permitted: false})
	if _, e := c.WP8FilesInventory(ctx, r); hostapi.CodeOf(e) != hostapi.CodePermissionDenied || len(tr.calls) != 1 {
		t.Fatalf("find without file grant: %v", e)
	}
	c.handshake.Capabilities[1].Permitted = true
	r.Scope.SessionID = "session"
	if _, e := c.WP8FilesInventory(ctx, r); hostapi.CodeOf(e) != hostapi.CodePermissionDenied || len(tr.calls) != 1 {
		t.Fatalf("session without session grant: %v", e)
	}
	c.handshake.Capabilities[2].Permitted = true
	if _, e := c.WP8FilesInventory(ctx, r); e != nil || len(tr.calls) != 2 || tr.commandMeta.CommandID != "" {
		t.Fatalf("query with explicit grants incorrectly dispatched: %v %v", tr.calls, e)
	}
	var bound hostapi.WP8FilesInventoryRequest
	if e := json.Unmarshal(tr.raw, &bound); e != nil || bound.Scope != r.Scope || bound.Operation != r.Operation || bound.Query != r.Query {
		t.Fatalf("request changed: %+v %v", bound, e)
	}
}

func TestGitHistorySDKNegotiation(t *testing.T) {
	tr := &p3cSDKTransport{result: json.RawMessage(`{"branches":[],"commits":[],"truncated":false}`)}
	c := p3cSDKClient(tr, "1.13", hostapi.TransportDaemon, hostapi.CapGitHistory, hostapi.CapWP8GitStatus, hostapi.CapFilesRead)
	req := hostapi.GitHistoryRequest{Scope: hostapi.Scope{WorkspaceID: "ws"}, Limit: 10}
	if _, err := c.GitHistory(t.Context(), req); hostapi.CodeOf(err) != hostapi.CodeNotSupported || len(tr.calls) != 0 {
		t.Fatalf("legacy dispatch: %v, %v", tr.calls, err)
	}
	c.handshake.HostAPI = "1.14"
	if _, err := c.GitHistory(t.Context(), req); err != nil || len(tr.calls) != 1 || tr.commandMeta.CommandID != "" {
		t.Fatalf("workspace dispatch: %v, %v", tr.calls, err)
	}
	req.Scope.SessionID = "s"
	if _, err := c.GitCommitDetail(t.Context(), hostapi.GitCommitDetailRequest{Scope: req.Scope, Hash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}); hostapi.CodeOf(err) != hostapi.CodeNotSupported || len(tr.calls) != 1 {
		t.Fatalf("missing session grant: %v, %v", tr.calls, err)
	}
}

func TestWP8SDKAllSeventeenMethodsTable(t *testing.T) {
	ctx := context.Background()
	wScope := hostapi.Scope{WorkspaceID: "ws"}
	sScope := hostapi.Scope{WorkspaceID: "ws", SessionID: "s1"}
	cases := []struct {
		method string
		caps   []string
		call   func(*Client) error
	}{
		{hostapi.MethodWP8SubagentsTreeDetail, []string{hostapi.CapWP8SubagentsTreeDetail, hostapi.CapSessionsRead, hostapi.CapSubagentsRead}, func(c *Client) error {
			_, err := c.WP8SubagentsTreeDetail(ctx, hostapi.WP8SubagentsTreeDetailRequest{Scope: sScope})
			return err
		}},
		{hostapi.MethodWP8PluginsCatalogInspect, []string{hostapi.CapWP8PluginsCatalogInspect, hostapi.CapPluginsCatalog}, func(c *Client) error {
			_, err := c.WP8PluginsCatalogInspect(ctx, hostapi.WP8PluginsCatalogInspectRequest{Scope: wScope})
			return err
		}},
		{hostapi.MethodWP8ReadScoped, []string{hostapi.CapWP8ReadScoped, hostapi.CapSessionsRead, hostapi.CapFilesRead}, func(c *Client) error {
			_, err := c.WP8ReadScoped(ctx, hostapi.WP8ReadScopedRequest{Scope: sScope, Path: "a.txt"})
			return err
		}},
		{hostapi.MethodWP8ChecksSessionDetail, []string{hostapi.CapWP8ChecksSessionDetail, hostapi.CapSessionsRead, hostapi.CapChecksSessionRead}, func(c *Client) error {
			_, err := c.WP8ChecksSessionDetail(ctx, hostapi.WP8ChecksSessionDetailRequest{Scope: sScope})
			return err
		}},
		{hostapi.MethodWP8TaskContextView, []string{hostapi.CapWP8TaskContextView, hostapi.CapSessionsRead, hostapi.CapTaskView}, func(c *Client) error {
			_, err := c.WP8TaskContextView(ctx, hostapi.WP8TaskContextViewRequest{Scope: sScope})
			return err
		}},
		{hostapi.MethodWP8EventsHistorySearch, []string{hostapi.CapWP8EventsHistorySearch, hostapi.CapSessionsRead, hostapi.CapEventsHistory}, func(c *Client) error {
			_, err := c.WP8EventsHistorySearch(ctx, hostapi.WP8EventsHistorySearchRequest{Scope: sScope, Search: "q"})
			return err
		}},
		{hostapi.MethodWP8WorkspaceStorageHealth, []string{hostapi.CapWP8WorkspaceStorageHealth, hostapi.CapWorkspace}, func(c *Client) error {
			_, err := c.WP8WorkspaceStorageHealth(ctx, hostapi.WP8WorkspaceStorageHealthRequest{Scope: wScope})
			return err
		}},
		{hostapi.MethodWP8HubView, []string{hostapi.CapWP8HubView, hostapi.CapSessionsRead, hostapi.CapSubagentsRead, hostapi.CapTaskView}, func(c *Client) error {
			_, err := c.WP8HubView(ctx, hostapi.WP8HubViewRequest{Scope: sScope})
			return err
		}},
		{hostapi.MethodWP8HubMessages, []string{hostapi.CapWP8HubMessages, hostapi.CapSessionsRead}, func(c *Client) error {
			_, err := c.WP8HubMessages(ctx, hostapi.WP8HubMessagesRequest{Scope: sScope})
			return err
		}},
		{hostapi.MethodWP8FilesInventory, []string{hostapi.CapWP8FilesInventory, hostapi.CapFilesRead, hostapi.CapSessionsRead}, func(c *Client) error {
			_, err := c.WP8FilesInventory(ctx, hostapi.WP8FilesInventoryRequest{Scope: sScope, Operation: "searchText", Query: "x"})
			return err
		}},
		{hostapi.MethodWP8FilesRevision, []string{hostapi.CapWP8FilesRevision, hostapi.CapFilesRead}, func(c *Client) error {
			_, err := c.WP8FilesRevision(ctx, hostapi.WP8FilesRevisionRequest{Scope: wScope, Path: "a.txt"})
			return err
		}},
		{hostapi.MethodWP8FilesEditDiff, []string{hostapi.CapWP8FilesEditDiff, hostapi.CapFilesRead}, func(c *Client) error {
			_, err := c.WP8FilesEditDiff(ctx, hostapi.WP8FilesEditDiffRequest{Scope: wScope, Path: "a.txt"})
			return err
		}},
		{hostapi.MethodWP8GitStatus, []string{hostapi.CapWP8GitStatus, hostapi.CapSessionsRead}, func(c *Client) error {
			_, err := c.WP8GitStatus(ctx, hostapi.WP8GitStatusRequest{Scope: sScope})
			return err
		}},
		{hostapi.MethodWP8GitPatch, []string{hostapi.CapWP8GitPatch, hostapi.CapFilesRead, hostapi.CapSessionsRead}, func(c *Client) error {
			_, err := c.WP8GitPatch(ctx, hostapi.WP8GitPatchRequest{Scope: sScope, Staged: true})
			return err
		}},
		{hostapi.MethodWP8WorktreesInspect, []string{hostapi.CapWP8WorktreesInspect, hostapi.CapSessionsRead, hostapi.CapFilesRead}, func(c *Client) error {
			_, err := c.WP8WorktreesInspect(ctx, hostapi.WP8WorktreesInspectRequest{Scope: sScope, Kind: "runtime"})
			return err
		}},
		{hostapi.MethodWP8SkillsList, []string{hostapi.CapWP8SkillsList}, func(c *Client) error {
			_, err := c.WP8SkillsList(ctx, hostapi.WP8SkillsListRequest{Scope: wScope})
			return err
		}},
		{hostapi.MethodWP8SkillsContent, []string{hostapi.CapWP8SkillsContent, hostapi.CapWP8SkillsList}, func(c *Client) error {
			_, err := c.WP8SkillsContent(ctx, hostapi.WP8SkillsContentRequest{Scope: wScope, CatalogScope: "effective", SkillScope: "project", Source: "lumencortex", ID: "demo", Basis: "b"})
			return err
		}},
	}
	if len(cases) != 17 {
		t.Fatalf("expected 17 WP8 SDK methods, got %d", len(cases))
	}
	for _, tc := range cases {
		t.Run(tc.method, func(t *testing.T) {
			tr := &p3cSDKTransport{result: json.RawMessage(`{}`)}
			cOld := p3cSDKClient(tr, "1.4", hostapi.TransportDaemon, tc.caps...)
			if err := tc.call(cOld); hostapi.CodeOf(err) != hostapi.CodeNotSupported || len(tr.calls) != 0 {
				t.Fatalf("v1.4 should reject locally with NOT_SUPPORTED: err=%v calls=%v", err, tr.calls)
			}
			for drop := range tc.caps {
				cDenied := p3cSDKClient(tr, "1.5", hostapi.TransportDaemon, tc.caps...)
				cDenied.handshake.Capabilities[drop].Permitted = false
				if err := tc.call(cDenied); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || len(tr.calls) != 0 {
					t.Fatalf("unpermitted %s should reject locally with PERMISSION_DENIED: err=%v", tc.caps[drop], err)
				}
				partial := make([]string, 0, len(tc.caps)-1)
				for i, cap := range tc.caps {
					if i != drop {
						partial = append(partial, cap)
					}
				}
				cMissing := p3cSDKClient(tr, "1.5", hostapi.TransportDaemon, partial...)
				if err := tc.call(cMissing); hostapi.CodeOf(err) != hostapi.CodeNotSupported || len(tr.calls) != 0 {
					t.Fatalf("unavailable %s should reject locally with NOT_SUPPORTED: err=%v", tc.caps[drop], err)
				}
			}
			cOK := p3cSDKClient(tr, "1.5", hostapi.TransportDaemon, tc.caps...)
			if err := tc.call(cOK); err != nil || len(tr.calls) != 1 || tr.calls[0] != tc.method || tr.commandMeta.CommandID != "" {
				t.Fatalf("v1.5 call failed: err=%v calls=%v meta=%+v", err, tr.calls, tr.commandMeta)
			}
		})
	}
}
