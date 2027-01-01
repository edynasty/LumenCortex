package session

// ReductionFacts is one transaction's body-free projection. CurrentBits come
// from one authenticated result, never from a union of historical certificates.
// SettledDecision is fenced by the attempt or the settled wait group, not by time.
type ReductionFacts struct {
	StopReason, BudgetReason, ResultReason                   string
	Live, Unread, Candidate, AutoPublish                     bool
	Unconfirmed, UnknownUsage                                bool
	DirectDraft, SettledDecision, TreeChanged, DriftAdvanced bool
	CurrentValid                                             bool
	Criteria                                                 int
	CurrentBits, HighWater, Stalls                           int64
	NextWindowMS                                             int64
}

// Decision uses the same projected waiting states as readGoal. Only ready has
// a due time. A publication command never implies permission to start a Run.
type Decision struct {
	State, Reason                 string
	DueMS, ReconcileEventRevision int64
	HighWater, Stalls             int64
	Accepted, QueuePublication    bool
}

// ReduceGoal performs no reads, writes or clock sampling. Alerts have a
// lifetime independent of the Goal's scheduler state, including during a Run.
func ReduceGoal(g Goal, f ReductionFacts, now int64) Decision {
	d := Decision{State: g.State, Reason: g.Reason, DueMS: g.DueMS, HighWater: f.HighWater, Stalls: f.Stalls}
	if f.Unconfirmed || f.UnknownUsage || f.BudgetReason == "budget_unknown" {
		d.ReconcileEventRevision = g.ReconcileEventRevision
		if d.ReconcileEventRevision == 0 {
			d.ReconcileEventRevision = g.Revision + 1
		}
	}
	if g.ActiveAttempt != "" || g.Desired != "active" || !g.Enabled || g.State == "blocked" || g.State == "cancelled" || g.State == "failed" || g.State == "completed" || g.State == "paused" || g.State == "awaiting_card" || g.State == "draft" || g.State == "budget_exhausted" {
		return d
	}
	d.DueMS = 0
	if f.StopReason != "" {
		d.State, d.Reason = "blocked", f.StopReason
		return d
	}
	// K is a count, not a bitmap. W_now must be exactly the K-bit mask;
	// history only credits first observations, never completion (§3.4).
	var want, bits int64
	if f.CurrentValid && f.Criteria >= 1 && f.Criteria <= 62 {
		want = 1<<f.Criteria - 1
		if f.CurrentBits&^want == 0 {
			bits = f.CurrentBits
		}
	}
	if f.SettledDecision && !f.Live && !f.Candidate && !f.Unconfirmed {
		if f.TreeChanged || f.DriftAdvanced || bits&^f.HighWater != 0 {
			d.Stalls = 0
		} else {
			d.Stalls++
		}
		d.HighWater |= bits
	}
	switch {
	case f.Candidate && f.BudgetReason == "budget_deadline":
		d.State, d.Reason = "budget_exhausted", f.BudgetReason
	case f.Candidate && f.AutoPublish:
		d.QueuePublication = true
		d.State, d.Reason = "waiting_dispatch", "waiting_dispatch"
	case f.Candidate && !f.Live:
		d.State, d.Reason = "waiting_publish", "waiting_publish"
	case want != 0 && bits == want && !f.Live && !f.Unconfirmed:
		d.State, d.Reason, d.Accepted = "completed", "accepted", true
		if g.Mode == "watch" {
			d.State = "waiting_event"
		}
	case g.Mode == "watch" && g.EpisodeID == "":
		d.State, d.Reason = "waiting_event", ""
	case f.Unread && f.BudgetReason == "" && (f.Live || !f.Unconfirmed) && d.Stalls < 3:
		d.State, d.Reason, d.DueMS = "ready", "dispatch_result", now
	case f.Live || f.BudgetReason == "waiting_dispatch":
		d.State, d.Reason = "waiting_dispatch", "waiting_dispatch"
	case f.Unconfirmed || f.BudgetReason == "budget_unknown":
		d.State, d.Reason = "waiting_reconcile", "waiting_reconcile"
	case d.Stalls >= 3:
		d.State, d.Reason = "blocked", "stall_no_progress"
	case f.BudgetReason == "budget_window" && f.NextWindowMS > now:
		d.State, d.Reason, d.DueMS = "ready", f.BudgetReason, f.NextWindowMS
	case f.BudgetReason == "budget_episode":
		d.State, d.Reason = "blocked", f.BudgetReason
	case f.BudgetReason != "":
		d.State, d.Reason = "budget_exhausted", f.BudgetReason
	case f.DirectDraft:
		d.State, d.Reason = "draft", f.ResultReason
	default:
		d.State, d.Reason, d.DueMS = "ready", "dispatch_result", now
		if g.State == "ready" && g.Reason != "reduce_pending" && !f.SettledDecision {
			d.Reason, d.DueMS = g.Reason, g.DueMS
		}
	}
	return d
}
