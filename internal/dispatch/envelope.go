package dispatch

import (
	"slices"
	"strings"
)

// EnvelopeSpec is the sealed upper bound, not a mutable order template. The
// Target supplies configuration and verification proofs at approval time.
type EnvelopeSpec struct {
	ProfileDigests      map[string]string   `json:"profileDigests,omitempty"`
	NetworkPolicy       string              `json:"networkPolicy"`
	GoalID              string              `json:"goalId"`
	BindingID           string              `json:"bindingId"`
	TargetRef           string              `json:"targetRef"`
	AllowedPaths        []string            `json:"allowedPaths"`
	ReadOnlyPaths       []string            `json:"readOnlyPaths"`
	ProtectedPaths      []string            `json:"protectedPaths"`
	AllowedHarnesses    []string            `json:"allowedHarnesses"`
	AllowedProfiles     []string            `json:"allowedProfiles"`
	MaxCognitionMode    string              `json:"maxCognitionMode"`
	AllowSeatManagement bool                `json:"allowSeatManagement"`
	AllowAutoMerge      bool                `json:"allowAutoMerge"`
	MaxPerOrderLimits   Limits              `json:"maxPerOrderLimits"`
	MaxPublishVerifyMS  int64               `json:"maxPublishVerifyMs"`
	Activation          string              `json:"activation"`
	Model               string              `json:"model,omitempty"`
	Mode                string              `json:"mode,omitempty"`
	ExpiresMS           int64               `json:"expiresMs"`
	Candidate           *Candidate          `json:"candidate"`
	Delivery            bool                `json:"delivery"`
	FinalSHA256         string              `json:"finalSha256,omitempty"`
	DeliveryPolicy      string              `json:"deliveryPolicy,omitempty"`
	BaselineAcceptance  *BaselineAcceptance `json:"baselineAcceptance,omitempty"`
	ConfigDigest        string              `json:"configDigest,omitempty"`
	ExternalDigest      string              `json:"externalDigest,omitempty"`
}

type Envelope struct {
	EnvelopeSpec
	ID, Digest, BotID, ClientID, Generation, Actor, WorkspaceID, Incarnation, State, Reason string
	AuthorityRevision, ScopeGeneration, Revision                                            int64
}

type EnvelopeCommand struct {
	WorkspaceID, Incarnation                                    string
	ScopeGeneration                                             int64
	Action, OperationID, IntentDigest, BotID, Actor, ID, Digest string
	AuthorityRevision, Revision, GoalRevision                   int64
	Spec                                                        EnvelopeSpec
}

type EnvelopeReceipt struct {
	ID, GoalID, State, Digest string
	Revision, ExpiresMS       int64
}

// The control model can select less work, never an issuer, work unit,
// branch, routing policy, approval epoch or a different business criterion.
type Derivation struct {
	SeatID        string   `json:"seatId,omitempty"`
	SeatRevision  int64    `json:"seatRevision,omitempty"`
	CognitionMode string   `json:"cognitionMode,omitempty"`
	ProfileID     string   `json:"-"`
	EnvelopeID    string   `json:"envelopeId"`
	Revision      int64    `json:"expectedRevision"`
	Objective     string   `json:"objective"`
	Harness       string   `json:"harness"`
	Paths         []string `json:"paths"`
	GuardChecks   []string `json:"guardChecks,omitempty"`
	Limits        *Limits  `json:"limits,omitempty"`
}

func (e Envelope) ApprovalDigest() string {
	e.Digest, e.State, e.Reason, e.Revision = "", "", "", 0
	return versionedDigest(e)
}

func (p EnvelopeSpec) Canonical() EnvelopeSpec {
	p.AllowedPaths = canonicalSet(p.AllowedPaths)
	p.ReadOnlyPaths = canonicalSet(p.ReadOnlyPaths)
	p.ProtectedPaths = canonicalSet(p.ProtectedPaths)
	p.AllowedHarnesses = canonicalSet(p.AllowedHarnesses)
	p.AllowedProfiles = canonicalSet(p.AllowedProfiles)
	p.Candidate = CanonicalSpec(Spec{Candidate: p.Candidate}).Candidate
	return p
}

func (p EnvelopeSpec) Valid(ms int64) bool {
	if p.NetworkPolicy != "disabled" || p.TargetRef != "refs/lcx/delivery/"+p.GoalID || !idPattern.MatchString(p.GoalID) || !idPattern.MatchString(p.BindingID) || p.ExpiresMS <= ms || p.ExpiresMS-ms > 365*86400000 || p.MaxPerOrderLimits.DeadlineMS > p.ExpiresMS || p.MaxPerOrderLimits.DeadlineMS <= ms || p.MaxPublishVerifyMS < 0 || p.MaxPublishVerifyMS > 86400000 || p.AllowAutoMerge && (!p.Delivery || p.MaxPublishVerifyMS == 0) || !p.validProfiles() || !p.Candidate.Valid(p.FinalSHA256) || p.Delivery && (p.Candidate.Mode != "checks" || !digestPattern.MatchString(p.DeliveryPolicy)) {
		return false
	}
	if len(p.AllowedHarnesses) == 0 || len(p.AllowedHarnesses) > 2 || len(p.AllowedPaths) > 32 || len(p.ReadOnlyPaths) > 256 || len(p.ProtectedPaths) > 256 {
		return false
	}
	for _, set := range [][]string{p.AllowedPaths, p.ReadOnlyPaths, p.ProtectedPaths} {
		for _, path := range set {
			if !validPath(path) {
				return false
			}
		}
	}
	for _, dep := range p.Candidate.ReadDeps {
		if !InScope(dep, p.AllowedPaths) && !InScope(dep, p.ReadOnlyPaths) {
			return false
		}
	}
	if p.MaxPerOrderLimits.ExternalFallback != slices.Contains(p.AllowedHarnesses, OMP) {
		return false
	}
	for _, h := range p.AllowedHarnesses {
		s := p.Template(h, p.Candidate.BaseOID)
		// Validate an envelope's maximal order without inventing an executable ID.
		s.EnvelopeID, s.WorkUnitID, s.ContractRev = "validate", "validate", 1
		if ValidateSpec(s, ms) != nil || !digestPattern.MatchString(p.Fingerprint(h)) {
			return false
		}
	}
	return true
}

func (p EnvelopeSpec) Fingerprint(h string) string {
	if h == OMP {
		return p.ExternalDigest
	}
	return p.ConfigDigest
}

// Template is also used to pin the Target route before any execution exists.
func (p EnvelopeSpec) Template(h, base string) Spec {
	c := *p.Candidate
	c.BaseOID = base
	c.ProtectedPaths = append(slices.Clone(c.ProtectedPaths), p.ProtectedPaths...)
	c.ReadDeps = append(slices.Clone(c.ReadDeps), p.ReadOnlyPaths...)
	s := Spec{SpecVersion: 2, GoalID: p.GoalID, BindingID: p.BindingID, Harness: h, Objective: "delegated work", Paths: p.AllowedPaths, Candidate: &c, Activation: p.Activation, Limits: p.MaxPerOrderLimits, Delivery: p.Delivery, DeliveryPolicy: p.DeliveryPolicy, FinalSHA256: p.FinalSHA256, BaselineAcceptance: p.BaselineAcceptance}
	if h == OMP {
		s.Model, s.Mode = p.Model, p.Mode
		s.Limits.Requests, s.Limits.Tools = 0, 0
		c.Tools = nil
	} else {
		s.Limits.ExternalFallback = false
	}
	s = CanonicalSpec(s)
	s.BaselineAcceptance = s.BaselineReview()
	return s
}

func (p EnvelopeSpec) Covers(s Spec) bool {
	if s.Candidate == nil || !slices.Contains(p.AllowedHarnesses, s.Harness) {
		return false
	}
	profile := s.ProfileID
	if profile == "" {
		profile = "default"
	}
	if !s.validPosture() || s.SeatID != "" && !p.AllowSeatManagement || !slices.Contains(p.AllowedProfiles, profile) || s.ProfileDigest != p.ProfileDigests[s.ProfileID] || CognitionRank(s.CognitionMode) > CognitionRank(p.MaxCognitionMode) {
		return false
	}
	max := p.Template(s.Harness, s.Candidate.BaseOID)
	max.SeatID, max.SeatRevision, max.ProfileID, max.ProfileDigest, max.CognitionMode = s.SeatID, s.SeatRevision, s.ProfileID, s.ProfileDigest, s.CognitionMode
	l, q := s.Limits, max.Limits
	if l.WallMS > q.WallMS || l.Requests > q.Requests || l.Tools > q.Tools || l.Files > q.Files || l.Bytes > q.Bytes || l.PatchBytes > q.PatchBytes || l.VerifyMS > q.VerifyMS || l.DeadlineMS > q.DeadlineMS || l.ExternalFallback != q.ExternalFallback {
		return false
	}
	for _, path := range s.Paths {
		if !InScope(path, p.AllowedPaths) || max.Candidate.Protected(path) {
			return false
		}
		for _, protected := range max.Candidate.ProtectedPaths {
			if path == "." || strings.HasPrefix(protected, path+"/") {
				return false
			}
		}
	}
	if !s.Candidate.MatchesGoal(max.Candidate) {
		return false
	}
	// After accounting for the only variable fields, every remaining field must
	// agree. In particular, narrowing Guard cannot introduce a new command.
	max.Objective, max.Paths, max.Limits = s.Objective, s.Paths, l
	max.EnvelopeID, max.WorkUnitID, max.ContractRev = s.EnvelopeID, s.WorkUnitID, s.ContractRev
	max.Candidate.GuardChecks = s.Candidate.GuardChecks
	return versionedDigest(CanonicalSpec(s)) == versionedDigest(CanonicalSpec(max))
}

func (e Envelope) Derive(d Derivation, id, unit, base string, ms int64) (Order, error) {
	if e.State != "active" || d.EnvelopeID != e.ID || d.Revision != e.Revision || ms >= e.ExpiresMS || e.Digest != e.ApprovalDigest() || !idPattern.MatchString(id) || !idPattern.MatchString(unit) {
		return Order{}, ErrContract
	}
	s := e.Template(d.Harness, base)
	s.EnvelopeID, s.WorkUnitID, s.ContractRev = e.ID, unit, 1
	s.Objective, s.Paths = d.Objective, d.Paths
	s.SeatID, s.SeatRevision, s.CognitionMode, s.ProfileID, s.ProfileDigest = d.SeatID, d.SeatRevision, d.CognitionMode, d.ProfileID, e.ProfileDigests[d.ProfileID]
	if d.Limits != nil {
		s.Limits = *d.Limits
	}
	if d.GuardChecks != nil {
		s.Candidate.GuardChecks = nil
		for _, name := range d.GuardChecks {
			index := slices.IndexFunc(s.Candidate.AllowedChecks, func(pin PinnedCheck) bool { return pin.ID == name })
			if index < 0 {
				return Order{}, ErrContract
			}
			s.Candidate.GuardChecks = append(s.Candidate.GuardChecks, s.Candidate.AllowedChecks[index])
		}
	}
	if ValidateSpec(s, ms) != nil || !e.Covers(s) {
		return Order{}, ErrContract
	}
	return Order{Spec: CanonicalSpec(s), ID: id, Revision: 1, BotID: e.BotID, Issuer: e.ClientID, AuthorityRevision: e.AuthorityRevision, WorkspaceID: e.WorkspaceID, Incarnation: e.Incarnation, ScopeGeneration: e.ScopeGeneration, ConfigDigest: e.Fingerprint(s.Harness)}, nil
}
