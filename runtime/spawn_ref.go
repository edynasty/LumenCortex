package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// childSpawnRef is the admitted parent execution a child creation names. An agent-admitted parent must carry a matching
// reference from Core's dispatch; a host-internal route carries none and claims none.
func childSpawnRef(ctx context.Context, parentID string, opts AgentOptions) (*session.SpawnRef, error) {
	if opts.admission == nil {
		return nil, nil
	}
	ref, ok := session.SpawnRefFrom(ctx)
	if !ok || ref.ParentRunID == "" || ref.ParentEpoch <= 0 || ref.ToolCallID == "" || ref.ExecutionID == "" ||
		opts.admission.SessionID != parentID || ref.ParentRunID != opts.admission.RunID {
		return nil, session.ErrRunAdmission
	}
	return &ref, nil
}

// prepareSpawn builds the relation of one child creation and its launch fingerprint. With a reference it also observes
// a child the same dispatch already created: the returned ID is non-empty only then. The fingerprint names allowlisted
// launch inputs and digests the configuration; it never stores the prompt, the goal, the provider or any raw option.
func (e *Engine) prepareSpawn(ctx context.Context, parent, kind, goal, agentID string, workspace SessionRuntime, base string, child AgentOptions, ref *session.SpawnRef) (session.Relation, string, error) {
	r := session.Relation{ParentSessionID: parent, Kind: kind, SpawnRef: ref}
	if ref == nil {
		return r, "", nil
	}
	cfg, err := config.LoadSource(e.workspace, child.Source)
	if err != nil {
		return r, "", err
	}
	names := func(v []string) []string {
		n := slices.Clone(protocol.CanonicalToolNames(v))
		slices.Sort(n)
		return slices.Compact(n)
	}
	var until string
	if child.Deadline != nil {
		until = child.Deadline.UTC().Format(time.RFC3339Nano)
	}
	inputs := map[string]any{
		"version": 1, "parent": parent, "kind": kind, "spawnRef": ref,
		"goalDigest": config.Digest([]byte(goal)), "agent": agentID, "model": child.ModelRef,
		"policy": child.Policy, "allow": names(child.ToolAllowlist), "deny": names(child.ToolDenylist),
		"steps": child.MaxSteps, "batch": child.MaxToolCallsPerStep, "tokens": child.MaxTokens, "temperature": child.Temperature,
		"budget": child.Budget, "retry": child.Retry, "deadline": until, "reserve": child.DeadlineReserveSeconds,
		"eval": child.EvalEnabled, "shared": config.Digest([]byte(child.sharedEvalSession)), "lease": int64(child.sharedEvalLease),
		"cognition": child.Cognition, "parentPosture": child.parentAdmission,
		"role": config.Digest([]byte(child.SystemPrompt)), "units": config.Digest(child.WorkUnits),
		"workspace": workspace, "base": base, "effort": child.Effort,
		"childEffort": child.childEffortInputs,
		"globalCfg":   cfg.Global().Digest, "workspaceCfg": cfg.Workspace().Digest, "trusted": cfg.Effective().Trusted,
	}
	if child.Source != "" {
		inputs["source"] = child.Source
	}
	raw, err := json.Marshal(inputs)
	if err != nil {
		return r, "", err
	}
	r.SpawnDigest = config.Digest(raw)
	id, err := e.store.LookupSpawn(ctx, r)
	return r, id, err
}

// existingSpawnID is the child a refused creation found already claimed by its parent dispatch, or "".
func existingSpawnID(err error) string {
	var prev *session.ExistingSpawn
	if errors.As(err, &prev) {
		return prev.ChildID
	}
	return ""
}

// requireStartedChild refuses a claimed child that has no committed first Run: its launch result is not a success.
func requireStartedChild(row session.Session) error {
	if row.Status == "created" || row.RunEpoch <= 0 || row.CurrentRunID == "" {
		return fmt.Errorf("%w: child %s has no committed first Run", ErrChildLaunchContract, row.ID)
	}
	return nil
}
