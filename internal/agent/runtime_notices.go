package agent

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

type runtimeNoticeStore interface {
	AppendTaskNotices(context.Context, string) ([]session.RuntimeRow, session.NoticeBasis, error)
}

func runtimeNoticeRefs(refs []string, built window.Result, basis *session.NoticeBasis) []string {
	for i, m := range built.Messages {
		if m.Role != "user" || m.Origin != protocol.OriginRuntimeNotice || m.Content == window.WithheldContent || m.Content == session.RetiredContextDelta {
			continue
		}
		// Window.Build selects a contiguous transcript suffix after the system and state.
		seq := built.LastSeq - int64(len(built.Messages)-1-i)
		basis.Visible = append(basis.Visible, session.ProjectedNotice{Seq: seq, Content: m.Content})
		if !slices.Contains(refs, "origin:runtime_notice") {
			refs = append(refs, "origin:runtime_notice")
		}
		_, body, ok := strings.Cut(m.Content, "\n")
		if !ok || session.IsContextDelta(m) { // an update's body is Task State text, never a notice
			continue
		}
		var notice struct {
			ID string `json:"notificationId"`
		}
		if json.Unmarshal([]byte(body), &notice) != nil || len(notice.ID) != 32 {
			continue
		}
		if _, err := hex.DecodeString(notice.ID); err != nil {
			continue
		}
		basis.Visible[len(basis.Visible)-1].ID = notice.ID
		ref := "notice:id:" + notice.ID
		if !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	return refs
}
