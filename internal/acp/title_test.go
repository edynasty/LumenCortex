package acp

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestAsyncTitleAfterPromptReply(t *testing.T) {
	release := make(chan struct{})
	finish := sync.OnceFunc(func() { close(release) })
	defer finish()
	p := factoryPeer(t, func(m config.ResolvedModel) (protocol.Provider, error) {
		return testProvider(func(req protocol.ProviderRequest) protocol.ProviderResponse {
			if m.Ref == "local/second" {
				<-release
				if len(req.Messages) != 2 || req.Messages[1].Content != "Inspect parser" {
					t.Error("title saw more than the original first line")
				}
				return textAnswer("Parser inspection")
			}
			return textAnswer("done")
		}), nil
	})
	setConfig(t, `{"model":"local/m","title":{"model":"local/second"},"providers":{"local":{"models":{"m":{"limit":{"context":64000,"output":2048}},"second":{}}}}}`)
	id := p.newSession(`[]`)
	p.ask(id, `{"type":"text","text":"Inspect parser\nsecond line"}`)
	if got := p.finish("end_turn"); !strings.Contains(got, `"title":"Inspect parser"`) {
		t.Fatal("missing initial session label")
	}
	finish()
	f := p.read("session_info_update")
	var notice struct {
		SessionID string
		Update    struct{ Title, UpdatedAt string }
	}
	if json.Unmarshal(f.Params, &notice) != nil || notice.SessionID != id || notice.Update.Title != "Parser inspection" {
		t.Fatalf("wrong asynchronous update: %s", f.Params)
	}
	p.send(`{"jsonrpc":"2.0","id":4,"method":"session/list"}`)
	var list struct {
		Sessions []struct{ Title, UpdatedAt string }
	}
	if json.Unmarshal(p.read(`"id":4`).Result, &list) != nil || len(list.Sessions) != 1 || list.Sessions[0] != notice.Update {
		t.Fatalf("list disagrees with committed title: %+v", list)
	}
}
