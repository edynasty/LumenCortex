package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// The table is deliberately independent of V16RequiredCapabilities. Every
// denied request has a positive control with precisely the documented grants.
func TestP4WP3Admission(t *testing.T) {
	ctx := context.Background()
	f := newP4Fixture(t, false)
	live, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "admission"})
	if err != nil {
		t.Fatal(err)
	}
	peer, err := session.Open(f.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if _, err := peer.RevokeSession(ctx, live.ID, "user_revoked"); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(f.engine.HostSessionAccess(ctx, live.ID), session.ErrFenced) {
		t.Fatal("expected a live, fenced session")
	}
	const (
		book   = `,"notebookId":"n"`
		cell   = book + `,"cellId":"c"`
		edit   = book + `,"expectedVersion":1,"cell":{"cellId":"c","cellType":"code","source":"x=3"}`
		kernel = `,"kernelId":"k"`
	)
	read := []string{hostapi.CapNotebooksRead}
	write := []string{hostapi.CapNotebooksWrite, hostapi.CapNotebooksRead}
	combined := []string{hostapi.CapNotebooksRead, hostapi.CapEvalRead}
	run := []string{hostapi.CapNotebooksExecute, hostapi.CapNotebooksRead, hostapi.CapEvalExecute}
	eval := []string{hostapi.CapEvalRead}
	manage := []string{hostapi.CapEvalManage, hostapi.CapEvalRead}
	rows := []struct {
		method, fields string
		caps           []string
	}{
		{hostapi.MethodNotebooksRuntimes, "", combined},
		{hostapi.MethodNotebooksList, "", read},
		{hostapi.MethodNotebooksGet, book, read},
		{hostapi.MethodNotebooksCreate, `,"title":"First"`, write},
		{hostapi.MethodNotebooksDelete, book, write},
		{hostapi.MethodNotebooksImport, `,"title":"Upload","data":"{\"cells\":[],\"metadata\":{},\"nbformat\":4,\"nbformat_minor\":5}"`, write},
		{hostapi.MethodNotebooksExport, book, read},
		{hostapi.MethodNotebooksCellAdd, edit + `,"index":0`, write},
		{hostapi.MethodNotebooksCellUpdate, edit, write},
		{hostapi.MethodNotebooksCellDelete, cell + `,"expectedVersion":1`, write},
		{hostapi.MethodNotebooksCellMove, cell + `,"expectedVersion":1,"index":0`, write},
		{hostapi.MethodNotebooksCellRun, cell, run},
		{hostapi.MethodNotebooksRun, book + `,"replay":true`, run},
		{hostapi.MethodNotebooksInterrupt, book, []string{hostapi.CapNotebooksExecute, hostapi.CapNotebooksRead}},
		{hostapi.MethodNotebooksKernels, "", combined},
		{hostapi.MethodNotebooksRuns, "", read},
		{hostapi.MethodNotebooksResources, "", combined},
		{hostapi.MethodNotebooksKernelControl, `,"action":"close","language":"python"`, []string{hostapi.CapNotebooksExecute, hostapi.CapNotebooksRead, hostapi.CapEvalManage}},
		{hostapi.MethodNotebooksArtifactLive, `,"evalSessionId":"e","artifactId":"a"`, combined},
		{hostapi.MethodNotebooksArtifactStored, `,"artifactId":"` + strings.Repeat("a", 64) + `"`, read},
		{hostapi.MethodEvalConfig, "", eval},
		{hostapi.MethodEvalKernelsList, "", eval},
		{hostapi.MethodEvalKernelCreate, `,"runtimeId":"python"`, manage},
		{hostapi.MethodEvalKernelExecute, kernel + `,"code":"x = 1","expectedGeneration":"1"`, []string{hostapi.CapEvalExecute, hostapi.CapEvalRead}},
		{hostapi.MethodEvalKernelInspect, kernel + `,"names":["x"],"limit":1000`, eval},
		{hostapi.MethodEvalKernelInterrupt, kernel + `,"requestId":"req","generation":"1"`, manage},
		{hostapi.MethodEvalKernelRestart, kernel, manage},
		{hostapi.MethodEvalKernelLifecycle, kernel + `,"action":"reset"`, manage},
		{hostapi.MethodProcessesCensus, "", []string{hostapi.CapProcessesCensusRead}},
	}
	seen := map[string]bool{}
	for i, r := range rows {
		t.Run(r.method, func(t *testing.T) {
			m, ok := hostapi.LookupMethod(r.method)
			if !ok || seen[m.Name] || handlers[m.Name] == nil {
				t.Fatalf("no unique implementation: %s", r.method)
			}
			seen[m.Name] = true
			sessionBound := m.Name != hostapi.MethodNotebooksRuntimes && m.Name != hostapi.MethodEvalConfig
			payload := func(id string) json.RawMessage {
				s := f.scope()
				s.SessionID = id
				return json.RawMessage(fmt.Sprintf(`{"scope":%s,"attachmentId":%q%s}`, p4MustJSON(t, s), f.attachment, r.fields))
			}
			id := ""
			caps := append(slices.Clone(r.caps), hostapi.CapDaemonDetach, hostapi.CapWorkspace)
			if sessionBound {
				id = live.ID
				caps = append(caps, hostapi.CapSessionsRead)
			}
			cmd := ""
			if m.Kind == hostapi.KindCommand {
				cmd = fmt.Sprintf("wp3-%d", i)
				caps = append(caps, hostapi.CapExecutionRead, hostapi.CapReceiptsDurable)
			}
			cc := f.cc(cmd)
			raw := payload(id)
			gate := NewGrantGate(caps, nil)
			pre, err := PreflightP4(ctx, 6, gate, m.Name, raw, cc.CommandMeta)
			if err != nil {
				t.Fatalf("positive control: %v", err)
			}
			for j, missing := range caps {
				denied := NewGrantGate(slices.Delete(slices.Clone(caps), j, j+1), nil)
				if _, err := PreflightP4(ctx, 6, denied, m.Name, raw, cc.CommandMeta); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
					t.Errorf("omitting %s: %v", missing, err)
				}
			}
			gate.SetGrants([]string{})
			gate.SetGrants(caps)
			if _, err := PreflightP4(pre, 6, gate, m.Name, raw, cc.CommandMeta); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
				t.Error("reacquired replaced grant")
			}
			if _, err := PreflightP4(ctx, 5, gate, m.Name, raw, cc.CommandMeta); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
				t.Error("accepted before 1.6")
			}
			embedded := *cc
			embedded.TransportKind = hostapi.TransportEmbedded
			if _, err := f.facade.Call(ctx, &embedded, m.Name, raw); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
				t.Error("served on embedded")
			}
			wrong := f.cc("wrong").CommandMeta
			if cmd != "" {
				wrong = nil
			}
			if _, err := PreflightP4(ctx, 6, gate, m.Name, raw, wrong); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
				t.Fatal("wrong command identity")
			}
			before := *f.continuity.ns[f.ns]
			invalid := []json.RawMessage{
				bytes.Replace(raw, []byte(f.attachment), []byte("bad/attachment"), 1),
				bytes.Replace(raw, []byte(`"scope"`), []byte(`"scope":{},"scope"`), 1),
				bytes.Replace(raw, []byte(`"scope"`), []byte(`"extra":1,"scope"`), 1),
				payload("bad/session"),
			}
			if sessionBound {
				invalid = append(invalid, payload(""))
			}
			for j, b := range invalid {
				if _, err := PreflightP4(ctx, 6, NewGrantGate([]string{}, nil), m.Name, b, cc.CommandMeta); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
					t.Errorf("invalid #%d before grants: %v", j, err)
				}
				if _, err := f.facade.Call(ctx, cc, m.Name, b); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
					t.Errorf("invalid #%d before lookup: %v", j, err)
				}
			}
			if sessionBound {
				var want []byte
				for _, sid := range []string{"absent", live.ID} {
					out, err := f.facade.Call(ctx, cc, m.Name, payload(sid))
					if hostapi.CodeOf(err) != hostapi.CodeNotFound || len(out) > 0 {
						t.Fatalf("visibility: %s (%d bytes)", hostapi.CodeOf(err), len(out))
					}
					got := p4MustJSON(t, err)
					if want != nil && !bytes.Equal(got, want) {
						t.Errorf("fenced=%s missing=%s", got, want)
					}
					want = got
				}
			}
			if *f.continuity.ns[f.ns] != before {
				t.Error("receipt slot advanced")
			}
			if cmd != "" {
				_, err := f.engine.GetHostReceipt(ctx, f.ns, cmd, cc.ClientID, f.scope().WorkspaceID)
				if !errors.Is(err, session.ErrHostReceiptNotFound) && !errors.Is(err, session.ErrHostNamespaceUnknown) {
					t.Fatalf("unexpected durable receipt: %v", err)
				}
			}
		})
	}
	if len(seen) != 29 {
		t.Fatalf("tested %d methods", len(seen))
	}
}

func TestP4WP3StaticBounds(t *testing.T) {
	f := newP4Fixture(t, false)
	ctx := context.Background()
	live, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "bounds"})
	if err != nil {
		t.Fatal(err)
	}
	s := f.scope()
	s.SessionID = live.ID
	serial := 0
	reject := func(method string, fields map[string]any) {
		t.Helper()
		serial++
		m, _ := hostapi.LookupMethod(method)
		cmd := ""
		if m.Kind == hostapi.KindCommand {
			cmd = fmt.Sprintf("bad-%d", serial)
		}
		cc := f.cc(cmd)
		fields["attachmentId"] = f.attachment
		before := *f.continuity.ns[f.ns]
		for _, scope := range []hostapi.Scope{s, {WorkspaceID: "missing", SessionID: "missing"}} {
			fields["scope"] = scope
			raw := p4MustJSON(t, fields)
			if _, err := PreflightP4(ctx, 6, NewGrantGate([]string{}, nil), method, raw, cc.CommandMeta); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
				t.Errorf("%s #%d empty grants: %v", method, serial, err)
			}
			if _, err := f.facade.Call(ctx, cc, method, raw); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
				t.Errorf("%s #%d lookup: %v", method, serial, err)
			}
		}
		if *f.continuity.ns[f.ns] != before {
			t.Errorf("slot advanced %s #%d", method, serial)
		}
	}
	for _, title := range []string{"", "title\x00", "title\n", strings.Repeat("a", 97)} {
		reject(hostapi.MethodNotebooksCreate, map[string]any{"title": title})
	}
	for _, data := range []string{"/tmp/x.ipynb", "{}", strings.Repeat("a", (256<<10)+1)} {
		reject(hostapi.MethodNotebooksImport, map[string]any{"title": "x", "data": data})
	}
	for _, v := range []int{-1, 0} {
		cell := hostapi.NotebookCellInput{CellID: "c", CellType: "code", Source: "1"}
		reject(hostapi.MethodNotebooksCellAdd, map[string]any{"notebookId": "n", "expectedVersion": v, "cell": cell, "index": 0})
		reject(hostapi.MethodNotebooksCellUpdate, map[string]any{"notebookId": "n", "expectedVersion": v, "cell": cell})
		reject(hostapi.MethodNotebooksCellMove, map[string]any{"notebookId": "n", "expectedVersion": v, "cellId": "c", "index": 0})
		reject(hostapi.MethodNotebooksCellDelete, map[string]any{"notebookId": "n", "expectedVersion": v, "cellId": "c"})
	}
	reject(hostapi.MethodNotebooksCellMove, map[string]any{"notebookId": "n", "expectedVersion": 1, "cellId": "c", "index": 200})
	reject(hostapi.MethodNotebooksCellAdd, map[string]any{"notebookId": "n", "expectedVersion": 1, "index": 0, "cell": hostapi.NotebookCellInput{CellType: "code", Source: strings.Repeat("x", 65537)}})
	reject(hostapi.MethodNotebooksKernelControl, map[string]any{"language": "python", "action": "restart"})
	reject(hostapi.MethodEvalKernelLifecycle, map[string]any{"kernelId": "k", "action": "restart"})
	for _, g := range []string{"", "00", "-1", "0", "01", "18446744073709551616"} {
		reject(hostapi.MethodEvalKernelInterrupt, map[string]any{"kernelId": "k", "requestId": "r", "generation": g})
		reject(hostapi.MethodEvalKernelExecute, map[string]any{"kernelId": "k", "code": "x", "expectedGeneration": g})
	}
	reject(hostapi.MethodEvalKernelInterrupt, map[string]any{"kernelId": "k", "requestId": "", "generation": "1"})
	for _, name := range []string{"../x", "/x", "C:\\test", "x\x00", strings.Repeat("x", 121)} {
		reject(hostapi.MethodEvalKernelExecute, map[string]any{"kernelId": "k", "code": "x", "inputs": []hostapi.EvalInput{{Name: name, EvalSessionID: "e", ArtifactID: "a"}}})
	}
	for _, code := range []string{"", " ", "a\x00b", strings.Repeat("x", 65537)} {
		reject(hostapi.MethodEvalKernelExecute, map[string]any{"kernelId": "k", "code": code})
	}
	reject(hostapi.MethodNotebooksCellAdd, map[string]any{"notebookId": "n", "expectedVersion": 1, "index": 0, "cell": map[string]any{"cellId": "", "cellType": "code", "source": "x"}})
	inputs := make([]hostapi.EvalInput, 65)
	for i := range inputs {
		inputs[i] = hostapi.EvalInput{Name: fmt.Sprint(i), EvalSessionID: "e", ArtifactID: "a"}
	}
	reject(hostapi.MethodEvalKernelExecute, map[string]any{"kernelId": "k", "code": "x", "inputs": inputs})
	for _, l := range []int{-1, 1001} {
		reject(hostapi.MethodEvalKernelInspect, map[string]any{"kernelId": "k", "limit": l})
	}
	names := make([]string, 1001)
	for i := range names {
		names[i] = fmt.Sprintf("var%d", i)
	}
	for _, n := range [][]string{{""}, {strings.Repeat("a", 129)}, names} {
		reject(hostapi.MethodEvalKernelInspect, map[string]any{"kernelId": "k", "names": n})
	}
}
