//go:build darwin || linux

package daemon

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/internal/session"
)

// All three members are pre-existing, deliberately enrolled fixture directories.
func threeP2EnrolledMembers(t *testing.T, path string, raw []byte, dirs []string) {
	t.Helper()
	meta, _, err := safefs.CatalogDocumentAddress(path, "trust")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(meta, 0700); err != nil {
		t.Fatal(err)
	}
	id := func(p string) string {
		v, e := safefs.PhysicalCatalogDirectory(p)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	h := func(s string) string { return strings.TrimPrefix(config.Digest([]byte(s)), "sha256:") }
	key := h("lc.catalog.trust-document.v2\x00" + id(meta) + "\x00" + id(filepath.Dir(path)) + "\x00" + filepath.Base(path))
	var members []string
	for _, d := range dirs {
		members = append(members, h("lc.catalog.workspace.v2\x00"+key+"\x00"+id(d)))
	}
	sort.Strings(members)
	st := "lc.catalog.trust-set.v2\x00"
	var rows []any
	for i, m := range members {
		st += "\x40" + m
		rows = append(rows, []any{m, fmt.Sprintf("%016x", i+1), 1})
	}
	body, e := safefs.SealAuthority([]any{2, key, strings.Repeat("b", 32), fmt.Sprintf("%016x", len(rows)), fmt.Sprintf("%016x", 0), h("lc.catalog.config.v2\x00\x01" + string(raw)), h(st), 0, 0, rows, nil, nil}, 11, safefs.CatalogTrustBytes)
	if e != nil {
		t.Fatal(e)
	}
	f, e := safefs.Open(meta)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	l, e := f.TryCatalogLease("trust.lock", true, false)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	if _, e = l.WriteAuthority("trust.v2", body); e != nil {
		t.Fatal(e)
	}
}

func TestThreeP2MembershipRPC(t *testing.T) {
	for _, which := range []string{"partial-revocation", "new-unavailable"} {
		t.Run(which, func(t *testing.T) {
			e := p2oNewEnv(t, nil)
			base, err := filepath.EvalSymlinks(e.base)
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "home", "xdg"))
			t.Setenv("XDG_STATE_HOME", filepath.Join(base, "home", "xdg-state"))
			owner, tok := e.register(t, "local fixture owner", nil)
			ns := e.handshake(t, tok)
			gd, err := config.GlobalDir()
			if err != nil {
				t.Fatal(err)
			}
			doc := filepath.Join(gd, config.FileName)
			v, err := config.ReadDocument(doc)
			if err != nil {
				t.Fatal(err)
			}
			dirs := []string{filepath.Join(base, "member-A"), filepath.Join(base, "member-B"), filepath.Join(base, "member-C")}
			for _, d := range dirs {
				if err = os.Mkdir(d, 0700); err != nil {
					t.Fatal(err)
				}
			}
			v.File.TrustedWorkspaces = dirs
			dg, err := config.Save(doc, v.File, v.Digest)
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(doc)
			if err != nil {
				t.Fatal(err)
			}
			threeP2EnrolledMembers(t, doc, before, dirs)
			if which == "partial-revocation" {
				for _, d := range dirs[1:] {
					if err = os.Rename(d, d+"-parked"); err != nil {
						t.Fatal(err)
					}
				}
				v.File.TrustedWorkspaces = []string{dirs[0], dirs[2]}
			} else {
				v.File.TrustedWorkspaces = append(append([]string{}, dirs...), filepath.Join(base, "not-created"))
			}
			payload, err := json.Marshal(v.File)
			if err != nil {
				t.Fatal(err)
			}
			q := hostapi.ConfigPatchRequest{ScopeKind: hostapi.ConfigScopeGlobal, ExpectedDigest: dg, Document: payload}
			const cid = "safe-membership-update"
			for range 2 {
				_, he, _ := callDaemonRPC[hostapi.ConfigPatchResult](t, e.cli, tok, hostapi.MethodConfigPatch, q, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: cid})
				if he == nil || he.Code != hostapi.CodePreconditionFailed {
					t.Fatal("expected PRECONDITION_FAILED", he)
				}
				var d map[string]string
				if err = json.Unmarshal(he.Details, &d); err != nil || len(d) != 1 || d["reason"] != "GTA_OPAQUE_MEMBERSHIP_RECOVERY_LIMITATION" || strings.Contains(he.Message, base) || strings.Contains(he.Message, dg) {
					t.Fatal("unexpected disclosure or diagnostic", he)
				}
			}
			rec := p2flGlobal(t, e.d, ns, cid, owner)
			if rec.Phase != session.HostReceiptRejected {
				t.Fatal("wrong receipt", rec.Phase)
			}
			after, err := os.ReadFile(doc)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("rejection changed document", err)
			}
		})
	}
}
