//go:build linux || darwin

package runtime

import (
	"context"
	"fmt"
	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func e22claims(t *testing.T, z catalog22Setup) int {
	t.Helper()
	s := mcp.InspectCatalogAuthority(context.Background(), z.root)
	if !s.MetadataValid {
		t.Fatalf("fixture manifest not readable: %+v", s)
	}
	return s.Claims
}
func e22debt(t *testing.T, z catalog22Setup, project bool) *Engine {
	t.Helper()
	ctx := context.Background()
	e := e22open(t, z.ws, true)
	if project {
		if _, er := config.Save(z.trust, config.File{TrustedWorkspaces: []string{z.ws}}, config.Digest(e22raw(t, z.trust))); er != nil {
			t.Fatal(er)
		}
		if er := e.MCPUpsertConfigScope(mcp.ScopeProject, z.cfg); er != nil {
			t.Fatal(er)
		}
	}
	e22start(t, e)
	shard := filepath.Dir(z.image)
	if er := os.Chmod(shard, 0500); er != nil {
		t.Fatal(er)
	}
	t.Cleanup(func() { _ = os.Chmod(shard, 0700) })
	e22file(t, filepath.Join(z.svc, "offers"), nil)
	_, er := e.MCPRefreshTools(ctx, "", "owned")
	if er == nil {
		t.Fatal("expected a genuine advisory unlink failure on owned read-only directory")
	}
	if n := e22claims(t, z); n != 1 {
		t.Fatal("missing durable owner before close", n)
	}
	return e
}
func e22settle(t *testing.T, z catalog22Setup) {
	t.Helper()
	if er := os.Chmod(filepath.Dir(z.image), 0700); er != nil {
		t.Fatal(er)
	}
	if e22claims(t, z) != 1 {
		t.Fatal("chmod alone must not issue an operation")
	}
	e := e22open(t, z.ws, true)
	for i := 0; i < 8 && e22claims(t, z) != 0; i++ {
		if er := e.MCPStop(context.Background(), "", "owned"); er != nil {
			t.Fatal(er)
		}
	}
	if e22claims(t, z) != 0 {
		t.Fatal("named trigger failed to settle")
	}
	if _, er := os.Stat(z.image); !os.IsNotExist(er) {
		t.Fatal("owned prior bytes not removed", er)
	}
	e22close(t, e)
}
func TestD5Engine22CombinedDebtCases(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission-denial oracle requires ordinary uid")
	}
	t.Run("CS2_trust_restoration_existing_retirement", func(t *testing.T) {
		z := e22setup(t)
		e := e22debt(t, z, true)
		for _, w := range [][]string{nil, {z.ws}} {
			if _, er := config.Save(z.trust, config.File{TrustedWorkspaces: w}, config.Digest(e22raw(t, z.trust))); er != nil {
				t.Fatal(er)
			}
		}
		if e22claims(t, z) != 1 {
			t.Fatal("trust edit erased prior debt")
		}
		_ = e.Close()
		if e.closeErr != nil {
			t.Fatal(e.closeErr)
		}
		e22settle(t, z)
	})
	t.Run("CS5_closed_registry_CS8_unqualified_preserves_intent", func(t *testing.T) {
		z := e22setup(t)
		e := e22debt(t, z, false)
		_ = e.Close()
		if e.closeErr != nil || e22claims(t, z) != 1 {
			t.Fatal("external proof/debt lost", e.closeErr)
		}
		m := filepath.Join(z.root, "v2", ".meta", "manifest.v2")
		pre := string(e22raw(t, m))
		_ = e.Close()
		if string(e22raw(t, m)) != pre {
			t.Fatal("repeated Close silently retried")
		}
		d, er := openContextWithCatalogDeployment(context.Background(), Options{Workspace: z.ws, DeferScheduler: true}, func(context.Context, string, string, string, string, string) (*mcp.CatalogParticipantSet, error) {
			return nil, fmt.Errorf("unsupported fixture transport")
		})
		if er != nil {
			t.Fatal(er)
		}
		e22cold(t, d, "")
		e22close(t, d)
		if string(e22raw(t, m)) != pre {
			t.Fatal("unqualified path altered authenticated debt")
		}
		e22settle(t, z)
	})
}
func TestD5Engine22IndependentScopeWhileOtherQuarantined(t *testing.T) {
	z := e22setup(t)
	e := e22open(t, z.ws, true)
	if _, er := config.Save(z.trust, config.File{TrustedWorkspaces: []string{z.ws}}, config.Digest(e22raw(t, z.trust))); er != nil {
		t.Fatal(er)
	}
	if er := e.MCPUpsertConfigScope(mcp.ScopeProject, z.cfg); er != nil {
		t.Fatal(er)
	}
	e22start(t, e)
	e22close(t, e)
	original := e22raw(t, z.gdoc)
	e22file(t, z.gdoc, append(original, ' '))
	e = e22open(t, z.ws, true)
	e22cold(t, e, "alpha")
	if er := e.Close(); er == nil || e.closeErr != nil {
		t.Fatal("CS1: unrelated Global drift diagnostic missing", er)
	}
}
func TestD5Engine22CorruptRootKeepsScope(t *testing.T) {
	z := e22setup(t)
	e := e22open(t, z.ws, true)
	e22start(t, e)
	e22close(t, e)
	old := string(e22raw(t, z.image))
	sm, _, er := safefs.CatalogDocumentAddress(z.gdoc, "scope")
	if er != nil {
		t.Fatal(er)
	}
	scope := string(e22raw(t, filepath.Join(sm, "scope.v2")))
	root := filepath.Join(z.root, "v2", ".meta", "manifest.v2")
	e22file(t, root, []byte("owned-corrupt-root"))
	ins := mcp.InspectCatalogAuthority(context.Background(), z.root)
	if ins.MetadataValid || ins.RootState != "R_UNKNOWN_CORRUPT" || ins.MutatingRepairEnabled {
		t.Fatalf("CS7 %+v", ins)
	}
	e = e22open(t, z.ws, true)
	e22cold(t, e, "")
	e22close(t, e)
	if string(e22raw(t, z.image)) != old || string(e22raw(t, filepath.Join(sm, "scope.v2"))) != scope || string(e22raw(t, root)) != "owned-corrupt-root" {
		t.Fatal("inspection/denial changed original revoked root or healthy scope")
	}
}
func TestD5Engine22CombinedSeparateTransactions(t *testing.T) {
	// CS6: persist an actual canonical precommit-uncertain ordinary Scope
	// fixture and exercise the real Global trust writer independently. No
	// source rows are changed, exported authorization invoked, or external calls made.
	z := e22setup(t)
	m, key, er := safefs.CatalogDocumentAddress(z.gdoc, "scope")
	if er != nil {
		t.Fatal(er)
	}
	f := filepath.Join(m, "scope.v2")
	b := e22raw(t, f)
	a, er := safefs.DecodeAuthority(b, 13, safefs.CatalogScopeBytes)
	if er != nil {
		t.Fatal(er)
	}
	var hi uint64
	if _, er = fmt.Sscanf(a[4].(string), "%x", &hi); er != nil {
		t.Fatal(er)
	}
	txn := fmt.Sprintf("%016x", hi+1)
	raw := e22raw(t, z.gdoc)
	target := append(append([]byte(nil), raw...), ' ')
	a[4], a[8], a[12] = txn, 2, []any{0, 2, a[10], e22h("lc.catalog.config.v2\x00\x01" + string(target)), txn, a[11]}
	e22seal(t, m, "scope.lock", "scope.v2", a, 13, safefs.CatalogScopeBytes)
	prepared := string(e22raw(t, f))
	if _, er = mcp.SaveConfigCAS(z.gdoc, map[string]mcp.Config{}, config.Digest(raw)); er == nil {
		t.Fatal("unresolved Scope overwritten")
	}
	if _, er = config.Save(z.trust, config.File{TrustedWorkspaces: []string{z.ws}}, config.Digest(e22raw(t, z.trust))); er != nil {
		t.Fatal(er)
	}
	if string(e22raw(t, f)) != prepared {
		t.Fatal("Trust write cleared other participant")
	}
	// Reflect the actual target bytes of the controlled uncertain transaction.
	e22file(t, z.gdoc, target)
	e := e22open(t, z.ws, true)
	e22close(t, e)
	a, er = safefs.DecodeAuthority(e22raw(t, f), 13, safefs.CatalogScopeBytes)
	if er != nil || a[2] != key || a[12] != nil || a[10] != e22h("lc.catalog.config.v2\x00\x01"+string(target)) {
		t.Fatal("target-only forward settlement", er)
	}
	if !strings.Contains(string(e22raw(t, z.trust)), z.ws) {
		t.Fatal("settlement undid independent trust write")
	}
}
