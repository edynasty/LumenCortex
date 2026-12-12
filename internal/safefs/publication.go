package safefs

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Publication describes exactly one document attempt. Visibility, durability and a
// later metadata decision are separate facts. Host digests are not authority tokens.
type SaveOutcome uint8

const (
	OutcomeUnclassified SaveOutcome = iota // never evidence of no effect
	DefinitelyUnpublished
	DurablyPublished
	VisibleDurabilityUnknown
	PrecommitOutcomeUnknown
	PostcommitFinalizeUnknown
	Superseded
	FileSyncedAndRenamed // plain Windows config only; not a directory durability receipt
)

var ErrSaveUnpublished = errors.New("document save definitely did not publish")

type Publication struct {
	Document, Expected, Target, Transaction string
	Outcome                                 SaveOutcome
	Stage                                   string
	// NoEffect is true only for the original invocation before any attempt
	// to replace its target. An observed preimage does not set this bit.
	NoEffect bool
}

type PublicationError struct {
	Evidence Publication
	Cause    error
}

func (e *PublicationError) Error() string {
	return fmt.Sprintf("document publication (%s): %v", e.Evidence.Stage, e.Cause)
}

// A sidecar write may itself be provably unpublished even when the outer
// configuration was already visible. Never leak the inner operation's
// ErrSaveUnpublished through errors.Is or its PublicationEvidence through As.
type publicationCause struct{ err error }

func (e publicationCause) Error() string { return e.err.Error() }
func (e publicationCause) Is(target error) bool {
	return target != ErrSaveUnpublished && errors.Is(e.err, target)
}
func (e publicationCause) As(target any) bool {
	if _, ok := target.(**PublicationError); ok {
		return false
	}
	return errors.As(e.err, target)
}
func (e *PublicationError) Unwrap() error {
	if e.Cause == nil {
		return nil
	}
	return publicationCause{e.Cause}
}
func WithPublicationDiagnostic(err, diagnostic error) error {
	if diagnostic == nil {
		return err
	}
	if err == nil {
		return publicationCause{diagnostic}
	}
	var p *PublicationError
	if errors.As(err, &p) {
		return &PublicationError{p.Evidence, errors.Join(p.Cause, publicationCause{diagnostic})}
	}
	return errors.Join(err, publicationCause{diagnostic})
}
func (e *PublicationError) Is(target error) bool {
	return target == ErrSaveUnpublished && e.Evidence.NoEffect &&
		(e.Evidence.Outcome == DefinitelyUnpublished || e.Evidence.Outcome == Superseded)
}

func NewPublication(doc, expected, target string) Publication {
	return Publication{Document: doc, Expected: expected, Target: target}
}
func (p Publication) failed(out SaveOutcome, stage string, noEffect bool, cause error) (Publication, error) {
	p.Outcome, p.Stage, p.NoEffect = out, stage, noEffect
	return p, &PublicationError{p, cause}
}

// Rejected is only for an operation still before its target write.
func (p Publication) Rejected(stage string, cause error) error {
	_, err := p.failed(DefinitelyUnpublished, stage, true, cause)
	return err
}

// Conflict is only for an expected-digest comparison made before the first write.
func (p Publication) Conflict(cause error) error {
	_, err := p.failed(Superseded, "expected-digest", true, cause)
	return err
}
func (p Publication) Replaced(cause error) error {
	_, err := p.failed(Superseded, "subsequent-transaction", false, cause)
	return err
}
func (p Publication) FinalizationFailed(cause error) error {
	if p.Outcome != DurablyPublished {
		_, err := p.failed(PrecommitOutcomeUnknown, "unresolved-publication", false, cause)
		return err
	}
	_, err := p.failed(PostcommitFinalizeUnknown, "authority-finalization", false, cause)
	return err
}

// publishIO is per invocation, never a shared mutable production/test switch.
type publishIO struct {
	rename        func(*os.File, string, string) error
	syncFile      func(*os.File) error
	syncDirectory func(*os.File) error
	// Only the non-enrolled Windows config path uses a write-through move
	// instead of claiming that the directory handle was flushed.
	configMove func(parent *os.File, from, to string, replace bool) error
}

func systemPublicationIO() publishIO {
	return publishIO{rename: renamePublicationTemp, syncFile: (*os.File).Sync, syncDirectory: syncPublicationDirectory}
}

// PublishDocument must be entered under the caller's canonical document lock,
// after validating its expected digest. Target data are never written in place.
// On qualified local Unix filesystems success means file+containing-directory
// fsync completed, not power-loss certification. It is not a Catalog admission gate.
func PublishDocument(p Publication, data []byte) (Publication, error) {
	return publishDocument(p, data, systemPublicationIO())
}

func publishDocument(p Publication, data []byte, h publishIO) (Publication, error) {
	before := func(stage string, err error) (Publication, error) {
		return p.failed(DefinitelyUnpublished, stage, true, err)
	}
	dir, base := filepath.Dir(p.Document), filepath.Base(p.Document)
	if base == "." || base == ".." || base == string(filepath.Separator) {
		return before("target-name", errors.New("invalid document basename"))
	}
	// Sync newly created directory entries up to the existing ancestor. A
	// child file+directory sync alone cannot establish their reachability.
	var err error
	if h.configMove != nil {
		if p.Transaction != "" {
			return before("managed-config", errors.New("transaction requires directory durability"))
		}
		err = os.MkdirAll(dir, 0700)
	} else {
		err = makePublicationParent(dir)
	}
	if err != nil {
		return before("prepare-parent", err)
	}
	parent, err := openPublicationDirectory(dir)
	if err != nil {
		return before("open-parent", err)
	}
	defer parent.Close()
	return publishDocumentAt(parent, base, p, data, h)
}
func publishDocumentAt(parent *os.File, base string, p Publication, data []byte, h publishIO) (result Publication, retErr error) {
	before := func(stage string, err error) (Publication, error) {
		return p.failed(DefinitelyUnpublished, stage, true, err)
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return before("allocate-attempt", err)
	}
	if p.Transaction == "" {
		p.Transaction = hex.EncodeToString(id)
	}
	name := ".lc-save-" + hex.EncodeToString(id) + ".tmp"
	tmp, err := createPublicationTemp(parent, name)
	if err != nil {
		return before("create-temp", err)
	}
	renamed := false
	defer func() {
		if !renamed {
			cleanup := discardPublicationTemp(parent, name)
			if h.configMove != nil && cleanup != nil && !errors.Is(cleanup, os.ErrNotExist) {
				retErr = WithPublicationDiagnostic(retErr, cleanup)
			}
		}
	}()
	n, werr := tmp.Write(data)
	if werr == nil && n != len(data) {
		werr = io.ErrShortWrite
	}
	if werr == nil {
		werr = h.syncFile(tmp)
	}
	cerr := tmp.Close()
	if err = errors.Join(werr, cerr); err != nil {
		return before("write-sync-close-temp", err)
	}
	// A failed remote/interrupted rename may have had an effect. Do not infer
	// non-publication from a syscall error or a read-back of previous bytes.
	if h.configMove != nil {
		if err = h.configMove(parent, name, base, p.Expected != ""); err != nil {
			return p.failed(PrecommitOutcomeUnknown, "write-through-rename", false, err)
		}
		renamed = true
		p.Outcome, p.Stage, p.NoEffect = FileSyncedAndRenamed, "write-through-rename", false
		return p, nil
	}
	if err = h.rename(parent, name, base); err != nil {
		return p.failed(PrecommitOutcomeUnknown, "rename", false, err)
	}
	renamed = true
	if err = h.syncDirectory(parent); err != nil {
		return p.failed(VisibleDurabilityUnknown, "sync-parent-after-rename", false, err)
	}
	p.Outcome, p.Stage, p.NoEffect = DurablyPublished, "synced-parent", false
	return p, nil
}

func makePublicationParent(path string) error {
	info, err := os.Stat(path)
	if err == nil {
		if !info.IsDir() {
			return fmt.Errorf("not a directory: %s", path)
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	up := filepath.Dir(path)
	if up == path {
		return err
	}
	if err = makePublicationParent(up); err != nil {
		return err
	}
	if err = os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	d, err := openPublicationDirectory(up)
	if err != nil {
		return err
	}
	defer d.Close()
	return syncPublicationDirectory(d)
}
