package host

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"sync"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/jobs"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/runtime"
)

// errorCodes maps Core's typed errors to stable codes by identity (errors.Is), never by message text.
// Order matters only where one sentinel wraps another; the first match wins.
var errorCodes = []struct {
	err  error
	code hostapi.Code
}{
	{context.Canceled, hostapi.CodeCancelled},
	{context.DeadlineExceeded, hostapi.CodeDeadlineExceeded},

	{session.ErrNotFound, hostapi.CodeNotFound},
	{fs.ErrNotExist, hostapi.CodeNotFound},
	{runtime.ErrArtifactNotFound, hostapi.CodeNotFound},
	{runtime.ErrPluginNotFound, hostapi.CodeNotFound},
	{editing.ErrLeaseNotFound, hostapi.CodeNotFound},

	{runtime.ErrRunHeld, hostapi.CodeRunHeld},
	{runtime.ErrAgentLimitExceeded, hostapi.CodeCapacityExceeded},
	{runtime.ErrSubagentLimitExceeded, hostapi.CodeCapacityExceeded},
	{runtime.ErrQuarantineVaultFull, hostapi.CodeCapacityExceeded},
	{session.ErrJobQueueFull, hostapi.CodeCapacityExceeded},
	{session.ErrJobRunLimit, hostapi.CodeCapacityExceeded},
	{runtime.ErrWorktreeBusy, hostapi.CodeLeaseConflict},
	{session.ErrLeaseHeld, hostapi.CodeLeaseConflict},

	{runtime.ErrUntrustedWorkspace, hostapi.CodeWorkspaceUntrusted},
	{toolset.ErrProtectedPath, hostapi.CodePermissionDenied},
	{toolset.ErrPathEscape, hostapi.CodePermissionDenied},
	{runtime.ErrGitDiffPairForbiddenPath, hostapi.CodePermissionDenied},
	{session.ErrFenced, hostapi.CodePermissionDenied},
	{runtime.ErrChildLaunchContract, hostapi.CodePermissionDenied},
	{session.ErrRunAdmission, hostapi.CodePermissionDenied},

	{toolset.ErrFileTooLarge, hostapi.CodePayloadTooLarge},

	{runtime.ErrApprovalStale, hostapi.CodePreconditionFailed},
	{session.ErrTaskStateConflict, hostapi.CodePreconditionFailed},
	{runtime.ErrDiscardStale, hostapi.CodePreconditionFailed},
	{runtime.ErrWorktreeDirty, hostapi.CodePreconditionFailed},
	{runtime.ErrWorktreeUnapplied, hostapi.CodePreconditionFailed},
	{runtime.ErrWorktreeIgnored, hostapi.CodePreconditionFailed},
	{runtime.ErrWorktreeOwnership, hostapi.CodePreconditionFailed},
	{runtime.ErrWorktreeBorrowed, hostapi.CodePreconditionFailed},
	{runtime.ErrWorktreeChanged, hostapi.CodePreconditionFailed},
	{runtime.ErrWorktreeUnbindable, hostapi.CodePreconditionFailed},
	{runtime.ErrWorktreeRegistrationPending, hostapi.CodePreconditionFailed},
	{runtime.ErrSessionHasDependents, hostapi.CodePreconditionFailed},
	{runtime.ErrQuarantineRestoreConflict, hostapi.CodePreconditionFailed},
	{runtime.ErrQuarantineRestoreUnsupported, hostapi.CodeNotSupported},
	{runtime.ErrWorktreeAutoMoveUnsupported, hostapi.CodeNotSupported},
	{session.ErrJobsStillActive, hostapi.CodePreconditionFailed},
	{session.ErrRunSuperseded, hostapi.CodeStaleEpoch},

	{runtime.ErrEventCursorExpired, hostapi.CodeCursorExpired},
	{runtime.ErrSchemaTooNew, hostapi.CodeSchemaTooNew},
	{runtime.ErrHostIntentUnsupported, hostapi.CodeNotSupported},
	{runtime.ErrToolPolicyConflict, hostapi.CodePreconditionFailed},
	{runtime.ErrToolPolicySourceChanged, hostapi.CodePreconditionFailed},
	{runtime.ErrGitSnapshotConflict, hostapi.CodePreconditionFailed},
	{runtime.ErrNotGitRepository, hostapi.CodeNotSupported},
	{runtime.ErrFileBinary, hostapi.CodeNotSupported},
	{runtime.ErrFileWriteOutcomeUnknown, hostapi.CodeOutcomeUnknown},
	{runtime.ErrToolPolicyUnavailable, hostapi.CodeUnavailable},
	{runtime.ErrToolPolicyInvalid, hostapi.CodeInvalidArgument},
	{runtime.ErrInvalidHostWriteRequest, hostapi.CodeInvalidArgument},
	{runtime.ErrInvalidGitDiffPairRequest, hostapi.CodeInvalidArgument},

	{runtime.ErrRunSupervisorClosed, hostapi.CodeServerDraining},
	{jobs.ErrClosed, hostapi.CodeServerDraining},
	{runtime.ErrJobsUnavailable, hostapi.CodeUnavailable},

	{toolset.ErrNotRegularFile, hostapi.CodeInvalidArgument},
	{runtime.ErrInvalidEffort, hostapi.CodeInvalidArgument},
	{runtime.ErrUnknownModel, hostapi.CodeInvalidArgument},
	{runtime.ErrModelWithoutToolCalling, hostapi.CodeInvalidArgument},
	{runtime.ErrUnknownAgent, hostapi.CodeInvalidArgument},
	{runtime.ErrUnknownHarness, hostapi.CodeInvalidArgument},
	{runtime.ErrAgentNotForConversation, hostapi.CodeInvalidArgument},
	{runtime.ErrAgentUseMismatch, hostapi.CodeInvalidArgument},
	{runtime.ErrInvalidCleanupOptions, hostapi.CodeInvalidArgument},
	{session.ErrInvalid, hostapi.CodeInvalidArgument},
}

// mapError turns any error into the stable *hostapi.Error a client may see. The message is the code's
// fixed text: Core's error strings can carry paths, provider bodies or other content, so they stay in the
// server. An unmapped error is INTERNAL, and its text is kept under a DiagnosticID for the host's logs.
func (f *WorkspaceFacade) mapError(err error) *hostapi.Error {
	if err == nil {
		return nil
	}
	if e, ok := hostapi.AsError(err); ok {
		return e
	}
	var wtMissing *runtime.WorktreeMissingError
	if errors.As(err, &wtMissing) {
		return hostapi.NewError(hostapi.CodeNotFound, "")
	}
	var leaseConflict *editing.LeaseConflict
	if errors.As(err, &leaseConflict) {
		return hostapi.NewError(hostapi.CodeLeaseConflict, "")
	}
	if editErr, ok := editing.AsError(err); ok {
		switch editErr.Code {
		case editing.CodeLeaseConflict:
			return hostapi.NewError(hostapi.CodeLeaseConflict, "")
		case editing.CodeStale, editing.CodeConflict, editing.CodeConcurrentWrite, editing.CodeExists:
			return hostapi.NewError(hostapi.CodePreconditionFailed, "")
		case editing.CodeNotFound:
			return hostapi.NewError(hostapi.CodeNotFound, "")
		case editing.CodeTooLarge:
			return hostapi.NewError(hostapi.CodePayloadTooLarge, "")
		case editing.CodeNotUTF8, editing.CodeUnsupportedFilesystem:
			return hostapi.NewError(hostapi.CodeNotSupported, "")
		case editing.CodeInvalid:
			return hostapi.NewError(hostapi.CodeInvalidArgument, "")
		}
	}
	for _, m := range errorCodes {
		if errors.Is(err, m.err) {
			return hostapi.NewError(m.code, "")
		}
	}
	e := hostapi.NewError(hostapi.CodeInternal, "")
	e.DiagnosticID = f.diag.put(err.Error())
	return e
}

// diagRing keeps the newest internal error texts for Embedded.Diagnostic, bounded.
type diagRing struct {
	mu    sync.Mutex
	ids   []string
	texts map[string]string
}

const maxDiagnostics = 256

func (d *diagRing) put(text string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	id := "diag_" + hex.EncodeToString(b[:])
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.texts == nil {
		d.texts = map[string]string{}
	}
	d.texts[id] = text
	d.ids = append(d.ids, id)
	if len(d.ids) > maxDiagnostics {
		delete(d.texts, d.ids[0])
		d.ids = d.ids[1:]
	}
	return id
}

func (d *diagRing) get(id string) (string, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	text, ok := d.texts[id]
	return text, ok
}
