package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/commandeffect"
	"github.com/edynasty/LumenCortex/internal/notebook"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

// The agent's working notebook (ADR-0020). A notebook is a Markdown document the agent maintains for
// itself - Plan, Checklist, Findings, Experiments, Decisions, Failures, Verification, Handoff - and
// the host may read and edit. It is external working memory, not Task State: no runtime decision
// depends on it, and the context carries only a short index of it.
type (
	// NotebookInfo is one notebook without its body.
	NotebookInfo = session.NotebookInfo
	// NotebookDoc is one notebook with its Markdown body.
	NotebookDoc = session.NotebookDoc
	// NotebookRevision is one kept version of a notebook; Body is empty in a list.
	NotebookRevision = session.NotebookRevision
	// NotebookConflict is a lost compare-and-set: the notebook is at CurrentVersion and nothing was
	// written. errors.Is(err, ErrNotebookConflict) reports the conflict.
	NotebookConflict = session.NotebookConflict
)

var (
	// ErrNotebookConflict reports that a notebook write expected a version the notebook no longer has.
	ErrNotebookConflict = session.ErrNotebookVersionConflict
	// ErrNotebookNotFound reports that the session holds no notebook with that id or title.
	ErrNotebookNotFound = session.ErrNotebookNotFound
	// ErrNotebookWithdrawn reports that the session is withdrawn as a source (a revocation or a
	// privacy deletion fences it), so its notebooks are neither exported nor saved by the host.
	ErrNotebookWithdrawn = session.ErrNotebookWithdrawn
	// ErrNotebookKind reports a working-notebook call that names an execution notebook. The two kinds
	// are separate APIs: a working notebook is the agent's Markdown notes, an execution notebook is the
	// notebook runtime's cells, outputs and history, and a call of one never reaches the other.
	ErrNotebookKind = errors.New("the notebook is an execution notebook, not a working notebook")
)

// Notebook limits, as the store enforces them (ADR-0020).
const (
	MaxNotebookBytes       = session.MaxNotebookBytes
	MaxNotebookTitleChars  = session.MaxNotebookTitleChars
	MaxNotebooksPerSession = session.MaxNotebooksPerSession
	MaxNotebookRevisions   = session.MaxNotebookRevisions
)

// Notebooks lists the working notebooks of a session, newest first, without their bodies. Like every
// host read below, a session withdrawn as a source (Store.SessionWithdrawn, the predicate ReadThread
// and the other read exits use; plan T3-S3) returns the same entries marked Withdrawn, with identity,
// version, size and author and no title, section heading or body: those are the session's content.
func (e *Engine) Notebooks(ctx context.Context, sessionID string) ([]NotebookInfo, error) {
	if _, err := e.store.Get(ctx, sessionID); err != nil {
		return nil, err
	}
	infos, err := e.store.ListNotebooks(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	working := infos[:0]
	for _, info := range infos {
		// An execution notebook belongs to the notebook runtime's API: it is not one of the agent's
		// working notebooks and never appears in a working-notebook read.
		if !isExecutionNotebookTitle(info.Title) {
			working = append(working, info)
		}
	}
	infos = working
	withdrawn, err := e.store.SessionWithdrawn(ctx, sessionID)
	if err != nil || !withdrawn {
		return infos, err
	}
	for i := range infos {
		infos[i] = withdrawnNotebook(infos[i])
	}
	return infos, nil
}

// Notebook returns one working notebook of a session by id or title, with its body. An execution
// notebook is refused with ErrNotebookKind: it is the notebook runtime's, not a working notebook.
func (e *Engine) Notebook(ctx context.Context, sessionID, id string) (NotebookDoc, error) {
	doc, err := e.store.GetNotebook(ctx, sessionID, id)
	if err != nil {
		return NotebookDoc{}, err
	}
	if isExecutionNotebookTitle(doc.Title) {
		return NotebookDoc{}, ErrNotebookKind
	}
	withdrawn, err := e.store.SessionWithdrawn(ctx, sessionID)
	if err != nil {
		return NotebookDoc{}, err
	}
	if withdrawn {
		return NotebookDoc{NotebookInfo: withdrawnNotebook(doc.NotebookInfo)}, nil
	}
	return doc, nil
}

// checkWorkingNotebook refuses a call that names an execution notebook. A notebook that does not exist
// is left to the operation the caller asked for, which reports it as it always has.
func (e *Engine) checkWorkingNotebook(ctx context.Context, sessionID, id string) error {
	if isExecutionNotebookTitle(strings.TrimSpace(id)) {
		return ErrNotebookKind
	}
	doc, err := e.store.GetNotebook(ctx, sessionID, id)
	if err != nil {
		return nil
	}
	if isExecutionNotebookTitle(doc.Title) {
		return ErrNotebookKind
	}
	return nil
}

// withdrawnNotebook is info as a host read of a withdrawn session returns it.
func withdrawnNotebook(info NotebookInfo) NotebookInfo {
	return NotebookInfo{ID: info.ID, SessionID: info.SessionID, Version: info.Version, Bytes: info.Bytes,
		UpdatedAt: info.UpdatedAt, UpdatedBy: info.UpdatedBy, Sections: []string{}, Withdrawn: true}
}

// CreateNotebook creates a working notebook of the session with body as version 1, attributed to the
// host. The title prefix that marks an execution notebook is reserved: a working notebook is created
// through this API, an execution notebook through CreateExecutionNotebook, and a title can never move
// one into the other kind. A session withdrawn as a source is refused with ErrNotebookWithdrawn inside
// the store write transaction, writing nothing.
func (e *Engine) CreateNotebook(ctx context.Context, sessionID, title, body string) (NotebookDoc, error) {
	if isExecutionNotebookTitle(strings.TrimSpace(title)) {
		return NotebookDoc{}, fmt.Errorf("%w: a title beginning with %q belongs to the notebook runtime; use CreateExecutionNotebook",
			ErrNotebookKind, executionNotebookTitlePrefix)
	}
	doc, err := e.store.CreateNotebook(ctx, sessionID, title, body, "host")
	if err != nil {
		return NotebookDoc{}, err
	}
	e.notebookUpdated(ctx, sessionID, doc)
	return doc, nil
}

// SaveNotebook replaces the body of one notebook of the session, attributed to the host. The write
// applies only to expectedVersion; a notebook at another version is refused with a *NotebookConflict
// (errors.Is(err, ErrNotebookConflict)) that carries the current version, and nothing is written. A
// session withdrawn as a source is refused with ErrNotebookWithdrawn: its reads show the version but
// not the body, so the write would replace content the host never saw. The store reads the fence in
// the write transaction, so a revocation committed after the host's read still refuses the write.
func (e *Engine) SaveNotebook(ctx context.Context, sessionID, id, body string, expectedVersion int64) (NotebookDoc, error) {
	if err := e.checkWorkingNotebook(ctx, sessionID, id); err != nil {
		return NotebookDoc{}, err
	}
	doc, err := e.store.UpdateNotebook(ctx, sessionID, id, "host", "replace", expectedVersion,
		func(string) (string, error) { return body, nil })
	if err != nil {
		return NotebookDoc{}, err
	}
	e.notebookUpdated(ctx, sessionID, doc)
	return doc, nil
}

// NotebookRevisions lists the kept versions of one working notebook, newest first, without their
// bodies.
func (e *Engine) NotebookRevisions(ctx context.Context, sessionID, id string) ([]NotebookRevision, error) {
	if err := e.checkWorkingNotebook(ctx, sessionID, id); err != nil {
		return nil, err
	}
	revisions, err := e.store.NotebookRevisions(ctx, sessionID, id)
	if err != nil {
		return nil, err
	}
	withdrawn, err := e.store.SessionWithdrawn(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	for i := range revisions {
		revisions[i].Withdrawn = withdrawn
	}
	return revisions, nil
}

// NotebookRevision returns one kept version of a working notebook, with its body.
func (e *Engine) NotebookRevision(ctx context.Context, sessionID, id string, version int64) (NotebookRevision, error) {
	if err := e.checkWorkingNotebook(ctx, sessionID, id); err != nil {
		return NotebookRevision{}, err
	}
	revision, err := e.store.NotebookRevision(ctx, sessionID, id, version)
	if err != nil {
		return NotebookRevision{}, err
	}
	withdrawn, err := e.store.SessionWithdrawn(ctx, sessionID)
	if err != nil {
		return NotebookRevision{}, err
	}
	if withdrawn {
		revision.Body, revision.Withdrawn = "", true
	}
	return revision, nil
}

// DeleteNotebook deletes one working notebook of the session and every kept revision of it. An
// execution notebook is refused with ErrNotebookKind: DeleteExecutionNotebook is its delete.
func (e *Engine) DeleteNotebook(ctx context.Context, sessionID, id string) error {
	if err := e.checkWorkingNotebook(ctx, sessionID, id); err != nil {
		return err
	}
	return e.deleteNotebook(ctx, sessionID, id)
}

// deleteNotebook deletes one notebook of the session and every kept revision of it, whichever kind it
// is: the kind check is the caller's, so the notebook runtime can delete its own notebook here.
func (e *Engine) deleteNotebook(ctx context.Context, sessionID, id string) error {
	deleted, err := e.store.DeleteNotebook(ctx, sessionID, id)
	if err != nil {
		return err
	}
	commandeffect.Mark(ctx)
	e.events.publish("notebook.deleted", sessionID, map[string]any{
		"notebookId": deleted.ID, "version": deleted.Version, "bytes": deleted.Bytes,
	})
	_ = e.store.Journal(context.WithoutCancel(ctx), "notebook.deleted", map[string]any{
		"sessionId": sessionID, "id": deleted.ID, "version": deleted.Version, "bytes": deleted.Bytes,
	})
	return nil
}

// ExportNotebook returns one notebook as a Markdown file and the file name a host should save it as.
// The name is derived from the title and bounded; the body is returned unchanged apart from a final
// newline. A notebook of a session withdrawn as a source is refused with ErrNotebookWithdrawn.
func (e *Engine) ExportNotebook(ctx context.Context, sessionID, id string) (markdown, filename string, err error) {
	doc, err := e.store.GetNotebook(ctx, sessionID, id)
	if err != nil {
		return "", "", err
	}
	if isExecutionNotebookTitle(doc.Title) {
		return "", "", ErrNotebookKind
	}
	withdrawn, err := e.store.SessionWithdrawn(ctx, sessionID)
	if err != nil {
		return "", "", err
	}
	if withdrawn {
		return "", "", ErrNotebookWithdrawn
	}
	body := doc.Body
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return body, notebookFilename(doc.Title), nil
}

// notebookUpdated publishes and journals one notebook write. Neither carries the body: the event is
// what a host refreshes on, the journal row is the content-free durable trace.
func (e *Engine) notebookUpdated(ctx context.Context, sessionID string, doc NotebookDoc) {
	commandeffect.Mark(ctx)
	e.events.publish("notebook.updated", sessionID, map[string]any{
		"notebookId": doc.ID, "version": doc.Version, "bytes": doc.Bytes,
	})
	_ = e.store.Journal(context.WithoutCancel(ctx), "notebook.updated", map[string]any{
		"sessionId": sessionID, "id": doc.ID, "version": doc.Version, "bytes": doc.Bytes,
	})
}

// notebookFilename derives an export file name from a notebook title: letters, digits, ".", "-" and
// "_" are kept, a space becomes "-", everything else is dropped; at most 40 characters.
func notebookFilename(title string) string {
	var b strings.Builder
	for _, r := range title {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
		if b.Len() >= 40 {
			break
		}
	}
	name := strings.Trim(b.String(), "-._")
	if name == "" {
		name = "notebook"
	}
	return name + ".md"
}

// notebookAccess is the notebook back end of one run: its session and its run id (the author of a
// write). A run reads its own notebooks and those of its direct children, and writes only its own.
type notebookAccess struct {
	engine    *Engine
	sessionID string
	runID     string
}

// newNotebookAccess binds the notebook tools of a run.
func newNotebookAccess(e *Engine, sessionID, runID string) notebookAccess {
	return notebookAccess{engine: e, sessionID: sessionID, runID: runID}
}

// target resolves the session a read names. Only the run's own session and its direct children are
// reachable; anything else is refused with a reason the model can act on. withdrawn reports a child
// withdrawn as a source (Store.SessionWithdrawn, the predicate read_thread uses): a read of it returns
// withdrawnRead and nothing of the child. The run's own session is never withdrawn to itself: a
// fenced reader that was projected continues with its own notebooks.
func (a notebookAccess) target(ctx context.Context, sessionID string) (target string, withdrawn bool, err error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || sessionID == a.sessionID {
		return a.sessionID, false, nil
	}
	child, err := a.engine.store.IsDirectChild(ctx, a.sessionID, sessionID)
	if err != nil {
		return "", false, err
	}
	if !child {
		return "", false, &toolset.NotebookProblem{Reason: fmt.Sprintf(
			"session %q is not your own session or a direct child subagent of it; a run reads only its own notebooks and those of its children", sessionID)}
	}
	withdrawn, err = a.engine.store.SessionWithdrawn(ctx, sessionID)
	if err != nil {
		return "", false, err
	}
	return sessionID, withdrawn, nil
}

// withdrawnRead is the notebook_list and notebook_read result of a child withdrawn as a source: the
// session it names and the mark, as a withdrawn read_thread or subagent node carries them. It cites
// nothing, so the tool row stores no edge to the child (internal/agent resultSessions).
func withdrawnRead(target string) map[string]any {
	return map[string]any{"session": target, "withdrawn": true}
}

// List implements toolset.NotebookStore. A child's list is a read of its content (titles and
// headings): its tool row derives from the child, as a read_thread row does.
func (a notebookAccess) List(ctx context.Context, sessionID string) (any, error) {
	target, withdrawn, err := a.target(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if withdrawn {
		return withdrawnRead(target), nil
	}
	infos, err := a.engine.store.ListNotebooks(ctx, target)
	if err != nil {
		return nil, err
	}
	entries := make([]notebookListEntry, 0, len(infos))
	for _, info := range infos {
		// An execution notebook is the notebook runtime's: its cells run code and its outputs are
		// evidence of what ran. The agent's tools neither see nor write it, so a model that can read a
		// list cannot be talked into rewriting the evidence a user is about to trust.
		if isExecutionNotebookTitle(info.Title) {
			continue
		}
		entries = append(entries, notebookListEntry{
			Title: info.Title, ID: info.ID, Version: info.Version, Bytes: info.Bytes,
			UpdatedAt: info.UpdatedAt.UTC().Format(time.RFC3339), UpdatedBy: info.UpdatedBy,
			Sections: info.Sections,
		})
	}
	return map[string]any{"session": target, "notebooks": entries}, nil
}

// notebookListEntry is one line of notebook_list. Sections are the "## " headings, so the model can
// ask for exactly one of them instead of the whole body.
type notebookListEntry struct {
	Title     string   `json:"title"`
	ID        string   `json:"id"`
	Version   int64    `json:"version"`
	Bytes     int      `json:"bytes"`
	UpdatedAt string   `json:"updatedAt"`
	UpdatedBy string   `json:"updatedBy"`
	Sections  []string `json:"sections"`
}

// Read implements toolset.NotebookStore. The result names the session it read, as List's does: it is
// a copy of that session's content, a privacy deletion finds the copies of a session by its id
// (session.copyFilter), and a child's read derives from the child as List's does.
func (a notebookAccess) Read(ctx context.Context, sessionID, ref, section string) (any, error) {
	target, withdrawn, err := a.target(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if withdrawn {
		return withdrawnRead(target), nil
	}
	doc, err := a.engine.store.GetNotebook(ctx, target, ref)
	if err != nil {
		return nil, notebookProblem(err)
	}
	if isExecutionNotebookTitle(doc.Title) {
		return nil, executionNotebookRefusal(doc.Title)
	}
	out := map[string]any{
		"session": target, "title": doc.Title, "id": doc.ID, "version": doc.Version, "bytes": doc.Bytes,
	}
	if section == "" {
		out["body"] = doc.Body
		return out, nil
	}
	text, ok := notebook.SectionText(doc.Body, section)
	if !ok {
		return nil, &toolset.NotebookProblem{Reason: fmt.Sprintf(
			"notebook %q has no section %q; its sections are: %s", doc.Title, section, strings.Join(doc.Sections, ", "))}
	}
	out["section"] = section
	out["body"] = text
	return out, nil
}

// Update implements toolset.NotebookStore: it writes the run's own notebook only, attributed to
// "agent:<run id>". append and section read the body and write the next version in one transaction,
// so a write without expected_version still applies to exactly the version it extended.
//
// An execution notebook is never written here, whatever the tool policy: its cells are the code a
// user runs and its outputs are the evidence of what ran, so a model that could replace, append to or
// create one could plant code the user then executes and show results that never happened. Reading it
// is refused for the same reason. The notebook runtime's own API is the only writer.
func (a notebookAccess) Update(ctx context.Context, update toolset.NotebookUpdate) (any, error) {
	if isExecutionNotebookTitle(strings.TrimSpace(update.Notebook)) {
		return nil, executionNotebookRefusal(update.Notebook)
	}
	author := "agent:" + a.runID
	var doc session.NotebookDoc
	var err error
	switch update.Op {
	case "create":
		doc, err = a.engine.store.CreateNotebook(ctx, a.sessionID, update.Notebook, update.Content, author)
	case "replace", "append", "section":
		// The kind is read before the write: a write names its notebook by title or id, and a title is
		// only known once the notebook is read.
		if existing, readErr := a.engine.store.GetNotebook(ctx, a.sessionID, update.Notebook); readErr == nil {
			if isExecutionNotebookTitle(existing.Title) {
				return nil, executionNotebookRefusal(existing.Title)
			}
		} else if !errors.Is(readErr, session.ErrNotebookNotFound) {
			return nil, readErr
		}
		switch update.Op {
		case "replace":
			body := update.Content
			doc, err = a.engine.store.UpdateNotebook(ctx, a.sessionID, update.Notebook, author, "replace", update.Expected,
				func(string) (string, error) { return body, nil })
		case "append":
			doc, err = a.engine.store.UpdateNotebook(ctx, a.sessionID, update.Notebook, author, "append", update.Expected,
				func(current string) (string, error) {
					if len(update.Content) > session.MaxNotebookBytes {
						return "", fmt.Errorf("%w: notebook body is %d bytes, more than the %d byte limit",
							session.ErrInvalid, len(update.Content), session.MaxNotebookBytes)
					}
					return notebook.Append(current, update.Content), nil
				})
		default:
			doc, err = a.engine.store.UpdateNotebook(ctx, a.sessionID, update.Notebook, author, "section", update.Expected,
				func(current string) (string, error) {
					if len(update.Content) > session.MaxNotebookBytes {
						return "", fmt.Errorf("%w: notebook body is %d bytes, more than the %d byte limit",
							session.ErrInvalid, len(update.Content), session.MaxNotebookBytes)
					}
					return notebook.UpsertSection(current, update.Section, update.Content), nil
				})
		}
	default:
		return nil, &toolset.NotebookProblem{Reason: "op must be create, replace, append or section"}
	}
	if err != nil {
		return nil, notebookProblem(err)
	}
	a.engine.notebookUpdated(ctx, a.sessionID, doc)
	return map[string]any{
		"title": doc.Title, "id": doc.ID, "version": doc.Version, "bytes": doc.Bytes,
	}, nil
}

// executionNotebookRefusal is what a working-notebook tool says when the notebook it names belongs to
// the notebook runtime: the two kinds are separate, and an execution notebook's cells and outputs are
// not the agent's to read or write.
func executionNotebookRefusal(title string) error {
	return &toolset.NotebookProblem{Reason: fmt.Sprintf(
		"%q is an execution notebook, which these tools never read or write: its cells and outputs are the notebook runtime's evidence of what ran. "+
			"Keep your notes in a working notebook of your own instead", executionNotebookTitle(title))}
}

// notebookProblem turns a store error into what a model can act on: a version conflict with the
// current version, an unknown notebook, or a refused write. Anything else (a storage failure) is
// returned as it is.
func notebookProblem(err error) error {
	var conflict *session.NotebookConflict
	if errors.As(err, &conflict) {
		return &toolset.NotebookConflict{CurrentVersion: conflict.CurrentVersion}
	}
	if errors.Is(err, session.ErrNotebookNotFound) {
		return &toolset.NotebookProblem{Reason: "no notebook of that title or id in this session; call notebook_list for the titles"}
	}
	if errors.Is(err, session.ErrInvalid) {
		return &toolset.NotebookProblem{Reason: strings.TrimPrefix(err.Error(), session.ErrInvalid.Error()+": ")}
	}
	return err
}

// The run-start index of the working notebooks (ADR-0020). It is one user row appended by the Start
// transaction: titles, versions, update times and section headings, never a body, bounded so that it
// stays a pointer to the work and not a copy of it.
const (
	maxNotebookIndexEntries = 8
	maxNotebookIndexBytes   = 600
	notebookIndexPrefix     = "[runtime] Working notebooks of this session (external working memory, not Task State): "
	notebookIndexTail       = ". Read a notebook's Handoff section with notebook_read before continuing its work; bodies are not repeated here."
)

// notebookIndexRow is the row a run appends when its session has working notebooks. ok is false when
// the session has none: such a run gets no row. An execution notebook is never indexed: it is not the
// agent's working memory, and the run that sees a title in this row must be able to read it with
// notebook_read.
func notebookIndexRow(all []session.NotebookInfo, automatic bool) (protocol.Message, bool) {
	infos := make([]session.NotebookInfo, 0, len(all))
	for _, info := range all {
		if !isExecutionNotebookTitle(info.Title) {
			infos = append(infos, info)
		}
	}
	if len(infos) == 0 {
		return protocol.Message{}, false
	}
	entries := make([]string, 0, min(len(infos), maxNotebookIndexEntries))
	for i, info := range infos {
		if i == maxNotebookIndexEntries {
			break
		}
		sections := strings.Join(info.Sections, ", ")
		if sections == "" {
			sections = "none"
		}
		entries = append(entries, fmt.Sprintf("%s (v%d, updated %s, sections: %s)",
			info.Title, info.Version, info.UpdatedAt.UTC().Format(time.RFC3339), sections))
	}
	tail := notebookIndexTail
	if automatic {
		tail = `. Describe the notebook extension with use_extension, then call notebook_read for the Handoff section before continuing work.`
	}
	// The largest prefix of the entries that fits, with a count of those left out: the row is a
	// pointer, so a title it cannot name is one notebook_list call away.
	for n := len(entries); n >= 1; n-- {
		line := notebookIndexPrefix + strings.Join(entries[:n], "; ")
		if remaining := len(infos) - n; remaining > 0 {
			line += fmt.Sprintf("; and %d more (notebook_list)", remaining)
		}
		line += tail
		if len(line) <= maxNotebookIndexBytes {
			return protocol.Message{Role: "user", Origin: protocol.OriginNotebook, Content: line}, true
		}
	}
	line := truncateUTF8(notebookIndexPrefix+entries[0], maxNotebookIndexBytes-len(tail)) + tail
	return protocol.Message{Role: "user", Origin: protocol.OriginNotebook, Content: line}, true
}

// truncateUTF8 cuts s to at most n bytes without splitting a rune.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
