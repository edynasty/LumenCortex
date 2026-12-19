package host

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/lsp"
)

// Diagnostics paging cursors are opaque HMAC-bound tokens: they carry only the next index inside
// one exact publication snapshot, and the binding covers the method-relevant scope so a cursor
// can never be replayed across paths, generations, revisions or sessions.

// p4CursorMac keys every diagnostics cursor with the per-facade random cursor key — never a
// public constant, so cursors are unforgeable offline.
func p4CursorMac(h *callEnv, parts ...string) string {
	mac := hmac.New(sha256.New, h.p3CursorKey[:])
	mac.Write([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(mac.Sum(nil))
}

// p4DiagScopeBinding covers the immutable scope of the admission: authenticated client, principal
// name, host workspace, request workspace, session, pinned checkout, language and path. A mismatch
// means the cursor was minted for a DIFFERENT query or caller — SCOPE_MISMATCH.
func p4DiagScopeBinding(h *callEnv, req hostapi.LSPDiagnosticsRequest) string {
	clientID, principal, checkout := "", "", ""
	if h.cc != nil {
		clientID = h.cc.ClientID
		principal = h.cc.Principal.Name
	}
	if h.p4 != nil {
		checkout = h.p4.checkoutDigest
	}
	return p4CursorMac(h, "scope", clientID, principal, h.workspaceID, req.Scope.WorkspaceID, req.Scope.SessionID, checkout, req.Language, req.Path)
}

// p4DiagCursorBinding is the combined signature over the exact paging position: immutable scope,
// authenticated principal, pinned checkout, generation, revision digest, publication sequence and
// index. A tampered index, a same-count publication overwrite (sequence moves), a cross-principal
// replay or a drifted checkout all fail verification.
func p4DiagCursorBinding(h *callEnv, req hostapi.LSPDiagnosticsRequest, generation uint64, digest string, pub lsp.Publication, index int, omitted bool) string {
	return p4CursorMac(h, "cur", p4DiagScopeBinding(h, req),
		strconv.FormatUint(generation, 10), digest, strconv.FormatUint(pub.Sequence, 10),
		strconv.Itoa(pub.Version), strconv.Itoa(index), strconv.FormatBool(omitted))
}

// The cursor payload carries the immutable-scope binding separately from the combined signature,
// so verification can distinguish a cursor of a different query (scope mismatch) from a drifted
// or stale snapshot of the same query (expired).
// The omission flag is part of the signed payload: dropping it in transit would let a tainted
// page masquerade as complete, so it is carried verbatim and bound into the signature.
func encodeP4DiagCursor(index int, scopeBinding, binding string, omitted bool) string {
	payload, _ := json.Marshal([]string{strconv.Itoa(index), scopeBinding, binding, strconv.FormatBool(omitted)})
	return "v1." + base64.RawURLEncoding.EncodeToString(payload)
}

func decodeP4DiagCursor(cursor string) (idx int, scopeBinding, binding string, omitted bool, err error) {
	if !strings.HasPrefix(cursor, "v1.") || len(cursor) > 512 {
		return 0, "", "", false, errCursorInvalid
	}
	raw, derr := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(cursor, "v1."))
	if derr != nil {
		return 0, "", "", false, errCursorInvalid
	}
	var parts []string
	if json.Unmarshal(raw, &parts) != nil || len(parts) != 4 {
		return 0, "", "", false, errCursorInvalid
	}
	n, cerr := strconv.Atoi(parts[0])
	if cerr != nil || n < 0 {
		return 0, "", "", false, errCursorInvalid
	}
	if parts[3] != "true" && parts[3] != "false" {
		return 0, "", "", false, errCursorInvalid
	}
	return n, parts[1], parts[2], parts[3] == "true", nil
}

var errCursorInvalid = errSimple("invalid cursor")

type simpleErr string

func (e simpleErr) Error() string { return string(e) }
func errSimple(s string) error    { return simpleErr(s) }

// A stable public scope fingerprint distinguishes a different caller/target
// from a new incarnation of the same target. Only the second MAC authorizes
// use. A changed per-facade key expires cursors instead of changing scope.
func p4PageScope(h *callEnv, target ...string) string {
	values := []string{h.cc.ClientID, h.cc.Principal.Name, h.workspaceID, h.p4.sessionID, h.p4.method.Name}
	digest := sha256.Sum256(mustMarshalP4(append(values, target...)))
	return hex.EncodeToString(digest[:])
}

func p4PageCursor(h *callEnv, scope, snapshot string, index int) string {
	binding := p4CursorMac(h, "wp2-page", scope, h.p4.incarnation, h.p4.checkoutDigest, snapshot, strconv.Itoa(index))
	return encodeP4DiagCursor(index, scope, binding, false)
}

func p4PageIndex(h *callEnv, cursor, scope, snapshot string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	i, got, _, _, err := decodeP4DiagCursor(cursor)
	if err != nil {
		return 0, hostapi.NewError(hostapi.CodeCursorExpired, "")
	}
	if !hmac.Equal([]byte(got), []byte(scope)) {
		return 0, hostapi.NewError(hostapi.CodeCursorScopeMismatch, "")
	}
	if !hmac.Equal([]byte(cursor), []byte(p4PageCursor(h, scope, snapshot, i))) {
		return 0, hostapi.NewError(hostapi.CodeCursorExpired, "")
	}
	return i, nil
}
