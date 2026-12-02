package backend

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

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

// CreateSessionWithContext creates a session with context attachments through the Engine (the
// session's contextPaths metadata has no Host write) and answers with its Host row.
func (r *Runtime) CreateSessionWithContext(ctx context.Context, goal string, paths []string) (Session, error) {
	id, err := r.createSessionWithContext(ctx, goal, paths)
	if err != nil {
		return Session{}, err
	}
	return r.GetSession(ctx, id)
}

func (r *Runtime) createSessionWithContext(ctx context.Context, goal string, paths []string) (string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.engine == nil {
		return "", ErrNoWorkspace
	}
	normalized, err := normalizeContextPaths(r.workspace, paths)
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
	handle, err := r.engine.NewSession(ctx, lcx.SessionOptions{Goal: goal, Input: input, Metadata: metadata})
	if err != nil {
		return "", err
	}
	return handle.ID, nil
}
