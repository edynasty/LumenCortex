package lsp

import (
	"context"
	"crypto/sha256"
	"time"
)

// maxPublicationLog bounds the retained publishDiagnostics notifications per document URI.
const maxPublicationLog = 32

// Publication is one captured textDocument/publishDiagnostics notification. Versionless
// notifications are recorded but can never bind a document version: HasVersion stays false.
type Publication struct {
	Version    int
	HasVersion bool
	Items      []Diagnostic
	At         time.Time
	// Sequence is the per-client monotonic capture order of this notification: two publications
	// of the same URI with the same item count still differ in sequence, so a cursor snapshot
	// binding detects content drift that a bare count would miss.
	Sequence uint64
	// TotalCount is the diagnostic count of the notification BEFORE the capture cap truncated it:
	// omission is exact evidence from the server, never an inference from a full buffer.
	TotalCount int
}

// LatestPublication returns the most recent captured publication of uri, or false when the server
// never published one. It never waits, never infers and never synthesizes an empty result.
func (c *Client) LatestPublication(uri string) (Publication, bool) {
	c.pubMu.Lock()
	defer c.pubMu.Unlock()
	log := c.publications[uri]
	if len(log) == 0 {
		return Publication{}, false
	}
	return log[len(log)-1], true
}

// PublicationAtLeast returns the latest captured publication of uri whose version is at least
// version, so a host can bind a publication to the exact document version it synchronized.
func (c *Client) PublicationForVersion(uri string, version int) (Publication, bool) {
	c.pubMu.Lock()
	defer c.pubMu.Unlock()
	log := c.publications[uri]
	for i := len(log) - 1; i >= 0; i-- {
		if log[i].HasVersion && log[i].Version == version {
			return log[i], true
		}
	}
	return Publication{}, false
}

// SyncDocumentBytes synchronizes caller-controlled document bytes with the server: the exact bytes
// the host authorized and read are what the server sees, with no second filesystem read here.
// didOpen/didChange serialize per document through the document lock across state, notify and
// version update; a failed notification never advances the confirmed version.
func (c *Client) SyncDocumentBytes(path string, raw []byte) (uri string, version int, err error) {
	abs, err := c.resolvePath(path)
	if err != nil {
		return "", 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), DefaultRequestTimeout)
	defer cancel()
	return c.syncResolvedDocument(ctx, abs, raw)
}

// Both host sync and tool calls advance the same confirmed document state.
func (c *Client) syncResolvedDocument(ctx context.Context, abs string, raw []byte) (uri string, version int, err error) {
	if len(raw) > MaxDocumentBytes {
		return "", 0, ErrDocumentTooLarge
	}
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	// Hash before taking the shared gate so other documents can sync in parallel.
	next := documentState{size: len(raw), digest: sha256.Sum256(raw)}
	uri = fileURI(abs)

	select {
	case c.docGate <- struct{}{}:
		defer func() { <-c.docGate }()
	case <-ctx.Done():
		return "", 0, ctx.Err()
	case <-c.done:
		return "", 0, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	state, opened := c.documents[abs]
	if opened && state.size == next.size && state.digest == next.digest {
		return uri, state.version, nil
	}
	next.version = state.version + 1
	content := string(raw)
	if !opened {
		err = c.notify(ctx, "textDocument/didOpen", map[string]any{
			"textDocument": map[string]any{
				"uri":        uri,
				"languageId": c.languageID(abs),
				"version":    next.version,
				"text":       content,
			},
		}, false)
	} else {
		err = c.notify(ctx, "textDocument/didChange", map[string]any{
			"textDocument":   map[string]any{"uri": uri, "version": next.version},
			"contentChanges": []map[string]any{{"text": content}},
		}, false)
	}
	if err != nil {
		return "", 0, err
	}
	c.documents[abs] = next
	return uri, next.version, nil
}

// DocumentVersion reports the last synchronized version of abs as the client knows it, for tests
// and version invalidation checks.
func (c *Client) DocumentVersion(path string) (int, bool) {
	abs, err := c.resolvePath(path)
	if err != nil {
		return 0, false
	}
	c.docGate <- struct{}{}
	defer func() { <-c.docGate }()
	state, ok := c.documents[abs]
	return state.version, ok
}

// FileURIFor exposes the workspace file URI canonicalization for the host layer: host code never
// recomputes URI forms itself.
func FileURIFor(path string) string { return fileURI(path) }

// evictPublicationsLocked enforces the instance-wide publication bounds: at most maxPublicationURIs
// distinct documents and maxPublicationBytes total retained evidence, evicting the oldest entries
// by sequence first. The diagnostics mirror entry of a fully evicted URI is dropped with it so no
// stale diagnostic survives its evidence. A newer publication is never superseded by a late older
// one: eviction always removes the lowest sequence. Caller holds pubMu; diagMu is taken inside in
// fixed order pubMu -> diagMu.
func (c *Client) evictPublicationsLocked() {
	if len(c.publications) == 0 {
		return
	}
	total := 0
	oldest := map[string]uint64{}
	for uri, log := range c.publications {
		for _, p := range log {
			cst := publicationCost(uri, p)
			total += cst
			if s, ok := oldest[uri]; !ok || p.Sequence < s {
				oldest[uri] = p.Sequence
			}
		}
	}
	evictURI := func(uri string) {
		for _, p := range c.publications[uri] {
			total -= publicationCost(uri, p)
		}
		delete(c.publications, uri)
		delete(oldest, uri)
		c.diagMu.Lock()
		delete(c.diagnostics, uri)
		c.diagMu.Unlock()
	}
	// Entry bound: evict the URI whose oldest sequence is smallest.
	for len(c.publications) > maxPublicationURIs {
		victim, victimSeq := "", uint64(0)
		first := true
		for uri, s := range oldest {
			if first || s < victimSeq {
				victim, victimSeq, first = uri, s, false
			}
		}
		if victim == "" {
			break
		}
		evictURI(victim)
	}
	// Byte bound: evict whole-URI logs oldest-first until the budget fits. Evicted evidence is
	// not-published, never clean — including a single publication that alone exceeds the budget.
	for total > maxPublicationBytes { // evicted evidence is not-published, never clean
		victim, victimSeq := "", uint64(0)
		first := true
		for uri, s := range oldest {
			if first || s < victimSeq {
				victim, victimSeq, first = uri, s, false
			}
		}
		if victim == "" {
			break
		}
		evictURI(victim)
	}
}
