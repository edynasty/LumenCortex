package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestDispatchCLIExplicitAuthority(t *testing.T) {
	_, _, register := newBotCLIDaemon(t)
	var out, refs bytes.Buffer
	call := func(action, req string, extra ...string) error {
		out.Reset()
		refs.Reset()
		return runDispatchCommand(t.Context(), append([]string{action, "--profile", "bot-cli", "--request", "-"}, extra...), strings.NewReader(req), &out, &refs)
	}
	register(parseGrantsFlag("all"))
	if err := call("workspaces", `{"botId":"muse"}`); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || out.Len() != 0 {
		t.Fatal("automatic grants exposed dispatch", err)
	}
	register([]string{hostapi.CapBotManage, hostapi.CapBotInspect, hostapi.CapBotInteract, hostapi.CapBotMemoryRead, hostapi.CapBotBindingManage, hostapi.CapDispatchInspect})
	for _, action := range []string{"create", "enable"} {
		if err := runBotCommand(t.Context(), []string{action, "--profile", "bot-cli", "muse"}, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	if err := call("workspaces", `{"botId":"muse"}`); err != nil || strings.TrimSpace(out.String()) != `{"items":[]}` || refs.Len() != 0 {
		t.Fatal(out.String(), err)
	}
	for _, req := range []string{`{"botId":"muse","bindingId":"b","workOrderRef":"o","expectedOrderRevision":1,"objective":"never-print"}`, `{"botId":"muse","workOrderRef":"o","expectedOrderRevision":1}`, `{"botId":"muse","bindingId":"b","workOrderRef":"o","expectedOrderRevision":1,"harness":"unknown"}`} {
		if err := call("start", req); err == nil || strings.Contains(err.Error(), "never-print") || out.Len() != 0 || refs.Len() != 0 {
			t.Fatal("invalid request reached daemon", err)
		}
	}
}
