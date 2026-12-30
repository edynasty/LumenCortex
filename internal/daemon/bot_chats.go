package daemon

import (
	"context"
	"errors"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/bot"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// Called under the Home lifecycle lock, after issuer and current authority
// checks. Like a Turn, a chat has no workspace scope of its own. A binding is
// fixed when a side chat is created; input cannot switch history to a new scope.
func (b *managedBot) chatOperation(ctx context.Context, c *AuthenticatedClient, p any, effect *GlobalEffect, required []string) (any, error) {
	s := b.engine.BotStore()
	var id string
	switch r := p.(type) {
	case *hostapi.BotChatListRequest:
		return b.listChats(ctx, c, r)
	case *hostapi.BotChatCreateRequest:
		if !bot.SafeText(r.Title) {
			return nil, bot.ErrInvalid
		}
		if r.BindingID != "" {
			v, err := b.binding(ctx, c, r.BindingID)
			if err != nil {
				return nil, err
			}
			if v.State != "active" || v.AuthorityRevision != b.authority.Revision {
				return nil, session.ErrBotAuthority
			}
		}
		chat, err := s.CreateBotChat(ctx, session.BotChat{ID: "side_" + newBotID(), BotID: b.id, AuthorityRevision: b.authority.Revision, Title: r.Title, BindingID: r.BindingID})
		return hostapi.BotChatResult{ChatID: chat.ID, Revision: chat.Revision}, err
	case *hostapi.BotChatHistoryRequest:
		id = r.ChatID
	case *hostapi.BotChatSendRequest:
		id = r.ChatID
	case *hostapi.BotChatArchiveRequest:
		id = r.ChatID
	case *hostapi.BotChatDeleteRequest:
		id = r.ChatID
	default:
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	chat, err := b.visibleChat(ctx, c, id)
	if err != nil {
		return nil, err
	}
	switch r := p.(type) {
	case *hostapi.BotChatHistoryRequest:
		return b.chatHistory(ctx, c, chat, r)
	case *hostapi.BotChatSendRequest:
		if chat.BindingBlocked {
			return nil, session.ErrBotAuthority
		}
		if chat.Archived {
			return nil, session.ErrBotConflict
		}
		return b.startTurn(ctx, c, r.Input, chat.BindingID, &chat, effect, required)
	case *hostapi.BotChatArchiveRequest:
		if chat.Revision != r.ExpectedRevision {
			return nil, session.ErrBotConflict
		}
		updated, err := s.SetBotChatArchived(ctx, chat, r.Archived)
		return hostapi.BotChatResult{ChatID: updated.ID, Revision: updated.Revision}, err
	case *hostapi.BotChatDeleteRequest:
		if chat.Revision != r.ExpectedRevision {
			return nil, session.ErrBotConflict
		}
		if err := s.CheckBotChatDelete(ctx, chat); err != nil {
			return nil, err
		}
		// The existing privacy path fences the source first and continues
		// unfinished cleanup when the daemon reopens. Never replay a purge.
		// The command already holds the captured grant and Home lock. Stop
		// only consumers of this Home source, after commit but before WAL
		// cleanup, including when the subsequent purge must be resumed.
		fence := func(_ context.Context, commit func() error) error {
			if err := commit(); err != nil {
				return err
			}
			if b.active != nil && b.active.watchSource == chat.SessionID {
				b.cancel("")
			}
			for _, w := range b.dispatches {
				if w.goal.Mode == "watch" && w.goal.BindingID == "" && w.goal.Source == chat.SessionID {
					w.cancel()
				}
			}
			b.engine.WakeGoals()
			return nil
		}
		if _, err := b.engine.DeleteHostSession(ctx, chat.SessionID, runtime.WorktreeCleanup{}, fence); err != nil {
			var cleanup *runtime.CleanupEffectError
			if errors.As(err, &cleanup) && cleanup.SideEffectStarted {
				return nil, bot.ErrUnknown
			}
			return nil, err
		}
		return hostapi.BotChatResult{ChatID: chat.ID, Revision: chat.Revision}, nil
	}
	return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
}

func (b *managedBot) visibleChat(ctx context.Context, c *AuthenticatedClient, id string) (session.BotChat, error) {
	chat, err := b.engine.BotStore().BotChat(ctx, b.id, b.authority.Revision, id)
	if id == hostapi.BotChatMain && errors.Is(err, session.ErrNotFound) {
		return session.BotChat{ID: id, BotID: b.id, AuthorityRevision: b.authority.Revision, Revision: 1, Title: "Main"}, nil
	}
	if err != nil {
		return session.BotChat{}, err
	}
	// A blocked binding permits navigation and erasure only, and never
	// bypasses the token's current workspace scope or the Session fence.
	if chat.BindingID != "" {
		if _, err := b.binding(ctx, c, chat.BindingID); err != nil {
			return session.BotChat{}, err
		}
	}
	return chat, b.engine.HostSessionAccess(ctx, chat.SessionID)
}

func (b *managedBot) chatView(chat session.BotChat) hostapi.BotChatView {
	v := hostapi.BotChatView{ChatID: chat.ID, Title: chat.Title, BindingID: chat.BindingID, Revision: chat.Revision, Archived: chat.Archived}
	if chat.BindingBlocked {
		v.BindingState = "blocked"
		return v
	}
	if chat.BindingID != "" {
		v.BindingState = "active"
	}
	if r := b.active; r != nil && chat.SessionID != "" && r.sessionID == chat.SessionID {
		v.TurnID, v.State = r.id, "running"
	}
	return v
}

func (b *managedBot) listChats(ctx context.Context, c *AuthenticatedClient, r *hostapi.BotChatListRequest) (hostapi.BotChatListView, error) {
	out := hostapi.BotChatListView{Chats: []hostapi.BotChatView{}}
	after := r.After
	if after == "" {
		main, err := b.visibleChat(ctx, c, hostapi.BotChatMain)
		if err != nil && !errors.Is(err, session.ErrFenced) {
			return out, err
		}
		if err == nil {
			out.Chats = append(out.Chats, b.chatView(main))
		}
		after = hostapi.BotChatMain
	}
	// The server chooses all side IDs (side_*). Consume at most a single
	// bounded window, even if the caller cannot see every binding in it.
	limit := r.Limit - len(out.Chats)
	bindings, err := b.bindings(ctx, c)
	if err != nil {
		return out, err
	}
	ids := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		if binding.AuthorityRevision == b.authority.Revision {
			ids = append(ids, binding.ID)
		}
	}
	chats, err := b.engine.BotStore().BotChats(ctx, b.id, b.authority.Revision, after, limit+1, ids)
	if err != nil {
		return out, err
	}
	for i, v := range chats {
		if i == limit {
			out.Next = after
			break
		}
		after = v.ID
		if err := b.engine.HostSessionAccess(ctx, v.SessionID); err != nil {
			if errors.Is(err, session.ErrNotFound) || errors.Is(err, session.ErrFenced) {
				continue
			}
			return out, err
		}
		out.Chats = append(out.Chats, b.chatView(v))
	}
	return out, nil
}

func chatTool(name string) string {
	switch name {
	case "read_skill", "show_card", "propose_routine":
		return name
	}
	return ""
}

func (b *managedBot) chatHistory(ctx context.Context, c *AuthenticatedClient, chat session.BotChat, r *hostapi.BotChatHistoryRequest) (hostapi.BotChatHistoryView, error) {
	out := hostapi.BotChatHistoryView{Chat: b.chatView(chat), Messages: []hostapi.BotChatMessage{}}
	if chat.SessionID == "" || chat.BindingBlocked {
		return out, nil
	}
	before := r.Before
	if before == 0 {
		before = -1
	}
	store := b.engine.BotStore()
	activity, err := store.BotChatActivity(ctx, chat.SessionID)
	if err != nil {
		return out, err
	}
	out.Chat.TurnID, out.Chat.State = activity.TurnID, activity.State
	out.Step, out.Tool = activity.Step, chatTool(activity.Tool)
	// The projection counts runtime notices and tool results too. Read one
	// bounded window, then apply the caller's limit to visible messages. A
	// fully withheld window must still advance the cursor without scanning
	// the entire Session or disclosing the missing rows.
	window := min(max(2*r.Limit, 16), 100)
	page, err := b.engine.HostMessagePage(ctx, chat.SessionID, runtime.HostMessageQuery{Before: before, Limit: window})
	if err != nil {
		return out, err
	}
	if page.Withheld != "" {
		return hostapi.BotChatHistoryView{}, session.ErrFenced
	}
	if page.HasMore {
		out.Next = page.NextBefore
	}
	cards, routines := c.Gate.Permitted(hostapi.CapCardRead), c.Gate.Permitted(hostapi.CapRoutineRead)
	var links map[int64]session.BotChatLink
	for _, row := range page.Messages {
		m := hostapi.BotChatMessage{Seq: row.Seq}
		if row.ContentState != runtime.HostContentVisible {
			if row.Omitted == "size" && (row.Kind == runtime.HostMessageAssistant || row.Kind == runtime.HostMessageUserInput) {
				m.Role, m.Truncated = "notice", true
				out.Messages = append(out.Messages, m)
			}
			continue
		}
		switch row.Kind {
		case runtime.HostMessageUserInput:
			m.Role = "user"
		case runtime.HostMessageAssistant:
			m.Role = "assistant"
		case runtime.HostMessageToolCall:
			// Private turns admit at most one call per step. Only use the
			// public identity, not arguments, tool results or display thoughts.
			m.Role = "assistant"
			if len(row.ToolCalls) == 1 {
				m.Tool = chatTool(row.ToolCalls[0].Name)
			}
			if m.Tool == "show_card" && cards || m.Tool == "propose_routine" && routines {
				if links == nil {
					links, err = store.BotChatLinks(ctx, chat.SessionID, page.NextBefore, page.Messages[len(page.Messages)-1].Seq)
					if err != nil {
						return out, err
					}
				}
				if m.Tool == "show_card" {
					m.CardID = links[m.Seq].CardID
				} else {
					m.RoutineID = links[m.Seq].RoutineID
				}
			}
		default:
			continue
		}
		m.Text = row.Text
		out.Messages = append(out.Messages, m)
	}
	if n := len(out.Messages); n > r.Limit {
		out.Messages = out.Messages[n-r.Limit:]
		out.Next = out.Messages[0].Seq
	}
	return out, b.engine.HostSessionAccess(ctx, chat.SessionID)
}
