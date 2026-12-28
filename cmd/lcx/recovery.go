package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/internal/daemon"
)

const recoveryUsage = "usage: lcx recovery <plan|verification|effects|inspections|inspection|read-observation|decision|inspect|review|reconcile|authorize|recover> --workspace ID [options]"

var (
	recoveryIDPattern     = regexp.MustCompile("^[A-Za-z0-9._:-]{1,128}$")
	recoveryEpochPattern  = regexp.MustCompile("^[1-9][0-9]{0,18}$")
	recoveryDigestPattern = regexp.MustCompile("^sha256:[0-9a-f]{64}$")
)

type recoveryCLICommand struct {
	op, method                                    string
	json, mutating, confirm, dispatched           bool
	profile                                       daemonPathFlags
	scope                                         hostapi.Scope
	parent, child, action, run, epoch, intentFile string
	ref                                           hostapi.RecoveryCommandRef
	request                                       any
}

func recoveryInvalid(message string) error {
	return hostapi.NewError(hostapi.CodeInvalidArgument, message)
}

func parseRecoveryCLI(args []string) (recoveryCLICommand, error) {
	var c recoveryCLICommand
	// Keep JSON error output even when flags cannot be parsed. Never echo raw args.
	for _, arg := range args {
		if arg == "--json" || arg == "--json=true" {
			c.json = true
		}
	}
	if len(args) == 0 {
		return c, recoveryInvalid(recoveryUsage)
	}
	switch args[0] {
	case "plan", "verification", "effects", "inspections", "inspection", "read-observation", "decision":
	case "inspect", "review", "reconcile", "authorize", "recover":
		c.mutating = true
	default:
		return c, recoveryInvalid(recoveryUsage)
	}
	c.op = args[0]
	fs := flag.NewFlagSet("recovery", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	pf := bindDaemonPathFlags(fs)
	fs.BoolVar(&c.json, "json", c.json, "emit the negotiated Host DTO or structured error")
	ws := fs.String("workspace", "", "already open workspace ID")
	if c.op != "verification" {
		fs.StringVar(&c.parent, "parent", "", "parent session ID")
	}
	hasSubject := c.op != "plan" && c.op != "verification" && c.op != "decision"
	var run, epoch, revision, session, ns, id, cursor, record, request, toolCall, execID, inspection, evidence, priorReview, disposition, digest, authNS, authID string
	var limit int
	if c.op == "verification" {
		fs.StringVar(&session, "session", "", "verification session ID")
	}
	if hasSubject || c.op == "decision" {
		fs.StringVar(&c.child, "child", "", "child session ID")
	}
	if hasSubject {
		fs.StringVar(&run, "run", "", "pinned child Run ID")
		fs.StringVar(&epoch, "epoch", "", "pinned child Run epoch as canonical decimal")
		fs.StringVar(&revision, "revision", "", "pinned subject revision")
	}
	if c.op == "plan" || c.op == "effects" || c.op == "inspections" {
		fs.StringVar(&cursor, "cursor", "", "server-provided continuation")
	}
	if c.op == "effects" || c.op == "inspections" {
		fs.IntVar(&limit, "limit", 0, "rows per page (default 32, max 100)")
	}
	switch c.op {
	case "inspection":
		fs.StringVar(&record, "record", "", "observation record ID")
	case "read-observation":
		fs.StringVar(&request, "request", "", "request ID")
		fs.StringVar(&toolCall, "tool-call", "", "tool call reference")
	case "decision":
		fs.StringVar(&ns, "namespace", "", "original command namespace")
		fs.StringVar(&id, "id", "", "original command ID")
	case "inspect", "review":
		fs.StringVar(&execID, "execution", "", "unknown execution ID")
	}
	if c.op == "review" {
		fs.StringVar(&inspection, "inspection", "", "latest inspection record ID")
		fs.StringVar(&evidence, "evidence", "", "expected evidence digest")
		fs.StringVar(&priorReview, "previous-review", "", "expected review ID or explicit none")
		fs.StringVar(&disposition, "disposition", "", "acknowledge, request_repair, or request_authorization")
	}
	if c.op == "authorize" || c.op == "recover" {
		fs.StringVar(&c.action, "action", "", "explicit recovery action")
		fs.StringVar(&digest, "confirm-worktree-digest", "", "separately confirmed Host worktree digest")
	}
	if c.op == "recover" {
		fs.StringVar(&authNS, "authorization-namespace", "", "original Authorize namespace")
		fs.StringVar(&authID, "authorization-id", "", "original Authorize command ID")
	}
	if c.mutating {
		fs.StringVar(&ns, "command-namespace", "", "explicit Host command namespace")
		fs.StringVar(&id, "command-id", "", "explicit Host command ID")
		fs.StringVar(&c.intentFile, "intent-file", "", "new file in a private directory for the pending intent and receipt reference")
		fs.BoolVar(&c.confirm, "confirm", false, "explicit confirmation (required for noninteractive submission)")
	}
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return c, recoveryInvalid("unknown flag, missing flag value, or positional argument")
	}
	c.profile = *pf

	if !recoveryIDPattern.MatchString(*ws) {
		return c, recoveryInvalid("--workspace must be a valid workspace ID")
	}
	c.scope.WorkspaceID = *ws
	if c.op == "verification" {
		if !recoveryIDPattern.MatchString(session) {
			return c, recoveryInvalid("--session must be a valid session ID")
		}
		c.scope.SessionID = session
	} else {
		if !recoveryIDPattern.MatchString(c.parent) {
			return c, recoveryInvalid("--parent must be a valid parent ID")
		}
		c.scope.SessionID = c.parent
	}
	if hasSubject || c.op == "decision" {
		if !recoveryIDPattern.MatchString(c.child) || c.child == c.parent {
			return c, recoveryInvalid("--child must be a valid child ID distinct from --parent")
		}
		c.scope.SessionID = c.child
	}
	if hasSubject {
		_, epochErr := strconv.ParseInt(epoch, 10, 64)
		if !recoveryIDPattern.MatchString(run) || !recoveryEpochPattern.MatchString(epoch) ||
			epochErr != nil || !recoveryDigestPattern.MatchString(revision) {
			return c, recoveryInvalid("--run, canonical --epoch and digest --revision are required")
		}
		c.run, c.epoch = run, epoch
	}
	if len(cursor) > hostapi.MaxRequestBytes || limit < 0 || limit > 100 {
		return c, recoveryInvalid("invalid page cursor or limit")
	}
	if c.mutating || c.op == "decision" {
		if !validRecoveryCLIRef(ns, id) {
			return c, recoveryInvalid("a command namespace and ID are required")
		}
		c.ref = hostapi.RecoveryCommandRef{CommandNamespace: ns, CommandID: id}
	}
	if c.mutating && strings.TrimSpace(c.intentFile) == "" {
		return c, recoveryInvalid("an --intent-file in a private directory is required")
	}
	var expectedReview *string
	if c.op == "review" {
		if !recoveryIDPattern.MatchString(inspection) || !recoveryDigestPattern.MatchString(evidence) {
			return c, recoveryInvalid("--inspection and digest --evidence are required")
		}
		switch disposition {
		case "acknowledge", "request_repair", "request_authorization":
		default:
			return c, recoveryInvalid("--disposition is required")
		}
		c.action = disposition
		if priorReview != "none" {
			if !recoveryIDPattern.MatchString(priorReview) {
				return c, recoveryInvalid("--previous-review must be a review ID or explicit none")
			}
			expectedReview = &priorReview
		}
	}
	if (c.op == "inspect" || c.op == "review") && !recoveryIDPattern.MatchString(execID) {
		return c, recoveryInvalid("--execution must be a valid execution ID")
	}
	if c.op == "inspection" && !recoveryIDPattern.MatchString(record) {
		return c, recoveryInvalid("--record must be a valid observation ID")
	}
	if c.op == "read-observation" && (!recoveryIDPattern.MatchString(request) || strings.TrimSpace(toolCall) == "" || len(toolCall) > hostapi.MaxRequestBytes) {
		return c, recoveryInvalid("--request and --tool-call are required")
	}
	if c.op == "authorize" && c.action != "resume" {
		return c, recoveryInvalid("--action resume is required")
	}
	var auth *hostapi.RecoveryCommandRef
	if c.op == "recover" {
		switch c.action {
		case "resume", "abandon", "restart", "re-explore":
		default:
			return c, recoveryInvalid("--action must be resume, abandon, restart, or re-explore")
		}
		if authNS != "" || authID != "" {
			if c.action != "resume" || !validRecoveryCLIRef(authNS, authID) || (authNS == ns && authID == id) {
				return c, recoveryInvalid("a distinct, complete authorization reference is valid only for resume")
			}
			auth = &hostapi.RecoveryCommandRef{CommandNamespace: authNS, CommandID: authID}
		}
	}
	if digest != "" && (c.action != "resume" || !recoveryDigestPattern.MatchString(digest)) {
		return c, recoveryInvalid("--confirm-worktree-digest must be a digest and is valid only for resume")
	}

	switch c.op {
	case "plan":
		c.method = hostapi.MethodRecoveryChildPlan
		c.request = hostapi.RecoveryChildPlanRequest{Scope: c.scope, Cursor: cursor}
	case "verification":
		c.method = hostapi.MethodVerificationGet
		c.request = hostapi.VerificationGetRequest{Scope: c.scope}
	case "effects":
		c.method = hostapi.MethodRecoveryChildEffects
		c.request = hostapi.RecoveryChildEffectsRequest{Scope: c.scope, ParentID: c.parent, RunID: run, RunEpoch: epoch, SubjectRevision: revision, Cursor: cursor, Limit: limit}
	case "inspections":
		c.method = hostapi.MethodRecoveryChildInspections
		c.request = hostapi.RecoveryChildInspectionsRequest{Scope: c.scope, ParentID: c.parent, RunID: run, RunEpoch: epoch, SubjectRevision: revision, Cursor: cursor, Limit: limit}
	case "inspection":
		c.method = hostapi.MethodRecoveryChildInspection
		c.request = hostapi.RecoveryChildInspectionRequest{Scope: c.scope, ParentID: c.parent, RunID: run, RunEpoch: epoch, SubjectRevision: revision, RecordID: record}
	case "read-observation":
		c.method = hostapi.MethodRecoveryChildReadObservation
		c.request = hostapi.RecoveryChildReadObservationRequest{Scope: c.scope, ParentID: c.parent, RunID: run, RunEpoch: epoch, SubjectRevision: revision, RequestID: request, ToolCallID: toolCall}
	case "decision":
		c.method = hostapi.MethodRecoveryChildDecision
		c.request = hostapi.RecoveryChildDecisionRequest{Scope: c.scope, ParentID: c.parent, Command: c.ref}
	case "inspect":
		c.method = hostapi.MethodRecoveryChildInspect
		c.request = hostapi.RecoveryChildInspectRequest{Scope: c.scope, ParentID: c.parent, RunID: run, RunEpoch: epoch, SubjectRevision: revision, ExecutionID: execID}
	case "review":
		c.method = hostapi.MethodRecoveryChildReview
		c.request = hostapi.RecoveryChildReviewRequest{Scope: c.scope, ParentID: c.parent, RunID: run, RunEpoch: epoch, SubjectRevision: revision, ExecutionID: execID, InspectionID: inspection, ExpectedEvidenceDigest: evidence, ExpectedReviewID: expectedReview, Disposition: disposition}
	case "reconcile":
		c.method = hostapi.MethodRecoveryChildReconcile
		c.request = hostapi.RecoveryChildReconcileRequest{Scope: c.scope, ParentID: c.parent, RunID: run, RunEpoch: epoch, SubjectRevision: revision}
	case "authorize":
		c.method = hostapi.MethodRecoveryChildAuthorize
		c.request = hostapi.RecoveryChildAuthorizeRequest{Scope: c.scope, ParentID: c.parent, RunID: run, RunEpoch: epoch, SubjectRevision: revision, Action: c.action, ConfirmWorktreeDigest: digest}
	case "recover":
		c.method = hostapi.MethodRecoveryChildRecover
		c.request = hostapi.RecoveryChildRecoverRequest{Scope: c.scope, ParentID: c.parent, RunID: run, RunEpoch: epoch, SubjectRevision: revision, Action: c.action, Authorization: auth, ConfirmWorktreeDigest: digest}
	}
	return c, nil
}

func validRecoveryCLIRef(ns, id string) bool {
	return recoveryIDPattern.MatchString(ns) && recoveryIDPattern.MatchString(id)
}

type recoveryDialFunc func(context.Context, daemonPathFlags) (*hostclient.Client, func(), error)

func dialRecovery(ctx context.Context, pf daemonPathFlags) (*hostclient.Client, func(), error) {
	token := strings.TrimSpace(os.Getenv("LCX_DAEMON_TOKEN"))
	if token == "" {
		return nil, nil, hostapi.NewError(hostapi.CodeNotAuthenticated, "LCX_DAEMON_TOKEN is required")
	}
	paths, err := daemon.ResolveProfilePaths(pf.profile, pf.runtimeDir, pf.stateDir)
	if err != nil {
		return nil, nil, recoveryInvalid("invalid daemon profile or paths")
	}
	// Only a running local daemon can handle recovery; no ensure, attach or Engine fallback.
	ep, running, err := daemon.IsRunning(paths)
	if err != nil || !running {
		return nil, nil, hostapi.NewError(hostapi.CodeUnavailable, "an existing local daemon is required")
	}
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: ep.SocketPath, Token: token})
	if err != nil {
		return nil, nil, hostapi.NewError(hostapi.CodeUnavailable, "cannot connect to the existing daemon")
	}
	cli, err := hostclient.Dial(ctx, tr, "lcx recovery", currentBuild().Version)
	if err != nil {
		tr.Close()
		return nil, nil, err
	}
	return cli, tr.Close, nil
}

type recoveryCLIResult struct {
	Result  any                     `json:"result"`
	Receipt *hostapi.CommandReceipt `json:"receipt,omitempty"`
}

func runRecoveryCommand(ctx context.Context, args []string, in *os.File, out, diagnostic io.Writer) error {
	fi, err := in.Stat()
	interactive := err == nil && fi.Mode()&os.ModeCharDevice != 0
	return runRecoveryCLI(ctx, args, in, out, diagnostic, interactive, dialRecovery)
}

func runRecoveryCLI(ctx context.Context, args []string, in io.Reader, out, diagnostic io.Writer, interactive bool, dial recoveryDialFunc) error {
	c, err := parseRecoveryCLI(args)
	if err != nil {
		return writeRecoveryCLIError(out, c, err)
	}
	if c.mutating {
		if interactive {
			// Never print arbitrary flags or a token; operation/action and these IDs are validated.
			if _, err := fmt.Fprintf(diagnostic, "%s %s in workspace %s for parent %s, child %s, run %s (epoch %s). Type yes to confirm: ", c.op, c.action, c.scope.WorkspaceID, c.parent, c.child, c.run, c.epoch); err != nil {
				return writeRecoveryCLIError(out, c, hostapi.NewError(hostapi.CodeUnavailable, "cannot display confirmation"))
			}
			answer, err := bufio.NewReaderSize(in, 32).ReadSlice('\n')
			if err != nil || strings.TrimSpace(string(answer)) != "yes" {
				return writeRecoveryCLIError(out, c, hostapi.NewError(hostapi.CodeCancelled, "recovery action not confirmed"))
			}
		} else if !c.confirm {
			return writeRecoveryCLIError(out, c, recoveryInvalid("--confirm is required for noninteractive recovery actions"))
		}
	}
	client, closeClient, err := dial(ctx, c.profile)
	if err != nil {
		return writeRecoveryCLIError(out, c, err)
	}
	defer closeClient()
	if client.Handshake().Transport != hostapi.TransportDaemon {
		return writeRecoveryCLIError(out, c, hostapi.NewError(hostapi.CodeNotSupported, "recovery CLI requires the local daemon"))
	}
	if c.mutating {
		if err := preserveRecoveryCLIIntent(c, client.Handshake().ServerInstanceID); err != nil {
			return writeRecoveryCLIError(out, c, err)
		}
	}
	c.dispatched = true
	result, receipt, err := c.dispatch(ctx, client)
	if err != nil {
		return writeRecoveryCLIError(out, c, err)
	}
	if c.mutating {
		result = recoveryCLIResult{Result: result, Receipt: receipt}
	}
	enc := json.NewEncoder(out)
	if !c.json {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(result)
}

// Preserve the exact method, normalized DTO and receipt reference before submission without
// storing credentials or replacing any previous intent. The caller chooses a private path.
func preserveRecoveryCLIIntent(c recoveryCLICommand, server string) error {
	private := struct {
		Version int                        `json:"version"`
		Server  string                     `json:"serverInstanceId"`
		Method  string                     `json:"method"`
		Receipt hostapi.RecoveryCommandRef `json:"receiptReference"`
		Params  any                        `json:"params"`
	}{1, server, c.method, c.ref, c.request}
	data, err := json.Marshal(private)
	if err != nil || len(data) > 8192 {
		return recoveryInvalid("invalid or oversized recovery intent")
	}
	refuse := hostapi.NewError(hostapi.CodeUnavailable, "cannot safely preserve the pending recovery intent; no command was sent")
	if runtime.GOOS == "windows" {
		return refuse // Unix IPC only; POSIX mode bits do not establish Windows ACL privacy.
	}
	dir, err := os.Open(filepath.Dir(c.intentFile))
	if err != nil {
		return refuse
	}
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return refuse
	}
	file, err := os.OpenFile(c.intentFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return refuse
	}
	_, writeErr := file.Write(append(data, '\n'))
	syncErr := file.Sync()
	closeErr := file.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil || dir.Sync() != nil {
		return refuse
	}
	return nil
}

func writeRecoveryCLIError(out io.Writer, c recoveryCLICommand, err error) error {
	safe := hostapi.NewError(hostapi.CodeOf(err), "")
	if he, ok := hostapi.AsError(err); ok {
		// Do not include provider/user echoes or raw diagnostics. Keep only the
		// whitelisted worktree-confirmation details usable in a new explicit intent.
		if he.Retry == hostapi.RetryNever || he.Retry == hostapi.RetrySameCommand || he.Retry == hostapi.RetryAfterRefresh || he.Retry == hostapi.RetryAfterReconcile {
			safe.Retry = he.Retry
		}
		if c.op == "authorize" || c.op == "recover" {
			var detail struct {
				Reason         string `json:"reason"`
				CurrentDigest  string `json:"currentDigest"`
				MissingWitness *bool  `json:"missingWitness"`
			}
			if he.Code == hostapi.CodePreconditionFailed && json.Unmarshal(he.Details, &detail) == nil &&
				detail.Reason == "worktree_confirmation_required" && recoveryDigestPattern.MatchString(detail.CurrentDigest) && detail.MissingWitness != nil {
				safe.WithDetails(detail)
			}
		}
	}
	op := c.op
	if op == "" {
		op = "recovery"
	}
	if c.json {
		status := "refused"
		switch safe.Code {
		case hostapi.CodeNotSupported, hostapi.CodeVersionIncompatible:
			status = "unsupported"
		case hostapi.CodeOutcomeUnknown, hostapi.CodeReconciliationRequired:
			status = "indeterminate"
		case hostapi.CodeUnavailable, hostapi.CodeDeadlineExceeded, hostapi.CodeInternal:
			status = "unavailable"
		case hostapi.CodePermissionDenied, hostapi.CodeNotAuthenticated:
			status = "not_permitted"
		case hostapi.CodeStaleEpoch, hostapi.CodeCursorExpired:
			status = "stale"
		case hostapi.CodeCancelled:
			status = "cancelled"
		}
		if c.mutating && c.dispatched && safe.Retry == hostapi.RetryAfterReconcile {
			status = "indeterminate"
		}
		if err := json.NewEncoder(out).Encode(struct {
			Operation string         `json:"operation"`
			Status    string         `json:"status"`
			Error     *hostapi.Error `json:"error"`
		}{op, status, safe}); err != nil {
			return err
		}
	} else if safe.Code == hostapi.CodeInvalidArgument {
		// Local validation messages are bounded constants, but never echo server errors.
		if c.method == "" {
			return err
		}
	}
	return safe
}

func (c recoveryCLICommand) dispatch(ctx context.Context, client *hostclient.Client) (any, *hostapi.CommandReceipt, error) {
	switch req := c.request.(type) {
	case hostapi.RecoveryChildPlanRequest:
		result, err := client.RecoveryChildPlan(ctx, req)
		return result, nil, err
	case hostapi.VerificationGetRequest:
		result, err := client.VerificationGet(ctx, req)
		return result, nil, err
	case hostapi.RecoveryChildEffectsRequest:
		result, err := client.RecoveryChildEffects(ctx, req)
		return result, nil, err
	case hostapi.RecoveryChildInspectionsRequest:
		result, err := client.RecoveryChildInspections(ctx, req)
		return result, nil, err
	case hostapi.RecoveryChildInspectionRequest:
		result, err := client.RecoveryChildInspection(ctx, req)
		return result, nil, err
	case hostapi.RecoveryChildReadObservationRequest:
		result, err := client.RecoveryChildReadObservation(ctx, req)
		return result, nil, err
	case hostapi.RecoveryChildDecisionRequest:
		result, err := client.RecoveryChildDecision(ctx, req)
		return result, nil, err
	case hostapi.RecoveryChildInspectRequest:
		return client.RecoveryChildInspect(ctx, c.ref, req)
	case hostapi.RecoveryChildReviewRequest:
		return client.RecoveryChildReview(ctx, c.ref, req)
	case hostapi.RecoveryChildReconcileRequest:
		return client.RecoveryChildReconcile(ctx, c.ref, req)
	case hostapi.RecoveryChildAuthorizeRequest:
		return client.RecoveryChildAuthorize(ctx, c.ref, req)
	case hostapi.RecoveryChildRecoverRequest:
		return client.RecoveryChildRecover(ctx, c.ref, req)
	default:
		return nil, nil, recoveryInvalid("unknown recovery operation")
	}
}
