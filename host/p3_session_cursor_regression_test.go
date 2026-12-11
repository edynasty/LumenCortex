package host_test

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestSolP3SessionCursorBoundToWorkspaceAndStore(t *testing.T) {
	ctx := context.Background()
	a := newHarness(t, nil, harnessOptions{})
	a.session("first")
	a.session("second")
	for _, tc := range []struct {
		name string
		page func(*hostclient.Client, hostapi.ListSessionsRequest) (string, error)
	}{
		{"session.list", func(c *hostclient.Client, req hostapi.ListSessionsRequest) (string, error) {
			v, e := c.ListSessions(ctx, req)
			return v.NextPageToken, e
		}},
		{"session.rows.list", func(c *hostclient.Client, req hostapi.ListSessionsRequest) (string, error) {
			v, e := c.ListSessionRows(ctx, req)
			return v.NextPageToken, e
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token, err := tc.page(a.client, hostapi.ListSessionsRequest{Scope: a.client.Workspace(), Limit: 1})
			if err != nil || token == "" {
				t.Fatalf("no continuation: %v", err)
			}
			b := newHarness(t, nil, harnessOptions{})
			b.session("independent workspace")
			if _, err := tc.page(b.client, hostapi.ListSessionsRequest{Scope: b.client.Workspace(), PageToken: token}); hostapi.CodeOf(err) != hostapi.CodeCursorScopeMismatch {
				t.Errorf("other authorized workspace accepted token: %v", err)
			}
			// Open the same canonical workspace against a freshly initialized state directory.
			eng, err := runtime.Open(runtime.Options{Workspace: a.workspace, RepoDir: t.TempDir(), DeferScheduler: true})
			if err != nil {
				t.Fatal(err)
			}
			defer eng.Close()
			sup, err := runtime.NewRunSupervisor(eng)
			if err != nil {
				t.Fatal(err)
			}
			defer sup.Close()
			h, err := host.NewEmbedded(host.Config{Engine: eng, Supervisor: sup, Principal: host.Principal{Name: "reopen-test"}})
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			c, err := hostclient.Dial(ctx, h, "reopen-test", "1")
			if err != nil {
				t.Fatal(err)
			}
			if c.Workspace().WorkspaceID != a.client.Workspace().WorkspaceID || eng.StateInfo().DBIncarnation == a.engine.StateInfo().DBIncarnation {
				t.Fatal("fixture did not preserve workspace and replace store identity")
			}
			for _, bad := range []struct {
				token string
				want  hostapi.Code
			}{
				{token, hostapi.CodeCursorExpired},
				{base64.RawURLEncoding.EncodeToString([]byte("p1")), hostapi.CodeCursorExpired},
				{"!", hostapi.CodeInvalidArgument},
				{strings.Repeat("Y", 1024), hostapi.CodeInvalidArgument},
			} {
				if _, err := tc.page(c, hostapi.ListSessionsRequest{Scope: c.Workspace(), PageToken: bad.token}); hostapi.CodeOf(err) != bad.want {
					t.Errorf("want %s but got %v", bad.want, err)
				}
			}
			if _, err := tc.page(c, hostapi.ListSessionsRequest{Scope: c.Workspace()}); err != nil {
				t.Fatalf("restart at first page: %v", err)
			}
		})
	}
}
