package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

const maxContextPaths = 32

func normalizeContextPaths(workspace string, paths []string) ([]string, error) {
	if strings.TrimSpace(workspace) == "" {
		return nil, ErrNoWorkspace
	}
	workspaceAbs, err := filepath.Abs(workspace)
	if err != nil {
		return nil, err
	}
	workspaceReal, err := filepath.EvalSymlinks(workspaceAbs)
	if err != nil {
		return nil, err
	}

	out := make([]string, 0, min(len(paths), maxContextPaths))
	seen := map[string]bool{}
	for _, input := range paths {
		if len(out) >= maxContextPaths {
			break
		}
		input = strings.TrimSpace(input)
		if input == "" {
			continue
		}
		candidate := input
		if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(workspaceAbs, candidate)
		}
		candidate, err = filepath.Abs(candidate)
		if err != nil {
			return nil, err
		}
		real, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(workspaceReal, real)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("context path escapes workspace: %s", input)
		}
		rel = filepath.ToSlash(rel)
		if rel == "." || seen[rel] {
			continue
		}
		seen[rel] = true
		out = append(out, rel)
	}
	return out, nil
}

func (r *Runtime) NormalizeContextPaths(paths []string) ([]string, error) {
	r.mu.RLock()
	workspace := r.workspace
	r.mu.RUnlock()
	return normalizeContextPaths(workspace, paths)
}

// NormalizeContextPathsOwned normalizes paths a caller collected for owner, typically across a native
// dialog during which the workspace can be switched (A -> B, or A -> B -> A, which installs a new
// generation of A). Paths chosen for another owner are refused rather than resolved against the
// workspace that is open now.
func (r *Runtime) NormalizeContextPathsOwned(owner WorkspaceOwner, paths []string) ([]string, error) {
	r.mu.RLock()
	workspace, generation := r.workspace, r.generation
	r.mu.RUnlock()
	if workspace == "" {
		return nil, ErrNoWorkspace
	}
	if workspace != owner.Workspace || generation != owner.Generation {
		return nil, ErrWorkspaceChanged
	}
	return normalizeContextPaths(owner.Workspace, paths)
}

// CreateSessionWithContext creates a session with context attachments through the Engine (the
// session's contextPaths metadata has no Host write) and answers with its Host row.
func (r *Runtime) CreateSessionWithContext(ctx context.Context, goal string, paths []string) (Session, error) {
	id, err := r.createSessionWithContext(ctx, goal, paths)
	if err != nil {
		return Session{}, err
	}
	return r.createdRow(ctx, id, goal), nil
}

// createdRow is the Host row of a session this call created. The session exists once Core wrote it: a
// failed read of its row keeps the session's identity and the goal it was created with, everything else
// unknown, rather than report a failure the page would answer by creating it again (HB-D11).
func (r *Runtime) createdRow(ctx context.Context, id, goal string) Session {
	if row, err := r.GetSession(ctx, id); err == nil {
		return row
	}
	return Session{ID: id, Kind: "thread", Goal: goal}
}

// createdRowPinned reads a newly created session's row ONLY through the pinned Host generation
// that persisted it (R3 E): if the workspace switched after creation, it never queries the new
// workspace's Host and returns the persisted identity instead.
func (r *Runtime) createdRowPinned(ctx context.Context, pin workspacePin, id, goal string) Session {
	r.mu.RLock()
	same := r.generation == pin.generation && r.host == pin.host && r.host != nil
	if !same {
		r.mu.RUnlock()
		return Session{ID: id, Kind: "thread", Goal: goal}
	}
	row, err := pin.host.sessionRow(ctx, id)
	r.mu.RUnlock()
	if err == nil {
		return row
	}
	return Session{ID: id, Kind: "thread", Goal: goal}
}

// composerFits refuses, before anything is written, a goal and first message Core could not carry
// through the Host (HB-D11): a create whose encoded text exceeds the Host's request bound would leave a
// session whose row no page can hold. createEnvelopeBytes leaves room for the request's other fields.
func composerFits(goal, input string) error {
	encoded, err := json.Marshal([2]string{goal, input})
	if err != nil {
		return err
	}
	if len(encoded)+createEnvelopeBytes > hostapi.MaxRequestBytes {
		return ErrGoalTooLarge
	}
	return nil
}

const createEnvelopeBytes = 64 << 10

func (r *Runtime) createSessionWithContext(ctx context.Context, goal string, paths []string) (string, error) {
	pin, err := r.pinWorkspace()
	if err != nil {
		return "", err
	}
	return r.createSessionWithContextPinned(ctx, pin, goal, paths)
}

func (r *Runtime) createSessionWithContextPinned(ctx context.Context, pin workspacePin, goal string, paths []string) (string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.engine == nil {
		return "", r.noEngineLocked()
	}
	if r.generation != pin.generation || r.engine != pin.engine {
		return "", ErrWorkspaceChanged
	}
	normalized, err := normalizeContextPaths(pin.workspace, paths)
	if err != nil {
		return "", err
	}

	metadata := map[string]any{}
	if len(normalized) > 0 {
		metadata["contextPaths"] = normalized
	}
	// The first user row carries the goal and its context attachments; Core writes
	// it in the transaction that creates the session.
	input := ""
	if len(normalized) > 0 {
		var prompt strings.Builder
		prompt.WriteString(strings.TrimSpace(goal))
		prompt.WriteString("\n\nWorkspace context attachments:\n")
		for _, path := range normalized {
			prompt.WriteString("- @")
			prompt.WriteString(path)
			prompt.WriteByte('\n')
		}
		input = strings.TrimSpace(prompt.String())
	}
	if err := composerFits(goal, input); err != nil {
		return "", err
	}
	handle, err := pin.engine.NewSession(ctx, lcx.SessionOptions{Goal: goal, Input: input, Metadata: metadata})
	if err != nil {
		return "", err
	}
	return handle.ID, nil
}
