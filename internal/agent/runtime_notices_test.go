package agent

import (
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestRuntimeNoticeRefsRejectTextImpersonationAndWithholding(t *testing.T) {
	id := strings.Repeat("a", 32)
	content := "[runtime]\n{\"notificationId\":\"" + id + "\"}"
	msg := protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: content}
	for _, m := range []protocol.Message{{Role: "tool", Content: content}, {Role: "user", Content: content}, {Role: "assistant", Origin: protocol.OriginRuntimeNotice, Content: content}, window.Withhold(msg)} {
		if refs := runtimeNoticeRefs(nil, window.Result{Messages: []protocol.Message{m}}, &session.NoticeBasis{}); len(refs) != 0 {
			t.Fatalf("non-delivery acknowledged %+v", refs)
		}
	}
	if got := runtimeNoticeRefs(nil, window.Result{Messages: []protocol.Message{msg, msg}}, &session.NoticeBasis{}); !slices.Equal(got, []string{"origin:runtime_notice", "notice:id:" + id}) {
		t.Fatal(got)
	}
	if !receiptBoundaryOrigin(msg.Origin) || receiptBoundaryOrigin("") {
		t.Fatal("receipt boundary is not typed")
	}
}
