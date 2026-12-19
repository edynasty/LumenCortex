package host

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/lsp"
)

// Remaining CORE-P4-SubWP1 unary handlers: guarded disk synchronization and read-only published
// diagnostics.

// p4Bounded size-checks one unary result: list and other unary results stay within the 512 KiB
// projection limit.
func p4Bounded(method string, v any) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(raw) > 512<<10 {
		return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
	}
	return v, nil
}

// p4ReadControlledFile reads one authorized regular UTF-8 file inside the canonical root. The
// relative path passed admission validation; here resolution never follows an escaping symlink,
// protected components are rejected at any depth and case folding, and only a stable regular file
// of at most MaxDocumentBytes without NUL returns bytes plus its disk digest.
func p4ReadControlledFile(root, rel string) ([]byte, string, error) {
	if !hostapi.ValidP4RelativePath(rel) {
		return nil, "", hostapi.NewError(hostapi.CodeInvalidArgument, "")
	}
	for _, seg := range strings.Split(rel, "/") {
		lower := strings.ToLower(seg)
		if lower == ".git" || lower == ".lumencortex" {
			return nil, "", hostapi.NewError(hostapi.CodeNotFound, "")
		}
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, "", hostapi.NewError(hostapi.CodeNotFound, "")
	}
	f, err := p4OpenControlledFile(realRoot, filepath.ToSlash(filepath.FromSlash(rel)))
	if err != nil {
		switch err {
		case errP4FileSymlink:
			return nil, "", hostapi.NewError(hostapi.CodeNotFound, "")
		case errP4FileUnsupported:
			return nil, "", hostapi.NewError(hostapi.CodeNotSupported, "")
		default:
			return nil, "", hostapi.NewError(hostapi.CodeNotFound, "")
		}
	}
	raw, rerr := p4ReadOpenedFile(f, lsp.MaxDocumentBytes)
	if rerr != nil {
		switch rerr {
		case errP4FileTooLarge:
			return nil, "", hostapi.NewError(hostapi.CodePayloadTooLarge, "")
		case errP4FileUnstable:
			return nil, "", hostapi.NewError(hostapi.CodePreconditionFailed, "")
		default:
			return nil, "", hostapi.NewError(hostapi.CodeNotFound, "")
		}
	}
	if !utf8.Valid(raw) {
		return nil, "", hostapi.NewError(hostapi.CodeInvalidArgument, "")
	}
	for _, b := range raw {
		if b == 0 {
			return nil, "", hostapi.NewError(hostapi.CodeInvalidArgument, "")
		}
	}
	sum := sha256.Sum256(raw)
	return raw, "sha256:" + hex.EncodeToString(sum[:]), nil
}

// handleP4LSPSyncDisk synchronizes the exact authorized disk bytes of one file into a ready
// target server. The same controlled bytes the digest was computed over are what the server
// receives; there is no second uncontrolled read anywhere in the chain.
func handleP4LSPSyncDisk(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.LSPSyncDiskRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	svc, root, err := h.engine.HostLSPService(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, h.p4Error(err)
	}
	client, err := svc.Ready(req.Target.Language, parseP4Pos(req.Target.Generation))
	if err != nil {
		return nil, h.p4Error(err)
	}
	if v, ok := svc.LiveView(req.Target.Language, parseP4Pos(req.Target.Generation)); ok {
		instID := h.engine.HostServerInstanceID(h.cc.ServerInstanceID)
		if req.Target.ServerInstanceID != instID || v.Language != req.Target.Language {
			return nil, hostapi.NewError(hostapi.CodeNotFound, "")
		}
	} else {
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	// The file must be one this language server actually owns: syncing a foreign file into a
	// server fabricates evidence the diagnostics surface would then have to disown.
	if !svc.MapsFile(req.Target.Language, req.Path) {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "")
	}
	bytes, digest, err := p4ReadControlledFile(root, req.Path)
	if err != nil {
		return nil, err
	}
	if digest != req.ExpectedRevision {
		return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "")
	}
	// A short pin holds the exact generation across the controlled write: the server cannot be
	// stopped or reaped mid-sync, so the recorded binding always belongs to a live instance.
	release, err := svc.AcquireReference(req.Target.Language, parseP4Pos(req.Target.Generation))
	if err != nil {
		return nil, h.p4Error(err)
	}
	defer release()
	effectRelease, err := h.p4EffectBarrier(ctx)
	if err != nil {
		return nil, err
	}
	defer effectRelease()
	h.markEffectInProgress()
	_, version, err := client.SyncDocumentBytes(filepath.Join(root, filepath.FromSlash(req.Path)), bytes)
	if err != nil {
		return nil, h.p4Error(err)
	}
	// Record the confirmed version binding only after the notification chain succeeded.
	svc.RecordSync(req.Target.Language, parseP4Pos(req.Target.Generation), req.Path, version, digest)
	h.markEffectCommitted(req.Scope.SessionID, "")
	return p4Bounded(hostapi.MethodLSPSyncDisk, hostapi.LSPSyncDiskResult{
		Target:          req.Target,
		Revision:        digest,
		DocumentVersion: strconv.Itoa(version),
	})
}

// handleP4LSPDiagnostics observes confirmed publications only: it never starts a server, never
// synchronizes a document and never infers content. Only a publishDiagnostics notification whose
// generation, URI, document version and disk digest all match the current authorized file counts
// as published.
func handleP4LSPDiagnostics(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.LSPDiagnosticsRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	limit := req.Limit
	if limit == 0 {
		limit = 100
	}
	// The cursor is decoded exactly once, before any file or server probing: the immutable scope
	// is validated up-front so cross-query cursors are SCOPE_MISMATCH on every path — including a
	// missing file — and in-scope cursors against a stopped, restarted or unpublished snapshot are
	// uniformly CURSOR_EXPIRED, never silently re-paged empty states.
	start := 0
	priorOmitted := false
	cursorBound := ""
	if req.Cursor != "" {
		idx, cursorScope, bound, omit, cerr := decodeP4DiagCursor(req.Cursor)
		if cerr != nil {
			return nil, hostapi.NewError(hostapi.CodeCursorExpired, "")
		}
		if cursorScope != p4DiagScopeBinding(h, req) {
			return nil, hostapi.NewError(hostapi.CodeCursorScopeMismatch, "")
		}
		start, priorOmitted, cursorBound = idx, omit, bound
	}
	svc, root, err := h.engine.HostLSPService(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, h.p4Error(err)
	}
	out := hostapi.LSPDiagnosticsView{
		State:       "not-running",
		Diagnostics: []hostapi.LSPDiagnosticView{},
	}
	// The disk file must be a valid authorized target even when nothing runs: probing never leaks
	// existence distinctions, so all failure shapes collapse to the same typed refusal.
	digestBytes, digest, err := p4ReadControlledFile(root, req.Path)
	if err != nil {
		return nil, err
	}
	_ = digestBytes
	if req.ExpectedRevision != "" && req.ExpectedRevision != digest && req.Cursor == "" {
		return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "")
	}
	// A continuation never licenses a revision the caller did not pin: with a cursor the same
	// mismatch is enforced after the cursor MAC verifies (genuine drift never passes the MAC —
	// the digest is part of the binding — so this only fires on a live unchanged file).
	out.Revision = digest
	h.p4.revalidate = func(context.Context) error {
		_, latest, e := p4ReadControlledFile(root, req.Path)
		if e != nil || latest != digest {
			return hostapi.NewError(hostapi.CodePreconditionFailed, "")
		}
		return nil
	}
	cursorExpired := func() error {
		if req.Cursor != "" {
			return hostapi.NewError(hostapi.CodeCursorExpired, "")
		}
		return nil
	}
	if !svc.MapsFile(req.Language, req.Path) {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "")
	}
	gen := svc.LiveGeneration(req.Language)
	if gen == 0 {
		if err := cursorExpired(); err != nil {
			return nil, err
		}
		return p4Bounded(hostapi.MethodLSPDiagnostics, out)
	}
	// A short pin holds the exact generation across the whole read: the evidence assembled below
	// always belongs to one live instance, never a server that died mid-read.
	release, relErr := svc.AcquireReference(req.Language, gen)
	if relErr != nil {
		if cerr := cursorExpired(); cerr != nil {
			return nil, cerr
		}
		return p4Bounded(hostapi.MethodLSPDiagnostics, out)
	}
	defer release()
	ref := p4LSPRef(h.engine.HostServerInstanceID(h.cc.ServerInstanceID), req.Language, gen)
	out.Target = &ref
	client, err := svc.Ready(req.Language, gen)
	if err != nil {
		if cerr := cursorExpired(); cerr != nil {
			return nil, cerr
		}
		return p4Bounded(hostapi.MethodLSPDiagnostics, out)
	}
	absPath := filepath.Join(root, filepath.FromSlash(req.Path))
	uri := lsp.FileURIFor(absPath)
	synced, ok := svc.SyncedVersion(req.Language, gen, req.Path)
	if !ok || synced.Digest != digest {
		if cerr := cursorExpired(); cerr != nil {
			return nil, cerr
		}
		// A digest mismatch means the confirmed document no longer matches the disk file: any
		// captured publication is stale evidence, never a false clean. A missing or evicted
		// binding is absence, not cleanliness.
		if ok && synced.Digest != digest {
			_, out.Stale = client.LatestPublication(uri)
		}
		out.State = "not-published"
		return p4Bounded(hostapi.MethodLSPDiagnostics, out)
	}
	// Document drift invalidation: the shared in-memory document must still be exactly the
	// confirmed version. A tool edit or a later sync advancing it makes the host's binding stale
	// evidence — the publication of the confirmed version no longer describes what the server
	// analyzes, so it is reported stale and never served as current.
	if current, has := client.DocumentVersion(absPath); has && current != synced.Version {
		if cerr := cursorExpired(); cerr != nil {
			return nil, cerr
		}
		out.State = "not-published"
		out.Stale = true
		return p4Bounded(hostapi.MethodLSPDiagnostics, out)
	}
	pub, ok := client.PublicationForVersion(uri, synced.Version)
	if !ok {
		// A publication of an older version is stale evidence: reported, never served. A
		// versionless or absent publication is never a false clean.
		if cerr := cursorExpired(); cerr != nil {
			return nil, cerr
		}
		if older, has := client.LatestPublication(uri); has && older.HasVersion && older.Version < synced.Version {
			out.State = "not-published"
			out.Stale = true
			return p4Bounded(hostapi.MethodLSPDiagnostics, out)
		}
		out.State = "not-published"
		return p4Bounded(hostapi.MethodLSPDiagnostics, out)
	}
	if !pub.HasVersion {
		// A versionless capture can never bind a confirmed version: not-published, never clean.
		if cerr := cursorExpired(); cerr != nil {
			return nil, cerr
		}
		out.State = "not-published"
		return p4Bounded(hostapi.MethodLSPDiagnostics, out)
	}
	// The signed cursor position verifies against the exact snapshot only now that the
	// publication is pinned: index, scope, generation, revision, sequence and carried omission.
	if req.Cursor != "" {
		want := p4DiagCursorBinding(h, req, gen, digest, pub, start, priorOmitted)
		if cursorBound != want {
			return nil, hostapi.NewError(hostapi.CodeCursorExpired, "")
		}
		if req.ExpectedRevision != "" && req.ExpectedRevision != digest {
			return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "")
		}
	}
	out.State = "published"
	out.PublishedRevision = digest

	items := pub.Items
	// Omission is the server's own pre-truncation count exceeding what the capture retained:
	// exact evidence, never inferred from a full buffer. The capture cap is applied in client.go
	// before the publication is stored, so len(items) is already bounded.
	omitted := pub.TotalCount > len(pub.Items)
	if start > len(items) {
		return nil, hostapi.NewError(hostapi.CodeCursorExpired, "")
	}
	page := items[start:]
	if len(page) > limit {
		page = page[:limit]
	}
	// Sanitize exactly once: each diagnostic's own omission folds into a running prefix so any
	// dropped field — on this page or any prior one — taints every continuation, and pagination
	// itself is never an omission.
	omittedPrefix := make([]bool, len(page)+1)
	omittedPrefix[0] = omitted || priorOmitted
	views := make([]hostapi.LSPDiagnosticView, len(page))
	for i, d := range page {
		v, dropped := p4SanitizeDiagnostic(d)
		views[i] = v
		omittedPrefix[i+1] = omittedPrefix[i] || dropped
	}
	pageAt := func(n int) hostapi.LSPDiagnosticsView {
		v := out
		v.Diagnostics = views[:n]
		if len(v.Diagnostics) == 0 {
			v.Diagnostics = []hostapi.LSPDiagnosticView{}
		}
		v.Omitted = omittedPrefix[n]
		consumed := start + n
		if consumed < len(items) {
			v.NextCursor = encodeP4DiagCursor(consumed, p4DiagScopeBinding(h, req), p4DiagCursorBinding(h, req, gen, digest, pub, consumed, v.Omitted), v.Omitted)
		} else {
			v.Complete = !v.Omitted
		}
		return v
	}
	// The page fits the exact encoded wire budget: binary search the greatest prefix of the
	// count-limited candidates whose fully sanitized, cursor-carrying response encodes within
	// the budget. Zero fitting entries while candidates remain is PayloadTooLarge — never a
	// fake empty page, never a fake omission.
	lo, hi := 0, len(page)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if raw, err := json.Marshal(pageAt(mid)); err == nil && len(raw) <= maxP4DiagPageBytes {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 && len(page) > 0 {
		return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
	}
	return pageAt(lo), nil
}

func p4CodeString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return string(n)
	}
	return ""
}

// p4ScrubPathful drops an entire string when it contains a path separator anywhere: masking
// separators character-by-character would still leak the shape of a path, so a field that looks
// like it embeds one is omitted wholesale. Returns (text, omitted).
func p4ScrubPathful(value string, maxBytes int) (string, bool) {
	if strings.ContainsAny(value, "/\\") {
		return "", strings.TrimSpace(value) != ""
	}
	out := sanitizeP4Text(value, maxBytes)
	if out == "" && strings.TrimSpace(value) != "" {
		return "", true
	}
	// Any nonempty truncation is content the caller never saw: an omission, exactly marked.
	return out, out != value
}

// p4SanitizeDiagnostic projects one diagnostic through the field whitelist: UTF-16 coordinates
// preserved, message/source/code scrubbed of controls and markup, and any field embedding a path
// dropped whole with the omission marked.
func p4SanitizeDiagnostic(d lsp.Diagnostic) (hostapi.LSPDiagnosticView, bool) {
	message, msgOmitted := p4ScrubPathful(d.Message, 4096)
	source, srcOmitted := p4ScrubPathful(d.Source, 256)
	code, codeOmitted := p4ScrubPathful(p4CodeString(d.Code), 256)
	out := hostapi.LSPDiagnosticView{
		StartLine:      d.Range.Start.Line,
		StartCharacter: d.Range.Start.Character,
		EndLine:        d.Range.End.Line,
		EndCharacter:   d.Range.End.Character,
		Severity:       d.Severity,
		Message:        message,
		Source:         source,
		Code:           code,
	}
	omitted := msgOmitted || srcOmitted || codeOmitted
	// Invalid coordinates — negative positions, inverted ranges, unrepresentable UTF-16 units —
	// are dropped whole rather than served as evidence; the omission is marked exactly.
	if d.Range.Start.Line < 0 || d.Range.Start.Character < 0 || d.Range.End.Line < 0 || d.Range.End.Character < 0 ||
		d.Range.End.Line < d.Range.Start.Line ||
		(d.Range.End.Line == d.Range.Start.Line && d.Range.End.Character < d.Range.Start.Character) {
		out.StartLine, out.StartCharacter, out.EndLine, out.EndCharacter = 0, 0, 0, 0
		omitted = true
	}
	out.Omitted = omitted
	return out, omitted
}

type p4FileErr string

func (e p4FileErr) Error() string { return string(e) }

const (
	errP4FileMissing     = p4FileErr("missing")
	errP4FileSymlink     = p4FileErr("symlink")
	errP4FileTooLarge    = p4FileErr("too_large")
	errP4FileUnstable    = p4FileErr("unstable")
	errP4FileUnsupported = p4FileErr("unsupported")
)

// maxP4DiagPageBytes bounds the serialized diagnostic content of one page; the exact wire cap of
// the response envelope is enforced separately by p4Bounded.
const maxP4DiagPageBytes = 512 << 10
