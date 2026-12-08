package host

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/runtime"
)

func hostWritePrincipal(cc *CallContext) (string, error) {
	if cc == nil {
		return "", hostapi.NewError(hostapi.CodeNotAuthenticated, "authenticated host call context is required")
	}
	switch cc.TransportKind {
	case hostapi.TransportDaemon:
		principal, err := runtime.FormatHostWritePrincipal(hostapi.TransportDaemon, cc.ClientID, "")
		if err != nil {
			return "", hostapi.NewError(hostapi.CodeNotAuthenticated, "authenticated daemon clientId is required")
		}
		return principal, nil
	case hostapi.TransportEmbedded:
		principal, err := runtime.FormatHostWritePrincipal(hostapi.TransportEmbedded, cc.ClientID, cc.Principal.Name)
		if err != nil {
			return "", hostapi.NewError(hostapi.CodeNotAuthenticated, "authenticated embedded principal is required")
		}
		return principal, nil
	default:
		return "", hostapi.NewError(hostapi.CodeNotAuthenticated, "unsupported or missing host transport identity")
	}
}

func writeLeaseView(l runtime.HostWriteLease) hostapi.WriteFileLeaseView {
	return hostapi.WriteFileLeaseView{
		LeaseID:    l.ID,
		Path:       l.Path,
		SessionID:  l.SessionID,
		Prefix:     l.Prefix,
		AcquiredAt: l.AcquiredAt,
		ExpiresAt:  l.ExpiresAt,
	}
}

func fileWriteError(err error, reqPath, expectedRev string) error {
	if err == nil {
		return nil
	}
	if he, ok := hostapi.AsError(err); ok {
		return he
	}
	var outcomeErr *runtime.FileWriteOutcomeError
	if errors.As(err, &outcomeErr) {
		return hostapi.NewError(hostapi.CodeOutcomeUnknown, "file write entered the publication window before failing; reconcile before retrying").
			WithDetails(hostapi.FileWriteConflictDetails{
				Reason:           hostapi.FileWriteConflictOutcomeUnknown,
				Path:             reqPath,
				ExpectedRevision: expectedRev,
				CommitState:      string(outcomeErr.State),
			})
	}
	if errors.Is(err, runtime.ErrFileWriteOutcomeUnknown) {
		return hostapi.NewError(hostapi.CodeOutcomeUnknown, "file write outcome is unknown; reconcile before retrying").
			WithDetails(hostapi.FileWriteConflictDetails{
				Reason:           hostapi.FileWriteConflictOutcomeUnknown,
				Path:             reqPath,
				ExpectedRevision: expectedRev,
			})
	}
	var leaseConflict *editing.LeaseConflict
	if errors.As(err, &leaseConflict) {
		details := hostapi.FileWriteConflictDetails{
			Reason: hostapi.FileWriteConflictLeaseConflict,
			Path:   reqPath,
			Holder: leaseConflict.Holder,
		}
		if !leaseConflict.Until.IsZero() {
			until := leaseConflict.Until.UTC()
			details.ExpiresAt = &until
		}
		return hostapi.NewError(hostapi.CodeLeaseConflict, "path is covered by another active write lease").WithDetails(details)
	}
	if errors.Is(err, editing.ErrLeaseNotFound) {
		return hostapi.NewError(hostapi.CodeNotFound, "write lease not found or expired").
			WithDetails(hostapi.FileWriteConflictDetails{
				Reason: hostapi.FileWriteConflictLeaseExpired,
				Path:   reqPath,
			})
	}
	if editErr, ok := editing.AsError(err); ok {
		relPath := editErr.Path
		if relPath == "" {
			relPath = reqPath
		}
		switch editErr.Code {
		case editing.CodeStale:
			return hostapi.NewError(hostapi.CodePreconditionFailed, "file revision does not match expectedRevision").
				WithDetails(hostapi.FileWriteConflictDetails{
					Reason:           hostapi.FileWriteConflictStaleRevision,
					Path:             relPath,
					ExpectedRevision: expectedRev,
					CurrentRevision:  editErr.CurrentRev,
				})
		case editing.CodeExists:
			return hostapi.NewError(hostapi.CodePreconditionFailed, "target file already exists").
				WithDetails(hostapi.FileWriteConflictDetails{
					Reason:          hostapi.FileWriteConflictAlreadyExists,
					Path:            relPath,
					CurrentRevision: editErr.CurrentRev,
				})
		case editing.CodeConflict, editing.CodeConcurrentWrite:
			return hostapi.NewError(hostapi.CodePreconditionFailed, "file changed concurrently during CAS verification").
				WithDetails(hostapi.FileWriteConflictDetails{
					Reason:           hostapi.FileWriteConflictExternalModification,
					Path:             relPath,
					ExpectedRevision: expectedRev,
					CurrentRevision:  editErr.CurrentRev,
				})
		case editing.CodeLeaseConflict:
			reason := hostapi.FileWriteConflictLeaseConflict
			switch {
			case strings.Contains(editErr.Detail, "missing or expired"):
				reason = hostapi.FileWriteConflictLeaseExpired
			case strings.Contains(editErr.Detail, "does not cover"):
				reason = hostapi.FileWriteConflictLeaseScopeMismatch
			}
			return hostapi.NewError(hostapi.CodeLeaseConflict, "write lease precondition failed").
				WithDetails(hostapi.FileWriteConflictDetails{
					Reason: reason,
					Path:   relPath,
					Holder: editErr.Holder,
				})
		case editing.CodeNotFound:
			return hostapi.NewError(hostapi.CodeNotFound, "target file does not exist")
		case editing.CodeNotUTF8:
			return hostapi.NewError(hostapi.CodeNotSupported, "target or planned content is not valid UTF-8 text").
				WithDetails(hostapi.FileWriteConflictDetails{
					Reason: hostapi.FileWriteConflictNotUTF8,
					Path:   relPath,
				})
		case editing.CodeUnsupportedFilesystem:
			return hostapi.NewError(hostapi.CodeNotSupported, "safe atomic write is not supported for this file or filesystem").
				WithDetails(hostapi.FileWriteConflictDetails{
					Reason: hostapi.FileWriteConflictUnsupportedFilesystem,
					Path:   relPath,
				})
		case editing.CodeTooLarge:
			return hostapi.NewError(hostapi.CodePayloadTooLarge, "file exceeds the 4 MiB edit limit")
		case editing.CodeInvalid:
			return hostapi.NewError(hostapi.CodeInvalidArgument, "invalid file write target or content")
		}
	}
	switch {
	case errors.Is(err, runtime.ErrFileBinary):
		return hostapi.NewError(hostapi.CodeNotSupported, "binary or non-UTF-8 files are not supported by text CAS write").
			WithDetails(hostapi.FileWriteConflictDetails{
				Reason: hostapi.FileWriteConflictBinaryFile,
				Path:   reqPath,
			})
	case errors.Is(err, runtime.ErrFileTooLarge):
		return hostapi.NewError(hostapi.CodePayloadTooLarge, "file exceeds the 4 MiB edit limit")
	case errors.Is(err, toolset.ErrProtectedPath), errors.Is(err, toolset.ErrPathEscape):
		return hostapi.NewError(hostapi.CodePermissionDenied, "path is outside the allowed checkout or reaches protected state")
	case errors.Is(err, runtime.ErrInvalidHostWriteRequest), errors.Is(err, runtime.ErrNotRegularFile):
		return hostapi.NewError(hostapi.CodeInvalidArgument, "invalid file write request")
	}
	var wtMissing *runtime.WorktreeMissingError
	if errors.As(err, &wtMissing) {
		return hostapi.NewError(hostapi.CodeNotFound, "session worktree is missing")
	}
	return err
}

func handleWriteFileLeaseAcquire(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.WriteFileLeaseAcquireRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	principal, err := hostWritePrincipal(h.cc)
	if err != nil {
		return nil, err
	}
	guard, err := h.mutationGuard(ctx, hostapi.CapFilesWriteLease, req.Scope, false)
	if err != nil {
		return nil, err
	}
	var view hostapi.WriteFileLeaseView
	if err := guard(ctx, func() error {
		h.markEffectInProgress()
		lease, err := h.engine.AcquireHostWriteLease(ctx, runtime.HostWriteLeaseAcquireRequest{
			Principal:  principal,
			SessionID:  req.Scope.SessionID,
			Path:       req.Path,
			Prefix:     req.Prefix,
			TTLSeconds: req.TTLSeconds,
		})
		if err != nil {
			return fileWriteError(err, req.Path, "")
		}
		view = writeLeaseView(lease)
		return nil
	}); err != nil {
		return nil, fileWriteError(err, req.Path, "")
	}
	h.markEffectCommitted(req.Scope.SessionID, "")
	if err := h.checkPostEffectHook(hostapi.MethodWriteFileLeaseAcquire); err != nil {
		return nil, err
	}
	return view, nil
}

func handleWriteFileLeaseRenew(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.WriteFileLeaseRenewRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	principal, err := hostWritePrincipal(h.cc)
	if err != nil {
		return nil, err
	}
	guard, err := h.mutationGuard(ctx, hostapi.CapFilesWriteLease, req.Scope, false)
	if err != nil {
		return nil, err
	}
	var view hostapi.WriteFileLeaseView
	if err := guard(ctx, func() error {
		h.markEffectInProgress()
		lease, err := h.engine.RenewHostWriteLease(ctx, runtime.HostWriteLeaseRenewRequest{
			Principal:  principal,
			SessionID:  req.Scope.SessionID,
			LeaseID:    req.LeaseID,
			TTLSeconds: req.TTLSeconds,
		})
		if err != nil {
			return fileWriteError(err, "", "")
		}
		view = writeLeaseView(lease)
		return nil
	}); err != nil {
		return nil, fileWriteError(err, "", "")
	}
	h.markEffectCommitted(req.Scope.SessionID, "")
	if err := h.checkPostEffectHook(hostapi.MethodWriteFileLeaseRenew); err != nil {
		return nil, err
	}
	return view, nil
}

func handleWriteFileLeaseRelease(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.WriteFileLeaseReleaseRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	principal, err := hostWritePrincipal(h.cc)
	if err != nil {
		return nil, err
	}
	guard, err := h.mutationGuard(ctx, hostapi.CapFilesWriteLease, req.Scope, false)
	if err != nil {
		return nil, err
	}
	var res hostapi.WriteFileLeaseReleaseResult
	if err := guard(ctx, func() error {
		h.markEffectInProgress()
		released, err := h.engine.ReleaseHostWriteLease(ctx, runtime.HostWriteLeaseReleaseRequest{
			Principal: principal,
			SessionID: req.Scope.SessionID,
			LeaseID:   req.LeaseID,
		})
		if err != nil {
			return fileWriteError(err, "", "")
		}
		res = hostapi.WriteFileLeaseReleaseResult{
			LeaseID:  strings.TrimSpace(req.LeaseID),
			Released: released,
		}
		return nil
	}); err != nil {
		return nil, fileWriteError(err, "", "")
	}
	h.markEffectCommitted(req.Scope.SessionID, "")
	if err := h.checkPostEffectHook(hostapi.MethodWriteFileLeaseRelease); err != nil {
		return nil, err
	}
	return res, nil
}

func handleWriteFileCAS(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.WriteFileCASRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	principal, err := hostWritePrincipal(h.cc)
	if err != nil {
		return nil, err
	}
	guard, err := h.mutationGuard(ctx, hostapi.CapFilesWriteCAS, req.Scope, false)
	if err != nil {
		return nil, err
	}
	var view hostapi.WriteFileCASResult
	if err := guard(ctx, func() error {
		h.markEffectInProgress()
		res, err := h.engine.WriteWorkspaceFileCAS(ctx, runtime.WriteWorkspaceFileRequest{
			Principal:        principal,
			SessionID:        req.Scope.SessionID,
			Path:             req.Path,
			Content:          req.Content,
			ExpectedRevision: req.ExpectedRevision,
			CreateIfMissing:  req.CreateIfMissing,
			LeaseID:          req.LeaseID,
			BOM:              req.BOM,
			EOL:              req.EOL,
		})
		if err != nil {
			return fileWriteError(err, req.Path, req.ExpectedRevision)
		}
		view = hostapi.WriteFileCASResult{
			Path:             res.Path,
			PreviousRevision: res.PreviousRevision,
			Revision:         res.Revision,
			Size:             res.Size,
			Created:          res.Created,
			Changed:          res.Changed,
			BOM:              res.BOM,
			EOL:              res.EOL,
		}
		return nil
	}); err != nil {
		return nil, fileWriteError(err, req.Path, req.ExpectedRevision)
	}
	h.markEffectCommitted(req.Scope.SessionID, "")
	if err := h.checkPostEffectHook(hostapi.MethodWriteFileCAS); err != nil {
		return nil, err
	}
	return view, nil
}

func diffPairSideView(s runtime.GitDiffPairSide) hostapi.GitDiffPairSideView {
	return hostapi.GitDiffPairSideView{
		Kind:          hostapi.GitDiffPairSideKind(s.Kind),
		Path:          s.Path,
		State:         hostapi.GitDiffPairSideState(s.State),
		Revision:      s.Revision,
		ObjectOID:     s.ObjectOID,
		Mode:          s.Mode,
		Size:          s.Size,
		Binary:        s.Binary,
		BOM:           s.BOM,
		EOL:           s.EOL,
		Content:       s.Content,
		OmittedReason: s.OmittedReason,
	}
}

func handleGitDiffPair(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.GitDiffPairRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Path) == "" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "path is required")
	}
	rreq := runtime.GitDiffPairRequest{
		Path:          req.Path,
		OldPath:       req.OldPath,
		Mode:          runtime.GitDiffPairMode(req.Mode),
		MaxSideBytes:  req.MaxSideBytes,
		MaxTotalBytes: req.MaxTotalBytes,
	}
	var (
		pair runtime.GitDiffPair
		err  error
	)
	if req.Scope.SessionID != "" {
		pair, err = h.engine.SessionGitDiffPair(ctx, req.Scope.SessionID, rreq)
	} else {
		pair, err = h.engine.GitDiffPair(ctx, rreq)
	}
	if err != nil {
		return nil, err
	}
	return hostapi.GitDiffPairView{
		Mode:             hostapi.GitDiffPairMode(pair.Mode),
		Status:           pair.Status,
		OldPath:          pair.OldPath,
		NewPath:          pair.NewPath,
		HeadOID:          pair.HeadOID,
		UnbornHead:       pair.UnbornHead,
		SnapshotRevision: pair.SnapshotRevision,
		Left:             diffPairSideView(pair.Left),
		Right:            diffPairSideView(pair.Right),
	}, nil
}
