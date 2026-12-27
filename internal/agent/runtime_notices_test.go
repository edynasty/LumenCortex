package agent

import (
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestRuntimeNoticeIdentityAcrossFolds(t *testing.T) {
	id := strings.Repeat("b", 32)
	msg := protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: "[runtime]\n{\"notificationId\":\"" + id + "\"}"}
	rows := []window.Entry{
		{Seq: 10, Msg: msg},
		window.Fold{From: 11, Through: 30, Revision: 5, Anchor: msg.Content}.Entry(),
		{Seq: 31, Msg: msg},
		window.Fold{From: 32, Through: 50, Anchor: window.WithheldContent}.Entry(),
		{Seq: 51, Msg: msg},
	}
	built, err := window.Build(window.Input{State: msg, Transcript: rows}, window.Budget{Context: 8192})
	if err != nil {
		t.Fatal(err)
	}
	var basis session.NoticeBasis
	refs := runtimeNoticeRefs(nil, built, &basis)
	if !slices.Equal(refs, []string{"origin:runtime_notice", "notice:id:" + id}) || len(basis.Visible) != 3 {
		t.Fatalf("fixed block or context anchor changed ACKs: %+v %v", basis.Visible, refs)
	}
	for i, seq := range []int64{10, 31, 51} {
		if got := basis.Visible[i]; got.Seq != seq || got.ID != id || got.Content != msg.Content {
			t.Fatalf("notice at %d moved or changed identity: %+v", seq, got)
		}
	}
}

func TestRuntimeNoticeRefsRejectTextImpersonationAndWithholding(t *testing.T) {
	id := strings.Repeat("a", 32)
	content := "[runtime]\n{\"notificationId\":\"" + id + "\"}"
	msg := protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: content}
	for _, m := range []protocol.Message{{Role: "tool", Content: content}, {Role: "user", Content: content}, {Role: "assistant", Origin: protocol.OriginRuntimeNotice, Content: content}, window.Withhold(msg)} {
		if refs := runtimeNoticeRefs(nil, window.Result{Messages: []protocol.Message{m}, Seqs: []int64{0}}, &session.NoticeBasis{}); len(refs) != 0 {
			t.Fatalf("non-delivery acknowledged %+v", refs)
		}
	}
	if got := runtimeNoticeRefs(nil, window.Result{Messages: []protocol.Message{msg, msg}, Seqs: []int64{0, 1}, LastSeq: 1}, &session.NoticeBasis{}); !slices.Equal(got, []string{"origin:runtime_notice", "notice:id:" + id}) {
		t.Fatal(got)
	}
}
