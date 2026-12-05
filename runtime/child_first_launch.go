package runtime

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

type firstChildLaunchKey struct{}

type firstChildLaunchUse struct {
	admission *session.RunAdmission
	done      <-chan struct{}
}

func withFirstChildLaunch(ctx context.Context, a *session.RunAdmission) context.Context {
	if a != nil && a.FirstLaunch {
		return context.WithValue(ctx, firstChildLaunchKey{}, firstChildLaunchUse{a, ctx.Done()})
	}
	return ctx
}

func firstChildLaunchFrom(ctx context.Context) *session.RunAdmission {
	use, _ := ctx.Value(firstChildLaunchKey{}).(firstChildLaunchUse)
	select {
	case <-use.done:
		return nil
	default:
		return use.admission
	}
}

var errChildLaunchHookDenied = errors.New("subagent start denied")
var errFirstChildRunRefused = errors.New("first child Run transaction refused")

func firstChildRunError(err error) error {
	// A transaction statement rejected by a constraint trigger isn't a busy,
	// I/O or commit-uncertain storage failure. The Store still checks that
	// no Run or preparation request committed before it records an Abort.
	if isSQLiteTriggerConstraint(err) {
		return fmt.Errorf("%w: %w", errFirstChildRunRefused, err)
	}
	return err
}

func provisionLaunchAbort(id, parentID string, receipt provisionReceipt, cause, cleanupErr error) session.ChildLaunchAbort {
	checkoutCreated := receipt.created.Path != ""
	recommended := "verify_no_checkout_exists_then_discard_keep_branch"
	if checkoutCreated {
		recommended = "dispose_checkout_and_registration_locally_then_discard_keep_branch"
	}
	record := session.ChildLaunchAbort{
		SessionID:                      id,
		ParentSessionID:                parentID,
		Stage:                          session.ChildLaunchAbortStageProvisionBinding,
		Cause:                          cause.Error(),
		WorktreePath:                   cmp.Or(receipt.created.Path, receipt.planned.Path),
		Branch:                         cmp.Or(receipt.created.Branch, receipt.planned.Branch),
		Base:                           cmp.Or(receipt.created.Base, receipt.planned.Base),
		Head:                           receipt.created.Head,
		CheckoutCreated:                checkoutCreated,
		RequiresLocalDisposal:          checkoutCreated,
		RequiresRegistrationResolution: checkoutCreated,
		RecommendedCleanup:             recommended,
	}
	if cleanupErr != nil {
		record.CleanupError = cleanupErr.Error()
	}
	return record
}

// The Run lock still owns this attempt. Once preparation begins, even a
// cancellation or a busy database does not prove that preparations (checks,
// hooks or requests) had no effects. Keep the durable claim in such cases.
func (e *Engine) settleFirstChildLaunch(ctx context.Context, a *session.RunAdmission, preparing bool, cause error) error {
	if a == nil || !a.FirstLaunch || cause == nil {
		return cause
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if !preparing && (errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) ||
		errors.Is(cause, ErrRunSupervisorClosed) || errors.Is(cause, ErrWorktreeBusy) || errors.Is(cause, ErrWorktreeMissing)) {
		if err := e.store.ReleaseFirstChildLaunch(ctx, *a); err != nil {
			return errors.Join(cause, session.ErrChildLaunchUnsettled, fmt.Errorf("release first child launch: %w", err))
		}
		return cause
	}
	if !definiteChildLaunchRefusal(cause) {
		return errors.Join(cause, session.ErrChildLaunchUnsettled)
	}
	binding, err := e.recordedRuntime(ctx, a.SessionID)
	if err != nil {
		return errors.Join(cause, session.ErrChildLaunchUnsettled, fmt.Errorf("read first child launch binding: %w", err))
	}
	abort := session.ChildLaunchAbort{
		SessionID:          a.SessionID,
		ParentSessionID:    a.ParentID,
		Stage:              session.ChildLaunchAbortStageFirstRunRefused,
		Cause:              cause.Error(),
		RecommendedCleanup: "discard_unstarted_session",
	}
	var retained error
	if binding.Kind == RuntimeWorktree && binding.Owner == a.SessionID && !binding.Provisioning {
		// This launch bound the checkout. Do not try to delete it as part of
		// settling Start, even if some of its resources are already missing.
		retained = ErrWorktreeAutoMoveUnsupported
		abort.WorktreePath, abort.Branch, abort.Base, abort.Head = binding.Path, binding.Branch, binding.Base, binding.Head
		abort.CheckoutCreated, abort.BindingCommitted = true, true
		abort.RequiresLocalDisposal, abort.RequiresRegistrationResolution = true, true
		abort.RecommendedCleanup = "dispose_checkout_and_registration_locally_then_discard"
	}
	abortErr := e.store.RecordChildLaunchAbort(ctx, abort)
	if abortErr != nil {
		return errors.Join(cause, retained, session.ErrChildLaunchUnsettled, fmt.Errorf("settle first child launch: %w", abortErr))
	}
	return errors.Join(cause, retained)
}

func definiteChildLaunchRefusal(err error) bool {
	if errors.Is(err, ErrChildLaunchUnsettled) {
		return false
	}
	return errors.Is(err, ErrChildLaunchContract) || errors.Is(err, session.ErrRunAdmission) ||
		errors.Is(err, session.ErrFenced) || errors.Is(err, ErrUnknownModel) || errors.Is(err, ErrModelWithoutToolCalling) ||
		errors.Is(err, ErrUnknownAgent) || errors.Is(err, ErrAgentUseMismatch) || errors.Is(err, ErrInvalidEffort) ||
		errors.Is(err, errChildLaunchHookDenied) || errors.Is(err, errFirstChildRunRefused)
}
