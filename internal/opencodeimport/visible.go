package opencodeimport

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/chatimport"
	"github.com/edynasty/LumenCortex/pluginapi"
)

// In v1 assistant.summary is a compaction flag, but user.summary contains
// UI diff metadata. Never import either summary or reject the user's prompt.
type summaryFlag bool

func (s *summaryFlag) UnmarshalJSON(raw []byte) error {
	*s = string(raw) == "true"
	return nil
}

type visiblePart struct {
	ID, SessionID, MessageID, Type, Text string
	Synthetic, Ignored                  bool
}

type message struct {
	id, role, model string
	created         int64
	text            []string
	inline          []visiblePart
}

type projection struct {
	header   *header
	out      *pluginapi.ImportTranscript
	byID     map[string]*message
	messages []*message
}

// The only projected payload is text on a visible user or assistant message.
// Synthetic prompts, tool parts, retries, compaction summaries, provider
// metadata and reasoning never become text, even when an adjacent part does.
func (p *projection) add(msg, part, kind string, raw []byte) error {
	if part == "" {
		var info struct {
			ID, SessionID, Role, Text, ModelID, ProviderID string
			Model                                         struct{ ID, ModelID, ProviderID string }
			Summary                                       summaryFlag
			Synthetic, Ignored                            bool
			Time                                          struct{ Created int64 }
			Error, Retry                                  *struct{}
			Content                                       []visiblePart
		}
		if err := json.Unmarshal(raw, &info); err != nil {
			p.out.Malformed++
			return nil
		}
		if (info.ID != "" && info.ID != msg) || (info.SessionID != "" && info.SessionID != p.header.ID) || p.byID[msg] != nil {
			return errSelection
		}
		role := cmp.Or(kind, info.Role)
		m := &message{id: msg, created: info.Time.Created}
		p.byID[msg] = m
		p.messages = append(p.messages, m)
		if (role != "user" && role != "assistant") || bool(info.Summary) || info.Error != nil || info.Retry != nil || info.Synthetic || info.Ignored {
			p.out.Stats.HiddenMessages++
			return nil
		}
		m.role = role
		if role == "assistant" {
			m.model = cmp.Or(info.ModelID, info.Model.ID, info.Model.ModelID)
			if provider := cmp.Or(info.ProviderID, info.Model.ProviderID); provider != "" && m.model != "" {
				m.model = provider + "/" + m.model
			}
			if p.header.v2 {
				m.inline = info.Content
			}
		} else if p.header.v2 && info.Text != "" {
			m.text = append(m.text, info.Text)
		}
		return nil
	}
	m := p.byID[msg]
	if m == nil || m.role == "" || (p.header.v2 && m.role != "assistant") {
		return nil
	}
	var v visiblePart
	if err := json.Unmarshal(raw, &v); err != nil {
		p.out.Malformed++
		return nil
	}
	if (v.ID != "" && v.ID != part) || (v.SessionID != "" && v.SessionID != p.header.ID) || (v.MessageID != "" && v.MessageID != msg) {
		return errSelection
	}
	if r := p.header.Revert; r.MessageID == msg && r.PartID != "" && part >= r.PartID {
		return nil
	}
	if v.Type == "" {
		v.Type = kind
	}
	p.text(m, v)
	return nil
}

func (p *projection) text(m *message, part visiblePart) {
	switch {
	case part.Type == "reasoning":
		p.out.Stats.ThinkingBlocks++
	case part.Type == "text" && !part.Synthetic && !part.Ignored && strings.TrimSpace(part.Text) != "":
		m.text = append(m.text, part.Text)
	default:
		p.out.Stats.HiddenMessages++
	}
}

func (p *projection) finish() error {
	if !p.header.v2 {
		// Legacy split files have no sequence column. Ascending ids break
		// ties when multiple messages have the same millisecond timestamp.
		slices.SortStableFunc(p.messages, func(a, b *message) int { return cmp.Compare(a.created, b.created) })
	}
	revert := p.header.Revert
	for i, m := range p.messages {
		cut := m.id == revert.MessageID
		if cut && (revert.PartID == "" || p.header.v2) {
			p.out.OffBranch = len(p.messages) - i
			break
		}
		if len(m.text) == 0 {
			for _, v := range m.inline {
				p.text(m, v)
			}
		}
		if len(m.text) > 0 {
			chatimport.AddMessage(p.out, m.role, strings.Join(m.text, "\n"), time.Time{})
			if m.role == "assistant" && m.model != "" {
				p.out.Model = chatimport.Clip(m.model, 256)
			}
		}
		if cut {
			p.out.OffBranch = len(p.messages) - i - 1
			break
		}
	}
	if revert.MessageID != "" && p.byID[revert.MessageID] == nil {
		return errors.New("OpenCode revert boundary is missing")
	}
	p.out.Stats.Rows = len(p.out.Messages)
	if p.header.ParentID == "" && len(p.out.Messages) == 0 {
		return errors.New("OpenCode session has no visible messages")
	}
	return nil
}
