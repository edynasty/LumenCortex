package session

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"time"

	"github.com/edynasty/LumenCortex/config"
)

// LaunchBinding is the managed workspace a child's first Run may use. It holds no Git head: that is not authority.
type LaunchBinding struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Branch string `json:"branch,omitempty"`
	Base   string `json:"base,omitempty"`
	Owner  string `json:"owner,omitempty"`
}

// ChildLaunchContract is the immutable basis of a native child's first Run, recorded with its reservation. It holds only
// the observable launch facts: never a goal, a prompt, instructions, provider options or credentials.
type ChildLaunchContract struct {
	Version             int                `json:"version"`
	ChildID             string             `json:"childId"`
	ParentID            string             `json:"parentId"`
	Kind                string             `json:"kind"`
	Agent               string             `json:"agent"`
	Source              string             `json:"source,omitempty"`
	Model               string             `json:"model"`
	RoleDigest          string             `json:"roleDigest"`
	RouteDigest         string             `json:"routeDigest,omitempty"`
	Policy              string             `json:"policy"`
	SpawnRef            *SpawnRef          `json:"spawnRef,omitempty"`
	Tools               []string           `json:"tools"`
	ExtensionMethods    []string           `json:"extensionMethods,omitempty"`
	Deny                []string           `json:"deny"`
	NoDelegation        bool               `json:"noDelegation"`
	NoMCP               bool               `json:"noMcp"`
	EvalEnabled         bool               `json:"evalEnabled"`
	EvalKernelDigest    string             `json:"evalKernelDigest,omitempty"`
	EvalLeaseNanos      int64              `json:"evalLeaseNanos,omitempty"`
	CognitionCeiling    bool               `json:"cognitionCeiling"`
	MaxSteps            int                `json:"maxSteps"`
	MaxToolCallsPerStep int                `json:"maxToolCallsPerStep"`
	MaxTokens           int                `json:"maxTokens"`
	Temperature         *float64           `json:"temperature,omitempty"`
	Budget              config.Budget      `json:"budget"`
	Deadline            *time.Time         `json:"deadline,omitempty"`
	Effort              string             `json:"effort"`
	AutoCeiling         string             `json:"autoCeiling"`
	Cache               string             `json:"cache"`
	Workspace           LaunchBinding      `json:"workspace"`
	ChildEffort         *ChildEffortPolicy `json:"childEffort,omitempty"`
}

const maxChildLaunchBytes = 64 << 10

// validChildLaunch checks the shape a contract can take. It never trusts a value for authority beyond its own format.
func validChildLaunch(c ChildLaunchContract) error {
	bad := func(why string) error { return fmt.Errorf("%w: %s", ErrChildLaunchContract, why) }
	if c.Version != 1 {
		return bad("unknown version")
	}
	for _, id := range []string{c.ChildID, c.ParentID, c.Agent, c.Model, c.RoleDigest} {
		if id == "" {
			return bad("missing identity")
		}
	}
	if !(c.Kind == "subagent" && c.Policy == "read-only" || c.Kind == "execution" && c.Policy == "workspace" && c.Workspace.Kind == "worktree") {
		return bad("invalid kind or policy")
	}
	if c.Workspace.Kind != "local" && c.Workspace.Kind != "worktree" {
		return bad("unknown workspace kind")
	}
	if !filepath.IsAbs(c.Workspace.Path) || filepath.Clean(c.Workspace.Path) != c.Workspace.Path {
		return bad("invalid workspace path")
	}
	if c.Workspace.Kind == "worktree" {
		if c.Kind == "execution" && c.Workspace.Owner != c.ChildID {
			return bad("execution worktree not owned by child")
		}
		if c.Kind == "subagent" && (c.Policy != "read-only" || c.Workspace.Owner == "") {
			return bad("borrowed worktree outside a read-only child")
		}
	} else if c.Workspace.Base != "" || c.Workspace.Branch != "" || c.Workspace.Owner != "" {
		return bad("local binding with worktree fields")
	}
	if !c.NoDelegation || !c.NoMCP {
		return bad("delegation or MCP granted")
	}
	if c.EvalKernelDigest != "" {
		if !c.EvalEnabled || checkDigest("eval kernel", c.EvalKernelDigest) != nil || c.EvalLeaseNanos <= 0 || c.EvalLeaseNanos > int64(time.Hour) {
			return bad("invalid shared eval grant")
		}
	} else if c.EvalLeaseNanos != 0 {
		return bad("lease without shared kernel")
	}
	if err := checkDigest("role digest", c.RoleDigest); err != nil {
		return bad("role digest")
	}
	if c.RouteDigest != "" {
		if err := checkDigest("route digest", c.RouteDigest); err != nil {
			return bad("route digest")
		}
	}
	finite := func(v float64) bool { return v >= 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }
	if !finite(c.Budget.CostWarningUSD) || !finite(c.Budget.CostLimitUSD) || c.Budget.MaxToolCalls < 0 ||
		c.Budget.MaxModelRequests < 0 || c.Budget.TokenBudget < 0 {
		return bad("malformed budget")
	}
	if c.Temperature != nil && (math.IsNaN(*c.Temperature) || math.IsInf(*c.Temperature, 0)) {
		return bad("malformed temperature")
	}
	if c.Deadline != nil {
		if _, offset := c.Deadline.Zone(); offset != 0 || c.Deadline.IsZero() {
			return bad("invalid absolute UTC deadline")
		}
	}
	if c.Tools == nil {
		return bad("missing tool ceiling")
	}
	if !config.Effort(c.AutoCeiling).IsLevel() || (c.Effort != "" && c.Effort != string(config.EffortAuto) && !config.Effort(c.Effort).IsLevel()) {
		return bad("invalid effort policy")
	}
	if c.ChildEffort != nil && !c.ChildEffort.valid(config.Effort(c.Effort)) {
		return bad("invalid child effort binding")
	}
	if len(c.ExtensionMethods) != 0 && !slices.Contains(c.Tools, "use_extension") {
		return bad("extension methods without a gateway")
	}
	for _, list := range [][]string{c.Tools, c.Deny, c.ExtensionMethods} {
		if !slices.IsSorted(list) {
			return bad("unsorted tool list")
		}
		for _, name := range list {
			if err := checkLooseRef("tool name", name, true); err != nil {
				return bad("invalid tool name")
			}
		}
		for i := 1; i < len(list); i++ {
			if list[i] == list[i-1] {
				return bad("duplicate tool")
			}
		}
	}
	return nil
}

// saveChildLaunch records the contract of a native child on its own row. It runs in the creation transaction, so the
// contract, the child and its edge commit or roll back together.
func saveChildLaunch(ctx context.Context, q querier, id string, r Relation) error {
	c := *r.Launch
	if err := validChildLaunch(c); err != nil {
		return err
	}
	if c.RouteDigest == "" {
		return fmt.Errorf("%w: a new contract records its model route", ErrChildLaunchContract)
	}
	sameRef := (c.SpawnRef == nil && r.SpawnRef == nil) || (c.SpawnRef != nil && r.SpawnRef != nil && *c.SpawnRef == *r.SpawnRef)
	if c.ChildID != id || r.ChildSessionID != id || c.ParentID != r.ParentSessionID || c.Kind != r.Kind || !sameRef {
		return fmt.Errorf("%w: contract does not name the inserted child", ErrChildLaunchContract)
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if len(raw) > maxChildLaunchBytes {
		return fmt.Errorf("%w: contract exceeds %d bytes", ErrChildLaunchContract, maxChildLaunchBytes)
	}
	res, err := q.ExecContext(ctx, `UPDATE sessions SET contract_version = 1, contract_digest = ?, contract_json = ? WHERE id = ? AND contract_version = 0`,
		config.Digest(raw), string(raw), id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return fmt.Errorf("%w: child %s already has a contract", ErrChildLaunchContract, id)
	}
	return nil
}

// ChildLaunch reads and verifies the launch contract of a child. A child without one returns nil: it has no recorded
// basis and may not start a Run from one.
func (s *Store) ChildLaunch(ctx context.Context, id string) (*ChildLaunchContract, error) {
	return childLaunch(ctx, s.db, id)
}

// childLaunch reads a child's contract through q, so a caller can read it inside its own transaction.
func childLaunch(ctx context.Context, q rowQuerier, id string) (*ChildLaunchContract, error) {
	var version int
	var digest, body, parent, kind, metadata sql.NullString
	err := q.QueryRowContext(ctx, `SELECT s.contract_version,s.contract_digest,s.contract_json,r.parent_session_id,r.kind,r.metadata_json
		FROM sessions s LEFT JOIN session_relations r ON r.child_session_id=s.id WHERE s.id=?`, id).Scan(&version, &digest, &body, &parent, &kind, &metadata)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if version == 0 {
		return nil, nil
	}
	if version != 1 || !digest.Valid || !body.Valid || len(body.String) > maxChildLaunchBytes {
		return nil, fmt.Errorf("%w: unverifiable contract", ErrChildLaunchContract)
	}
	if config.Digest([]byte(body.String)) != digest.String {
		return nil, fmt.Errorf("%w: contract digest mismatch", ErrChildLaunchContract)
	}
	var c ChildLaunchContract
	dec := json.NewDecoder(bytes.NewReader([]byte(body.String)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrChildLaunchContract, err)
	}
	if err := validChildLaunch(c); err != nil {
		return nil, err
	}
	// A missing zero-valued policy must not decode as an explicit unlimited one.
	canonical, err := json.Marshal(c)
	if err != nil || string(canonical) != body.String {
		return nil, fmt.Errorf("%w: noncanonical or incomplete contract", ErrChildLaunchContract)
	}
	if c.ChildID != id || c.ParentID != parent.String || c.Kind != kind.String {
		return nil, fmt.Errorf("%w: edge does not match the contract", ErrChildLaunchContract)
	}
	var edge struct {
		Ref *SpawnRef `json:"spawnRef"`
	}
	if !metadata.Valid || json.Unmarshal([]byte(metadata.String), &edge) != nil || (edge.Ref == nil) != (c.SpawnRef == nil) || (edge.Ref != nil && *edge.Ref != *c.SpawnRef) {
		return nil, fmt.Errorf("%w: parent execution does not match the contract", ErrChildLaunchContract)
	}
	return &c, nil
}
