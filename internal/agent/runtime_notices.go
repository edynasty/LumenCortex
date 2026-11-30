package agent

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
	"slices"
	"strings"
)

type runtimeNoticeStore interface {
	AppendTaskNotices(context.Context, string) ([]session.RuntimeRow, error)
}

func runtimeNoticeRefs(refs []string, built window.Result) []string {
	for _, m := range built.Messages {
		if m.Role != "user" || m.Origin != protocol.OriginRuntimeNotice || m.Content == window.WithheldContent {
			continue
		}
		if !slices.Contains(refs, "origin:runtime_notice") {
			refs = append(refs, "origin:runtime_notice")
		}
		_, body, ok := strings.Cut(m.Content, "\n")
		if !ok {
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
		ref := "notice:id:" + notice.ID
		if !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	return refs
}
