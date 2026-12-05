package hostapi

import (
	"encoding/json"
	"errors"
)

// Code is a stable error code. A client decides behaviour from Code and Retry, never from Message.
type Code string

const (
	CodeInvalidArgument        Code = "INVALID_ARGUMENT"
	CodePayloadTooLarge        Code = "PAYLOAD_TOO_LARGE"
	CodeNotFound               Code = "NOT_FOUND"
	CodeNotAuthenticated       Code = "NOT_AUTHENTICATED"
	CodePermissionDenied       Code = "PERMISSION_DENIED"
	CodeWorkspaceUntrusted     Code = "WORKSPACE_UNTRUSTED"
	CodeRunHeld                Code = "RUN_HELD"
	CodeCapacityExceeded       Code = "CAPACITY_EXCEEDED"
	CodeLeaseConflict          Code = "LEASE_CONFLICT"
	CodePreconditionFailed     Code = "PRECONDITION_FAILED"
	CodeStaleEpoch             Code = "STALE_EPOCH"
	CodeIdempotencyConflict    Code = "IDEMPOTENCY_CONFLICT"
	CodeReconciliationRequired Code = "RECONCILIATION_REQUIRED"
	CodeOutcomeUnknown         Code = "OUTCOME_UNKNOWN"
	CodeCursorExpired          Code = "CURSOR_EXPIRED"
	CodeCursorScopeMismatch    Code = "CURSOR_SCOPE_MISMATCH"
	CodeSchemaTooNew           Code = "SCHEMA_TOO_NEW"
	CodeNotSupported           Code = "NOT_SUPPORTED"
	CodeVersionIncompatible    Code = "VERSION_INCOMPATIBLE"
	CodeServerDraining         Code = "SERVER_DRAINING"
	CodeUnavailable            Code = "UNAVAILABLE"
	CodeDeadlineExceeded       Code = "DEADLINE_EXCEEDED"
	CodeCancelled              Code = "CANCELLED"
	CodeInternal               Code = "INTERNAL"
)

// Retry says what a client may do after an error. It is part of the code's contract.
type Retry string

const (
	// RetryNever: the same request fails the same way until the caller changes it.
	RetryNever Retry = "never"
	// RetrySameCommand: nothing was admitted; the same request (same commandId) may be sent again.
	RetrySameCommand Retry = "same_command"
	// RetryAfterRefresh: re-read the authoritative view, then decide on a new request.
	RetryAfterRefresh Retry = "after_refresh"
	// RetryAfterReconcile: an effect may have happened; read the receipt or the run first and never
	// resend a mutation under a new commandId to find out.
	RetryAfterReconcile Retry = "after_reconcile"
)

// Error is the one error shape of every method. Message is a safe, human explanation; it never carries
// a provider body, a DSN, a credential or a raw internal error. DiagnosticID names an INTERNAL error in
// the server's own diagnostics; it is not a key to match on.
type Error struct {
	Code         Code            `json:"code"`
	Message      string          `json:"message"`
	Retry        Retry           `json:"retry"`
	DiagnosticID string          `json:"diagnosticId,omitempty"`
	Details      json.RawMessage `json:"details,omitempty"`
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return string(e.Code) + ": " + e.Message
}

// Is matches another *Error by Code, so errors.Is(err, &hostapi.Error{Code: hostapi.CodeNotFound}) works.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t != nil && e != nil && t.Code == e.Code
}

// AsError returns the *Error inside err, if any.
func AsError(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) && e != nil {
		return e, true
	}
	return nil, false
}

// CodeOf is the stable code of err: its *Error's code, else CodeInternal (nil for a nil error).
func CodeOf(err error) Code {
	if err == nil {
		return ""
	}
	if e, ok := AsError(err); ok {
		return e.Code
	}
	return CodeInternal
}

type codeSpec struct {
	retry   Retry
	message string
}

var codeSpecs = map[Code]codeSpec{
	CodeInvalidArgument:        {RetryNever, "the request is not valid"},
	CodePayloadTooLarge:        {RetryNever, "the request is larger than the server accepts"},
	CodeNotFound:               {RetryNever, "the named object does not exist in this scope"},
	CodeNotAuthenticated:       {RetryNever, "the client is not authenticated"},
	CodePermissionDenied:       {RetryNever, "the operation is not permitted"},
	CodeWorkspaceUntrusted:     {RetryNever, "the workspace is not trusted for this operation"},
	CodeRunHeld:                {RetryAfterRefresh, "the session already has an active run"},
	CodeCapacityExceeded:       {RetryAfterRefresh, "a concurrency or queue limit is reached"},
	CodeLeaseConflict:          {RetryAfterRefresh, "another owner holds the resource"},
	CodePreconditionFailed:     {RetryAfterRefresh, "the state changed since it was read"},
	CodeStaleEpoch:             {RetryAfterRefresh, "the request names a run that is no longer current"},
	CodeIdempotencyConflict:    {RetryNever, "the command id was already used for a different request"},
	CodeReconciliationRequired: {RetryAfterReconcile, "the outcome of the command is not known to this server; reconcile from the session and run state"},
	CodeOutcomeUnknown:         {RetryAfterReconcile, "the effect may or may not have happened"},
	CodeCursorExpired:          {RetryAfterRefresh, "the cursor is older than retained history; rebuild the view"},
	CodeCursorScopeMismatch:    {RetryNever, "the cursor belongs to another scope"},
	CodeSchemaTooNew:           {RetryNever, "the stored data was written by a newer Core"},
	CodeNotSupported:           {RetryNever, "the operation or capability is not supported by this server"},
	CodeVersionIncompatible:    {RetryNever, "the client and server API versions are incompatible"},
	CodeServerDraining:         {RetryAfterReconcile, "the server is shutting down"},
	CodeUnavailable:            {RetryAfterReconcile, "the server could not be reached or a dependency is unavailable"},
	CodeDeadlineExceeded:       {RetryAfterReconcile, "the request deadline passed before an answer"},
	CodeCancelled:              {RetryAfterReconcile, "the request was cancelled by the caller"},
	CodeInternal:               {RetryAfterReconcile, "an internal error occurred"},
}

// Codes lists every v1 code.
func Codes() []Code {
	return []Code{
		CodeInvalidArgument, CodePayloadTooLarge, CodeNotFound, CodeNotAuthenticated, CodePermissionDenied,
		CodeWorkspaceUntrusted, CodeRunHeld, CodeCapacityExceeded, CodeLeaseConflict, CodePreconditionFailed,
		CodeStaleEpoch, CodeIdempotencyConflict, CodeReconciliationRequired, CodeOutcomeUnknown,
		CodeCursorExpired, CodeCursorScopeMismatch, CodeSchemaTooNew, CodeNotSupported, CodeVersionIncompatible,
		CodeServerDraining, CodeUnavailable, CodeDeadlineExceeded, CodeCancelled, CodeInternal,
	}
}

// Known reports a code this package defines. A client treats an unknown code like INTERNAL: no
// automatic retry of a mutation.
func (c Code) Known() bool { _, ok := codeSpecs[c]; return ok }

// DefaultRetry is the code's retry class; RetryAfterReconcile for an unknown code.
func (c Code) DefaultRetry() Retry {
	if s, ok := codeSpecs[c]; ok {
		return s.retry
	}
	return RetryAfterReconcile
}

// NewError builds an *Error with the code's safe default message and retry class. A non-empty message
// replaces the default; it must be composed by the server, never copied from an internal error.
func NewError(code Code, message string) *Error {
	s, ok := codeSpecs[code]
	if !ok {
		code, s = CodeInternal, codeSpecs[CodeInternal]
	}
	if message == "" {
		message = s.message
	}
	return &Error{Code: code, Message: message, Retry: s.retry}
}

// WithDetails returns e with details attached (encoding failures leave details empty).
func (e *Error) WithDetails(v any) *Error {
	if raw, err := json.Marshal(v); err == nil {
		e.Details = raw
	}
	return e
}
