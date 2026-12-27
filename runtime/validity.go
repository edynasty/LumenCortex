package runtime

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/internal/evaluator"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/validity"
	"github.com/edynasty/LumenCortex/internal/verify"
)

// ValidityIndex answers, for one session at one cut of its records and workspace, which obligations
// are not met, which conclusions stopped holding and which finished children are not joined.
type ValidityIndex = validity.Index

// maxJoinInspections bounds the child worktrees one index reads, newest first: each costs several git
// processes. An older child is reported unknown, not left out.
const maxJoinInspections = 64

// ValidityIndex derives the session's validity index from its Task State, its check results and
// approvals, its executions, its children and its workspace as they are now. The full index is a host
// diagnostic. Runs share its reader, not the full child scan. It runs no check and writes nothing. A
// session whose fence no Start projected yet is refused (session.ErrFenced), and a withdrawn child is
// left out as if it did not exist. Records or files that change while it reads are
// ErrContextObservationDrift.
func (e *Engine) ValidityIndex(ctx context.Context, sessionID string) (ValidityIndex, error) {
	r := validityReader{engine: e, sessionID: sessionID}
	return r.index(ctx)
}

// observeValidity is the request reader. Limit the input before decoding Task State or opening
// worktrees, not just the size of the result. An older child is outside this partial observation.
func (e *Engine) observeValidity(ctx context.Context, id string, version int64) (validity.Observation, error) {
	ctx, _ = withWP8Read(ctx)
	r := validityReader{engine: e, sessionID: id, request: &requestEvidence{failed: make(map[string]string)}}
	x, err := r.index(ctx)
	if err != nil {
		return validity.Observation{}, err
	}
	if x.Cut.StateVersion != version {
		return validity.Observation{}, ErrContextObservationDrift
	}
	o := validity.Observe(x, r.request.failed)
	o.Fence = r.request.fence
	if o.Text != "" {
		for _, c := range r.children {
			if i := slices.Index(o.Refs, "v:session:"+c.ID); i >= 0 {
				o.Refs[i] += "@" + strconv.FormatInt(c.last, 10)
			}
		}
		raw, _ := json.Marshal(x.Cut)
		o.Refs = append(o.Refs, fmt.Sprintf("v:cut:%x", sha256.Sum256(raw)))
	}
	return o, nil
}

func (r *validityReader) index(ctx context.Context) (ValidityIndex, error) {
	e, sessionID := r.engine, r.sessionID
	r.units, r.targets = map[string]string{}, map[string]checkTarget{}
	r.evals, r.checks, r.versions = map[int64]evalFact{}, map[string]validity.Node{}, map[string]bool{}
	cut, err := r.open(ctx)
	if err != nil {
		return ValidityIndex{}, err
	}
	// Even an empty observation can retire a held validity snapshot.
	if r.request != nil {
		r.request.fence = cut.fence
	}
	if cut.empty {
		return ValidityIndex{Cut: cut.Cut}, nil
	}
	for _, read := range []func(context.Context) error{r.checkFacts, r.claimFacts, r.verificationFact, r.deliveryFact, r.noteFacts, r.joins} {
		if err := read(ctx); err != nil {
			return ValidityIndex{}, err
		}
	}
	r.out.SessionID, r.out.Cut = sessionID, cut.Cut
	r.out.Facts = append(r.out.Facts, r.artifacts...)

	// A source that moved since it was first read would make this a mix of two cuts.
	if children, err := r.readChildren(ctx); err != nil {
		return ValidityIndex{}, err
	} else if !slices.Equal(children, r.children) {
		return ValidityIndex{}, ErrContextObservationDrift
	}
	after := validityReader{engine: e, sessionID: sessionID, request: r.request}
	if now, err := after.open(ctx); err != nil {
		return ValidityIndex{}, err
	} else if now != cut {
		return ValidityIndex{}, ErrContextObservationDrift
	}
	if fence, err := e.store.FenceCursor(ctx); err != nil {
		return ValidityIndex{}, err
	} else if fence != cut.fence {
		return ValidityIndex{}, ErrContextObservationDrift
	}
	return validity.Project(r.out), ctx.Err()
}

// validityCut is everything whose change makes an index a mix. The fence cursor counts revocations of
// any session, so it is compared here and not shown in the index.
type validityCut struct {
	validity.Cut
	fence     int64
	root      string
	setDigest string
	empty     bool
}

// Only the bounded request reader needs a fence token and the deciding negative locators.
// Neither is a new host API or a second durable evidence log.
type requestEvidence struct {
	fence  int64
	failed map[string]string
}

// validityReader classifies the records of one session. Its rules are the owners' own: evaluator.Satisfies
// for a check result, verify.Claim.Stale for a claim, ObserveDelivery for the contract.
type validityReader struct {
	engine    *Engine
	sessionID string
	state     taskstate.State
	specs     []evaluator.Spec
	effect    int64
	// repo is nil when the session's worktree is gone; then, and when the workspace cannot be read, ev is
	// nil and fingerprint "".
	repo        *repository.Service
	ev          *evaluator.Evaluator
	env         evaluator.Env
	root        string
	fingerprint string

	out       validity.Facts
	artifacts []validity.Fact
	versions  map[string]bool
	// units are the node ids of the work units.
	units   map[string]string
	targets map[string]checkTarget
	evals   map[int64]evalFact
	checks  map[string]validity.Node
	// children are the sessions the index names.
	children []childRead
	request  *requestEvidence
}

type childRead struct {
	ID, Status, Kind string
	RunEpoch, last   int64
	// A child can be edited or replaced without a new run. Compare its binding and content
	// witness, not the potentially large file lists and not just its durable status.
	binding                SessionRuntime
	head, checkout, digest string
	unavailable            string
	dirty, ignored         bool
}

// checkTarget is the fingerprint a result of one check must have to hold now, or why there is none.
type checkTarget struct{ fingerprint, refused string }

type evalFact struct {
	validity.Fact
	check string
}

// open reads the session's own authorities and names the cut they are at. The fences come first: a
// revocation during the read moves the cut.
func (r *validityReader) open(ctx context.Context) (cut validityCut, err error) {
	e := r.engine
	if cut.fence, err = e.store.FenceCursor(ctx); err != nil {
		return cut, err
	}
	if err = e.runtimeEventAccess(ctx, r.sessionID); err != nil {
		return cut, err
	}
	if r.state, err = e.loadTaskState(ctx, r.sessionID); err != nil {
		return cut, err
	}
	if cut.EndedEvals, err = e.store.EndedEvals(ctx, r.sessionID); err != nil {
		return cut, err
	}
	// A long plain conversation can roll many times without ever acquiring a proof or a product.
	// A negative preflight sends nothing; do not fingerprint the repository to confirm an absence.
	cut.StateVersion = r.state.Version
	if r.request != nil && cut.EndedEvals == 0 && r.state.WorkUnits == nil && r.state.Verification == nil &&
		r.state.Delivery == nil && len(r.state.Claims) == 0 && len(r.state.Notes) == 0 {
		products, err := e.store.RecentProducts(ctx, r.sessionID)
		if err != nil || len(products) == 0 {
			cut.empty = true
			return cut, err
		}
	}
	specs, approval, _, err := e.approvedChecks(ctx)
	if err != nil {
		return cut, err
	}
	if r.request != nil && (len(specs) > validity.MaxFindings || r.state.WorkUnits != nil && len(r.state.WorkUnits.Items) > validity.MaxFindings) {
		return cut, ErrContextProjectionTooLarge
	}
	if r.effect, err = e.store.UnknownEffectAt(ctx, r.sessionID); err != nil {
		return cut, err
	}
	if err = r.workspace(ctx); err != nil {
		return cut, err
	}
	r.specs = specs
	cut.ApprovalEpoch, cut.UnknownEffectAt = approval.epoch, r.effect
	cut.Workspace, cut.root = evaluator.OpaqueFingerprint(r.fingerprint), r.root
	cut.setDigest = approval.setDigest
	return cut, nil
}

func (r *validityReader) add(f validity.Fact) {
	f.Visibility = validity.Visible
	r.out.Facts = append(r.out.Facts, f)
}

func (r *validityReader) edge(from string, relation validity.Relation, to string) {
	r.out.Edges = append(r.out.Edges, validity.Edge{From: from, Relation: relation, To: to})
}

func (r *validityReader) workspace(ctx context.Context) error {
	ev, err := r.engine.sessionEvaluator(ctx, r.sessionID)
	if errors.Is(err, ErrWorktreeMissing) {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if r.repo, err = repository.New(ev.Workspace); err != nil {
		return err
	}
	r.root = ev.Workspace
	var env evaluator.Env
	if r.request != nil {
		env, err = ev.ObservationEnvironment(ctx)
		if err != nil && !errors.Is(err, evaluator.ErrNoFingerprint) {
			return err // no partial fingerprint, not even for a negative verdict
		}
	} else {
		env, err = ev.Environment(ctx)
	}
	if err != nil {
		return ctx.Err() // unreadable: nothing compares to it
	}
	r.ev, r.env, r.fingerprint = ev, env, env.String()
	return nil
}

// version is the artifact node of one workspace state, "" when the state was not recorded.
func (r *validityReader) version(fingerprint string) string {
	if fingerprint == "" {
		return ""
	}
	id := validity.ID("workspace", evaluator.OpaqueFingerprint(fingerprint))
	r.artifact(id, r.currentVersion(), fingerprint == r.fingerprint)
	return id
}

func (r *validityReader) currentVersion() string {
	if r.fingerprint == "" {
		return ""
	}
	return validity.ID("workspace", evaluator.OpaqueFingerprint(r.fingerprint))
}

// artifact records one version of an artifact and, for a version that is not the current one, that the
// current one ("" when there is none) supersedes it.
func (r *validityReader) artifact(id, current string, isCurrent bool) {
	if r.versions[id] {
		return
	}
	r.versions[id] = true
	f := validity.Fact{Node: validity.Node{ID: id, Kind: validity.Artifact, Validity: validity.Valid, Visibility: validity.Visible, Basis: validity.BasisRuntime}}
	if !isCurrent {
		f.Validity, f.Reason = validity.Stale, "superseded"
		if current == "" {
			f.Validity, f.Reason = validity.Unknown, "current_version_unknown"
		} else {
			r.artifact(current, current, true)
			r.edge(current, validity.Supersedes, id)
		}
	}
	r.artifacts = append(r.artifacts, f)
}

func (r *validityReader) reads(node, version string) {
	if version != "" {
		r.edge(node, validity.Reads, version)
	}
}

// deciding reports a result that decided its check when it was recorded; any other is history.
func deciding(row session.EvalRow) bool {
	return row.EpisodeID != "" && row.EpisodeStatus == session.EpisodeClosed &&
		(row.Provenance == evaluator.ProvenanceRuntime || evaluator.IsHuman(row.Provenance))
}

// decided is what one result says now, by the rule the completion gate reuses results by. The gate also
// limits a runtime result to its own run; here work of the session with an unknown effect since plays
// that part, so valid means "nothing recorded moved it", never "the gate will not ask again".
func (r *validityReader) decided(row session.EvalRow) (validity.State, string) {
	spec, configured := findSpec(r.specs, row.CheckID)
	switch {
	case !deciding(row):
		return validity.Unverified, "not_decided"
	case !configured:
		return validity.Unknown, "check_not_configured"
	case row.SpecDigest != evaluator.SpecDigest(spec):
		return validity.Stale, "check_definition_changed"
	case !evaluator.Approved(spec) || row.ApprovalEpoch != spec.ApprovalEpoch:
		return validity.Stale, "check_approval_changed"
	}
	target := r.target(spec)
	current := target.fingerprint
	switch {
	case target.refused == evaluator.AcceptanceRefusedInputChanged:
		return validity.Stale, "check_input_changed"
	case target.refused != "":
		return validity.Unknown, "workspace_not_fingerprinted"
	case row.Fingerprint != current && row.PostFingerprint != current:
		return validity.Stale, "workspace_changed"
	case row.Fingerprint != current || row.PostFingerprint != current:
		return validity.Unknown, "workspace_changed_by_check"
	case row.Status == evaluator.StatusFailed:
		return validity.Refuted, "check_failed"
	case !evaluator.Satisfies(evaluator.FromRow(row), current, spec, true):
		return validity.Unknown, "check_error"
	case !evaluator.IsHuman(row.Provenance) && r.unknownEffectSince(row.At.UnixMilli()):
		return validity.Unknown, "effects_unknown"
	}
	return validity.Valid, ""
}

// target reads the inputs of a check at most once.
func (r *validityReader) target(spec evaluator.Spec) checkTarget {
	t, ok := r.targets[spec.ID]
	if !ok {
		t.refused = evaluator.AcceptanceRefusedNoFingerprint
		if r.ev != nil {
			t.fingerprint, t.refused = r.ev.AcceptanceTargetAt(spec, r.env)
		}
		r.targets[spec.ID] = t
	}
	return t
}

func (r *validityReader) unknownEffectSince(ms int64) bool { return r.effect != 0 && r.effect >= ms }

// checkFacts reads each configured check, each check a unit lists and each result a unit or a claim
// names. A check is what is owed; the results are its evidence.
func (r *validityReader) checkFacts(ctx context.Context) error {
	ids := make([]string, 0, len(r.specs))
	needed := map[string]bool{}
	for _, s := range r.specs {
		ids = append(ids, s.ID)
		needed[s.ID] = s.Required
	}
	var seqs []int64
	list := r.state.Units().List()
	withheld, err := r.engine.store.FencedUnitNames(ctx, r.sessionID)
	if err != nil {
		return err
	}
	for i, u := range list {
		st, err := r.engine.store.SourceStatus(ctx, r.sessionID, taskstate.EntryRef(taskstate.EntryUnit, u.ID, u))
		if err != nil {
			return err
		}
		r.units[u.ID] = validity.UnitID(u.ID)
		if st.SourceFenced || withheld[u.ID] { // a model may name a unit after what it read
			withheld[u.ID] = true
			r.units[u.ID] = validity.ID("withheld-unit", strconv.Itoa(i+1))
		}
	}
	for _, u := range list {
		unit := validity.Unit{ID: r.units[u.ID], Status: u.Status, Withheld: withheld[u.ID]}
		for _, dep := range u.DependsOn {
			id, ok := r.units[dep]
			if !ok {
				id = "missing-unit"
			}
			unit.DependsOn = append(unit.DependsOn, id)
		}
		for _, id := range u.Checks {
			unit.Checks = append(unit.Checks, validity.CheckID(id))
			ids = append(ids, id)
			needed[id] = true
		}
		for _, c := range u.CheckResults {
			if c.Seq > 0 {
				seqs = append(seqs, c.Seq)
			}
		}
		r.out.Units = append(r.out.Units, unit)
	}
	for _, c := range r.state.Claims {
		for _, locator := range c.Evidence {
			if _, seq, ok := evalLocator(locator); ok {
				seqs = append(seqs, seq)
			}
		}
	}
	rows, err := r.engine.store.EvalResultsBySeq(ctx, r.sessionID, seqs)
	if err != nil {
		return err
	}
	named := map[string][]session.EvalRow{}
	for _, row := range rows {
		ids = append(ids, row.CheckID)
		named[row.CheckID] = append(named[row.CheckID], row)
	}
	done := map[string]bool{}
	for _, id := range ids {
		if done[id] {
			continue
		}
		done[id] = true
		if err := r.checkFact(ctx, id, needed[id], named[id]); err != nil {
			return err
		}
	}
	return nil
}

func (r *validityReader) checkFact(ctx context.Context, id string, needed bool, rows []session.EvalRow) error {
	store := r.engine.store
	spec, configured := findSpec(r.specs, id)
	// The result at the current fingerprint decides, as at the gate; without one, the newest anywhere
	// shows what the check last said.
	var newest *session.EvalRow
	var err error
	if configured {
		if t := r.target(spec); t.refused == "" {
			if newest, err = store.DecidingEvalResult(ctx, r.sessionID, id, t.fingerprint, evaluator.SpecDigest(spec), spec.ApprovalEpoch); err != nil {
				return err
			}
		}
	}
	if newest == nil {
		if newest, err = store.NewestDecidedEvalResult(ctx, r.sessionID, id, false); err != nil {
			return err
		}
	}
	if newest == nil && len(rows) == 0 && !needed {
		return nil // an optional check nothing refers to and nothing ran
	}
	check := validity.Fact{Node: validity.Node{ID: validity.CheckID(id), Kind: validity.Obligation, Validity: validity.Unverified, Reason: "not_decided"},
		Owed: configured && spec.Required}
	switch {
	case !configured:
		check.Validity, check.Reason = validity.Unknown, "check_not_configured"
	case newest != nil:
		check.Execution, check.Basis = newest.Status, evalBasis(*newest)
		check.Validity, check.Reason = r.decided(*newest)
		if r.request != nil && deciding(*newest) && newest.Status == evaluator.StatusFailed {
			r.request.failed[check.ID] = evalNode(newest.Seq)
		}
	case !evaluator.Approved(spec):
		check.Reason = "check_not_approved"
	}
	r.checks[id] = check.Node
	r.add(check)

	if newest != nil {
		rows = append(rows, *newest)
		if newest.Status != evaluator.StatusPassed {
			passed, err := store.NewestDecidedEvalResult(ctx, r.sessionID, id, true)
			if err != nil {
				return err
			}
			if passed != nil {
				rows = append(rows, *passed)
			}
		}
	}
	slices.SortFunc(rows, func(a, b session.EvalRow) int { return cmp.Compare(a.Seq, b.Seq) })
	rows = slices.CompactFunc(rows, func(a, b session.EvalRow) bool { return a.Seq == b.Seq })
	for _, row := range rows {
		f := validity.Fact{Node: validity.Node{ID: evalNode(row.Seq), Kind: validity.Evidence, Execution: row.Status, Basis: evalBasis(row)},
			Held: deciding(row) && row.Status == evaluator.StatusPassed}
		f.Validity, f.Reason = r.decided(row)
		if newest != nil && row.Seq < newest.Seq && deciding(row) {
			r.edge(evalNode(newest.Seq), validity.Supersedes, f.ID)
			if f.Validity == validity.Valid {
				// A later result decided the same version otherwise.
				f.Validity, f.Reason = check.Validity, check.Reason
			}
			f.Superseded = check.Validity == validity.Valid
		}
		// While another result makes the check valid, the check does not rest on this one.
		if f.Held && (check.Validity != validity.Valid || row.Seq == newest.Seq) {
			r.edge(f.ID, validity.Supports, check.ID)
		}
		// A check's fingerprint is the workspace's and "#" with the digest of its definition.
		if at := strings.LastIndexByte(row.Fingerprint, '#'); at > 0 {
			r.reads(f.ID, r.version(row.Fingerprint[:at]))
		}
		r.evals[row.Seq] = evalFact{f, id}
		r.add(f)
	}
	return nil
}

func evalNode(seq int64) string { return validity.ID("eval", strconv.FormatInt(seq, 10)) }

func evalBasis(row session.EvalRow) validity.Basis {
	switch {
	case row.Provenance == evaluator.ProvenanceRuntime:
		return validity.BasisRuntime
	case evaluator.IsHuman(row.Provenance):
		return validity.BasisAttested
	}
	return validity.BasisSelfReport
}

// evalLocator reads the locator of a check result, "check:<id>@eval:<seq>".
func evalLocator(locator string) (check string, seq int64, ok bool) {
	rest, isCheck := strings.CutPrefix(locator, "check:")
	at := strings.LastIndex(rest, "@eval:")
	if !isCheck || at <= 0 {
		return "", 0, false
	}
	seq, err := strconv.ParseInt(rest[at+len("@eval:"):], 10, 64)
	return rest[:at], seq, err == nil && seq > 0
}

// against compares a recorded fingerprint with the current one; valid means they are equal.
func (r *validityReader) against(fingerprint string) (validity.State, string) {
	switch {
	case fingerprint == "":
		return validity.Unknown, "version_not_recorded"
	case r.fingerprint == "":
		return validity.Unknown, "workspace_not_fingerprinted"
	case fingerprint != r.fingerprint:
		return validity.Stale, "workspace_changed"
	}
	return validity.Valid, ""
}

func (r *validityReader) claimFacts(context.Context) error {
	for _, c := range r.state.Claims {
		f := validity.Fact{Node: validity.Node{ID: validity.ID("claim", c.ID), Kind: validity.Claim, Execution: string(c.Status), Validity: validity.Unverified, Reason: "not_decided"},
			Owed: c.CountsAsRequired(), Held: c.Fingerprint != ""}
		if c.Source.Kind == verify.SourceKindModel {
			f.Basis = validity.BasisSelfReport
		}
		fingerprint := c.Fingerprint
		switch c.Status {
		case verify.ClaimConfirmed, verify.ClaimRevalidated:
			f.Held, f.Basis = true, validity.BasisAttested
			f.Validity, f.Reason = r.against(fingerprint)
		case verify.ClaimInvalidated:
			f.Basis = validity.BasisAttested
			f.Validity, f.Reason = validity.Stale, "invalidated"
		case verify.ClaimRejected:
			f.Basis = validity.BasisAttested
			// The claim keeps the fingerprint of its last confirmation; the rejection's is in its history.
			if n := len(c.History); n > 0 {
				fingerprint = c.History[n-1].Fingerprint
			}
			f.Validity, f.Reason = r.against(fingerprint)
			if fingerprint == "" || f.Validity == validity.Valid {
				f.Validity, f.Reason = validity.Refuted, "rejected"
			}
		case verify.ClaimUnknown:
			f.Validity = validity.Unknown
		}
		worst := validity.Valid
		for _, locator := range c.Evidence {
			check, seq, ok := evalLocator(locator)
			if !ok {
				continue
			}
			eval, ok := r.evals[seq]
			if !ok || eval.check != check {
				continue // it names a result this session does not hold
			}
			r.edge(eval.ID, validity.Supports, f.ID)
			if !eval.Superseded && eval.Validity.Worse(worst) {
				worst = eval.Validity
			}
		}
		if f.Validity == validity.Valid && worst != validity.Valid {
			f.Validity, f.Reason = validity.Unknown, "evidence_"+string(worst)
		}
		r.reads(f.ID, r.version(fingerprint))
		r.add(f)
	}
	return nil
}

// verificationFact is the last outcome of the completion gate. It holds while every required check and
// claim does: one added or undone since was not part of what the gate accepted.
func (r *validityReader) verificationFact(context.Context) error {
	v := r.state.Verification
	if v == nil || v.Status == "" { // a review alone creates a record without an outcome
		return nil
	}
	f := validity.Fact{Node: validity.Node{ID: "verification", Kind: validity.Evidence, Execution: v.Status, Basis: validity.BasisRuntime},
		Held: v.Status == string(verify.StatusPassed)}
	f.Validity, f.Reason = r.against(v.Fingerprint)
	worst := validity.Valid
	for _, owed := range r.out.Facts { // the checks and claims read so far
		if owed.Owed {
			r.edge(f.ID, validity.Requires, owed.ID)
			if owed.Validity.Worse(worst) {
				worst = owed.Validity
			}
		}
	}
	if f.Validity == validity.Valid {
		switch {
		case v.Status == string(verify.StatusFailed):
			f.Validity, f.Reason = validity.Refuted, "verification_failed"
		case !f.Held:
			f.Validity, f.Reason = validity.Unknown, "not_decided"
		case r.unknownEffectSince(v.UpdatedAt.UnixMilli()):
			f.Validity, f.Reason = validity.Unknown, "effects_unknown"
		case worst != validity.Valid:
			f.Validity, f.Reason = validity.Unknown, "requirement_"+string(worst)
		}
	}
	r.reads(f.ID, r.version(v.Fingerprint))
	r.add(f)
	return nil
}

// deliveryFact is the host's delivery contract: met when a settlement verified it and it still holds.
func (r *validityReader) deliveryFact(ctx context.Context) error {
	if r.state.Delivery == nil {
		return nil
	}
	f := validity.Fact{Node: validity.Node{ID: "delivery", Kind: validity.Obligation, Execution: DeliveryPending, Basis: validity.BasisRuntime}, Owed: true}
	if r.state.DeliveryResult != nil {
		f.Execution = r.state.DeliveryResult.Status
	}
	f.Held = f.Execution == DeliveryVerified
	now, err := r.engine.ObserveDelivery(ctx, r.sessionID)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch {
	case err != nil || now.Status == DeliveryUnavailable:
		f.Validity, f.Reason = validity.Unknown, "delivery_unavailable"
	case now.Status != DeliveryVerified:
		f.Validity, f.Reason = validity.Refuted, "delivery_failed"
	case !f.Held:
		f.Validity, f.Reason = validity.Unverified, "delivery_not_settled"
	default:
		f.Validity = validity.Valid
	}
	r.add(f)
	return nil
}

// noteFacts classifies notes by the files they cite. A note is never proof: with every cited file
// unchanged it is still only what its author said.
func (r *validityReader) noteFacts(ctx context.Context) error {
	visible := make([]taskstate.Note, 0, len(r.state.Notes))
	withheld := map[string]bool{}
	var paths []string
	for _, n := range r.state.Notes {
		// The files it cites have sources of their own: a call that wrote one may be withdrawn alone.
		refs := []string{taskstate.EntryRef(taskstate.EntryNote, n.ID, n)}
		for _, c := range n.Sources() {
			refs = append(refs, c.Path+"@"+c.Blob)
		}
		for _, ref := range refs {
			st, err := r.engine.store.SourceStatus(ctx, r.sessionID, ref)
			if err != nil {
				return err
			}
			withheld[n.ID] = withheld[n.ID] || st.Withdrawn
		}
		if withheld[n.ID] {
			continue
		}
		visible = append(visible, n)
		for _, c := range n.Sources() {
			paths = append(paths, c.Path)
		}
	}
	current := map[string]string{}
	if len(paths) > 0 && r.repo != nil {
		var err error
		if current, err = r.repo.FileBlobs(ctx, paths); err != nil {
			return err
		}
	}
	for _, n := range r.state.Notes {
		if withheld[n.ID] {
			r.out.Facts = append(r.out.Facts, validity.Fact{Node: validity.Node{ID: validity.ID("note", n.ID), Kind: validity.Claim, Validity: validity.Unknown, Visibility: validity.Withheld}})
		}
	}
	for _, n := range visible {
		sources := n.Sources()
		f := validity.Fact{Node: validity.Node{ID: validity.ID("note", n.ID), Kind: validity.Claim, Validity: validity.Unverified, Basis: validity.BasisSelfReport, Reason: "no_sources"},
			Held: len(sources) > 0}
		if n.By == taskstate.ByUser && !n.NeedsReview() {
			f.Basis = validity.BasisAttested
		}
		if len(sources) > 0 {
			f.Reason = "sources_unchanged"
		}
		for _, c := range sources {
			now := current[c.Path]
			switch {
			case r.repo == nil:
				f.Validity, f.Reason = validity.Unknown, "workspace_unavailable"
			case now == "":
				f.Validity, f.Reason = validity.Stale, "source_missing"
			case now != c.Blob && f.Validity != validity.Stale:
				f.Validity, f.Reason = validity.Stale, "source_changed"
			}
			id, currentID := fileNode(c.Path, c.Blob), ""
			if now == c.Blob {
				currentID = id
			} else if now != "" {
				st, err := r.engine.store.SourceStatus(ctx, r.sessionID, c.Path+"@"+now)
				if err != nil {
					return err
				}
				if !st.Withdrawn { // the version a withdrawn call left is not named
					currentID = fileNode(c.Path, now)
				}
			}
			r.artifact(id, currentID, id == currentID)
			r.reads(f.ID, id)
		}
		r.add(f)
	}
	return nil
}

func fileNode(path, blob string) string { return validity.ID("file", path+"@"+blob) }

// joins reads the session's finished children, newest first. Every reader sees a withdrawn child as
// absent: no node, no edge, no count.
func (r *validityReader) joins(ctx context.Context) error {
	children, err := r.readChildren(ctx)
	if err != nil {
		return err
	}
	r.children = children
	units := map[string]string{}
	for _, t := range r.state.Tasks {
		if t.SessionID != "" && t.WorkUnitID != "" {
			units[t.SessionID] = t.WorkUnitID
		}
	}
	for i := range children {
		child := &children[i]
		join := validity.Join{Node: validity.ID("session", child.ID), Execution: child.Status, State: validity.JoinReport}
		unit := units[child.ID]
		join.Unit = r.units[unit]
		if child.Kind == RelationExecution {
			if err := r.inspectJoin(ctx, child, unit, &join); err != nil {
				return err
			}
		}
		r.out.Joins = append(r.out.Joins, join)
	}
	return nil
}

func (r *validityReader) readChildren(ctx context.Context) ([]childRead, error) {
	store := r.engine.store
	if r.request != nil {
		rows, err := store.RecentProducts(ctx, r.sessionID)
		if err != nil {
			return nil, err
		}
		children := make([]childRead, len(rows))
		for i, row := range rows {
			c := childRead{ID: row.ID, Status: row.Status, RunEpoch: row.Epoch, last: row.Last, Kind: RelationExecution}
			if r.repo == nil {
				c.unavailable = "workspace_unavailable"
			} else if err := r.readCheckout(ctx, &c); err != nil {
				return nil, err
			}
			children[i] = c
		}
		return children, nil
	}
	relations, err := store.AllChildRelations(ctx, r.sessionID)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(relations, func(a, b session.Relation) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), strings.Compare(a.ChildSessionID, b.ChildSessionID))
	})
	var children []childRead
	inspected := 0
	for _, relation := range relations {
		withdrawn, err := store.SourceFenced(ctx, session.SourceSession, relation.ChildSessionID)
		if err != nil {
			return nil, err
		}
		if withdrawn {
			continue
		}
		child, err := store.Get(ctx, relation.ChildSessionID)
		if errors.Is(err, session.ErrNotFound) {
			continue // deleted since the list was read
		}
		if err != nil {
			return nil, err
		}
		if !terminalStatus(child.Status) {
			continue
		}
		c := childRead{ID: child.ID, Status: child.Status, RunEpoch: child.RunEpoch, Kind: relation.Kind}
		if c.Kind == RelationExecution {
			switch {
			case inspected == maxJoinInspections:
				c.unavailable = "not_inspected"
			case r.repo == nil:
				c.unavailable = "workspace_unavailable"
			default:
				inspected++
				if err := r.readCheckout(ctx, &c); err != nil {
					return nil, err
				}
			}
		}
		children = append(children, c)
	}
	return children, nil
}

func (r *validityReader) readCheckout(ctx context.Context, c *childRead) error {
	identity, err := r.engine.recordedRuntime(ctx, c.ID)
	if err != nil {
		return err
	}
	c.binding = identity
	if identity.Kind != RuntimeWorktree {
		c.unavailable = "worktree_removed"
		return nil
	}
	in, err := r.engine.inspectWorktree(ctx, c.ID, identity)
	c.head, c.checkout, c.digest = in.Head, in.CheckoutIdentity, in.StatusDigest
	c.dirty = len(in.DirtyFiles) > 0
	c.ignored = len(in.IgnoredFiles) > 0 || in.IgnoredTruncated || in.Unverifiable != ""
	switch {
	case err != nil:
		c.unavailable = "worktree_unreadable"
	case in.Role != WorktreeOwner || !in.Exists || in.Head == "" || identity.Head == "":
		c.unavailable = "worktree_uncertain"
	}
	return ctx.Err()
}

func (r *validityReader) inspectJoin(ctx context.Context, child *childRead, unitID string, join *validity.Join) error {
	proof, basis, reason := r.parentProof(unitID)
	state, why, err := r.productState(ctx, child)
	if err != nil {
		return err
	}
	switch {
	case state == validity.JoinUnverified && proof == validity.Valid:
		state, why, join.Basis = validity.JoinVerified, "", basis
	case state == validity.JoinUnverified:
		why = reason
	case state == validity.JoinDiverged && proof == validity.Valid:
		state = validity.JoinReplaced
	}
	join.State, join.Reason = state, why
	return nil
}

// productState compares what an execution child produced with the parent's working tree as it is now;
// the parent's checks are not part of it. The content decides, not the commits: a squashed or
// hand-copied product is applied, a reverted one is not, and one whose files were changed again is not
// what the child checked.
func (r *validityReader) productState(ctx context.Context, child *childRead) (validity.JoinState, string, error) {
	unknown := func(reason string) (validity.JoinState, string, error) {
		return validity.JoinUnknown, reason, ctx.Err()
	}
	if child.unavailable != "" {
		return unknown(child.unavailable)
	}
	if child.dirty {
		return validity.JoinUnapplied, "uncommitted_changes", nil
	}
	root, err := r.repo.GitRoot(ctx)
	if err != nil {
		return unknown("workspace_unavailable")
	}
	tree, err := repository.New(root)
	if err != nil {
		return "", "", err
	}
	product, err := tree.GitTreeChanges(ctx, child.binding.Head, child.head)
	if err != nil {
		return unknown("product_unreadable")
	}
	if len(product) == 0 {
		if child.ignored {
			return unknown("ignored_files") // build output, or a deliverable git does not carry
		}
		return validity.JoinEmpty, "", nil
	}
	paths := make([]string, len(product))
	for i, c := range product {
		paths[i] = c.Path
	}
	now, err := tree.WorkingEntries(ctx, paths)
	if err != nil {
		return "", "", err
	}
	missing, changed := false, false
	for _, c := range product {
		switch now[c.Path] {
		case "":
			return unknown("product_unreadable")
		case c.To:
		case c.From, repository.BlobAbsent:
			missing = true
		default:
			changed = true
		}
	}
	if !missing && !changed {
		return validity.JoinUnverified, "", nil
	}
	head, err := tree.GitHead(ctx)
	if err != nil {
		return unknown("product_unreadable")
	}
	unapplied, err := tree.GitUnappliedCommits(ctx, head, child.head, child.binding.Head)
	switch {
	case err != nil:
		return unknown("product_unreadable")
	case len(unapplied) > 0:
		return validity.JoinUnapplied, "commits_not_applied", nil
	case missing:
		return validity.JoinUnapplied, "changes_reverted", nil
	}
	return validity.JoinDiverged, "product_changed", nil
}

// parentProof is whether the parent's own checks cover its workspace as it is now: every required
// check, and those of the unit the child was assigned.
func (r *validityReader) parentProof(unitID string) (validity.State, validity.Basis, string) {
	var ids []string
	for _, s := range required(r.specs) {
		ids = append(ids, s.ID)
	}
	if unitID != "" {
		ids = append(ids, r.state.Units().State.Items[unitID].Checks...)
	}
	if len(ids) == 0 {
		return validity.Unverified, "", "no_parent_check"
	}
	worst, basis := validity.Valid, validity.BasisRuntime
	for _, id := range ids {
		check := r.checks[id]
		if check.Validity.Worse(worst) {
			worst = check.Validity
		}
		if check.Basis == validity.BasisAttested {
			basis = validity.BasisAttested
		}
	}
	return worst, basis, "parent_check_" + string(worst)
}
