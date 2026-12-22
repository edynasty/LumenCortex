package backend

import (
	"context"
	"errors"

	"github.com/edynasty/LumenCortex/hostapi"
)

// WP8 search cursors use their own opaque schema, independent of events.history (1.1).
const eventSearchCursorSchema = 3

type RuntimeEventSearchQuery struct {
	SessionID string `json:"sessionId"`
	Type      string `json:"type,omitempty"`
	Search    string `json:"search"`
	After     string `json:"after"`
	Limit     int    `json:"limit,omitempty"`
}

type RuntimeEventSearchPage struct {
	Events        []HostEvent `json:"events"`
	Cursor        string      `json:"cursor"`
	PrunedThrough string      `json:"prunedThrough"`
	HighWatermark string      `json:"highWatermark"`
	HasMore       bool        `json:"hasMore"`
	Reset         string      `json:"reset,omitempty"`
}

func (r *Runtime) ResumeRuntimeEvents(ctx context.Context, q RuntimeEventSearchQuery) (RuntimeEventSearchPage, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	known := r.eventKnown
	r.mu.RUnlock()
	if err != nil {
		return RuntimeEventSearchPage{}, err
	}
	result, err := h.client.WP8EventsHistorySearch(ctx, hostapi.WP8EventsHistorySearchRequest{
		Scope: h.client.Session(q.SessionID), Search: q.Search, Type: q.Type, After: q.After, Limit: q.Limit,
	})
	if reset, ok := cursorReset(err); ok {
		return RuntimeEventSearchPage{Events: []HostEvent{}, Reset: reset.Reason, PrunedThrough: reset.PrunedThrough}, nil
	}
	if err != nil {
		return RuntimeEventSearchPage{}, err
	}
	page := hostapi.EventsHistoryPage(result)
	if err := validateHistoryPageSchema(page, known, eventSearchCursorSchema); err != nil {
		return RuntimeEventSearchPage{}, err
	}
	return RuntimeEventSearchPage{
		Events: hostEvents(page.Events), Cursor: page.NextCursor, PrunedThrough: page.PrunedThrough,
		HighWatermark: page.HighWatermark, HasMore: page.HasMore,
	}, nil
}

// Health has no path, workspace location, or runtime version. The Host only reports
// symbolic database availability and currently applied resource usage and limits.
type Health = hostapi.WP8WorkspaceStorageHealthResponse

func (r *Runtime) Health(ctx context.Context) (*Health, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if errors.Is(err, ErrNoWorkspace) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	view, err := h.client.WP8WorkspaceStorageHealth(ctx, hostapi.WP8WorkspaceStorageHealthRequest{Scope: h.client.Workspace()})
	if err != nil {
		return nil, err
	}
	if view.Database.Kind != "workspace_store" {
		view.Database.Kind = "unavailable"
	}
	return &view, nil
}

type Skill struct {
	hostapi.WP8SkillCatalogItem
	Basis string `json:"basis"`
}

type SkillContentIdentity struct {
	CatalogScope string `json:"catalogScope"`
	SkillScope   string `json:"skillScope"`
	Source       string `json:"source"`
	ID           string `json:"id"`
	Basis        string `json:"basis"`
}

// Skills collects the Host's pages under a single owner and forwards each item's catalog basis.
// A refusal of any page is returned, never presented as a complete or mixed catalog.
func (r *Runtime) Skills(ctx context.Context, scope string) ([]Skill, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	req := hostapi.WP8SkillsListRequest{Scope: h.client.Workspace(), CatalogScope: scope, Limit: 200}
	items := []Skill{}
	for {
		page, err := h.client.WP8SkillsList(ctx, req)
		if err != nil {
			return nil, err
		}
		if page.IncompleteReason != "" {
			return nil, hostapi.NewError(hostapi.CodeUnavailable, page.IncompleteReason)
		}
		for _, item := range page.Items {
			items = append(items, Skill{WP8SkillCatalogItem: item, Basis: page.Basis})
		}
		if !page.HasMore {
			return items, nil
		}
		if page.Next == "" || page.Next == req.Cursor {
			return nil, hostapi.NewError(hostapi.CodeInternal, "skill catalog cursor did not advance")
		}
		req.Cursor = page.Next
	}
}

func (r *Runtime) SkillContent(ctx context.Context, identity SkillContentIdentity) (string, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return "", err
	}
	view, err := h.client.WP8SkillsContent(ctx, hostapi.WP8SkillsContentRequest{
		Scope: h.client.Workspace(), CatalogScope: identity.CatalogScope, SkillScope: identity.SkillScope,
		Source: identity.Source, ID: identity.ID, Basis: identity.Basis,
	})
	return view.Content, err
}
