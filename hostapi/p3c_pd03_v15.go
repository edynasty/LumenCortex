package hostapi

import "unicode/utf8"

const (
	// MaxMembershipConfirmIDs bounds the number of keys one confirmation snapshot can prove.
	MaxMembershipConfirmIDs = 50
	// MaxSessionIDBytes bounds each opaque session ID, measured in UTF-8 bytes.
	MaxSessionIDBytes = 128
)

type SessionMembershipConfirmRequest struct {
	Scope      Scope    `json:"scope"`
	SessionIDs []string `json:"sessionIds"`
}

type SessionMembershipStatus string

const (
	MembershipPresent SessionMembershipStatus = "present"
	MembershipAbsent  SessionMembershipStatus = "absent"
	MembershipFenced  SessionMembershipStatus = "fenced"
	MembershipUnknown SessionMembershipStatus = "unknown"
)

type SessionMembershipEntry struct {
	SessionID        string                  `json:"sessionId"`
	Status           SessionMembershipStatus `json:"status"`
	ResourceRevision string                  `json:"resourceRevision,omitempty"`
}

type SessionMembershipConfirmResponse struct {
	WorkspaceID string                   `json:"workspaceId"`
	Entries     []SessionMembershipEntry `json:"entries"`
}

// Validate rejects out-of-contract batches without normalizing opaque session identities.
func (r SessionMembershipConfirmRequest) Validate() error {
	if r.Scope.WorkspaceID == "" || r.Scope.SessionID != "" {
		return NewError(CodeInvalidArgument, "membership confirmation requires only scope.workspaceId")
	}
	if len(r.SessionIDs) < 1 || len(r.SessionIDs) > MaxMembershipConfirmIDs {
		return NewError(CodeInvalidArgument, "membership confirmation requires 1 to 50 session IDs")
	}
	seen := make(map[string]struct{}, len(r.SessionIDs))
	for _, id := range r.SessionIDs {
		if id == "" || len(id) > MaxSessionIDBytes || !utf8.ValidString(id) {
			return NewError(CodeInvalidArgument, "each session ID must contain 1 to 128 UTF-8 bytes")
		}
		if _, exists := seen[id]; exists {
			return NewError(CodeInvalidArgument, "membership confirmation requires unique session IDs")
		}
		seen[id] = struct{}{}
	}
	return nil
}
