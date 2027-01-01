package evaluator

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/repository"
)

// A certificate is made only from episodes closed by these evaluators. A
// failed acceptance check is a valid negative bit, not an execution error.
type CandidateVerification struct {
	Root, SubjectOID, BaseOID, SessionID string
	Store                                Store
	Unchanged                            ConfigUnchanged
}

func PinCheck(s Spec) dispatch.PinnedCheck {
	return dispatch.PinnedCheck{ID: s.ID, ApprovalEpoch: s.ApprovalEpoch, SpecDigest: SpecDigest(s), ReadOnlyDeps: s.ReadOnlyDeps}
}
func verifySubject(ctx context.Context, dir, oid string) error {
	b, err := repository.CaptureDispatchBaseline(ctx, dir)
	if err != nil {
		return err
	}
	if err = b.Clean(ctx, oid); err != nil {
		return err
	}
	refs, err := repository.DispatchGit(ctx, dir, "for-each-ref").Output()
	if err != nil || len(refs) > 0 {
		return ErrSpecUnapproved
	}
	if _, err = os.Lstat(filepath.Join(dir, ".git", "objects", "info", "alternates")); !os.IsNotExist(err) {
		return ErrSpecUnapproved
	}
	return nil
}
func candidateVerdict(v Verdict, s Spec, episode string, inRun bool) bool {
	r := v.Result
	return !v.Reused && inRun && r.Seq > 0 && episode != "" && r.EpisodeID == episode && r.EpisodeStatus == EpisodeClosed && v.Episode == EpisodeClosed && r.Provenance == ProvenanceRuntime && r.Check == s.ID && r.ApprovalEpoch == s.ApprovalEpoch && r.SpecDigest == SpecDigest(s) && (r.Status == StatusPassed || r.Status == StatusFailed) && v.Passed == (r.Status == StatusPassed)
}

type checkProof struct {
	ID, SpecDigest, EpisodeID, Fingerprint, Policy string
	Seq                                            int64
	Passed                                         bool
}

func (c CandidateVerification) withSubject(ctx context.Context, spec Spec, id string, run func(*Evaluator) error) (string, error) {
	tmp, err := os.MkdirTemp("", "lcx-verify-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	base, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		return "", err
	}
	dir, scratch := filepath.Join(base, "subject"), filepath.Join(base, "scratch")
	if err = os.Mkdir(scratch, 0700); err != nil {
		return "", err
	}
	if err = repository.PrivateSubject(ctx, c.Root, dir, c.SubjectOID); err != nil {
		return "", err
	}
	if err = verifySubject(ctx, dir, c.SubjectOID); err != nil {
		return "", err
	}
	tree, err := repository.DispatchGit(ctx, dir, "rev-parse", "HEAD^{tree}").Output()
	if err != nil {
		return "", err
	}
	for _, d := range spec.ReadOnlyDeps {
		if !dispatch.InScope(d.Mount, []string{"."}) || d.Mount == "." {
			return "", ErrSpecUnapproved
		}
		dst := filepath.Join(dir, d.Mount)
		if _, err := os.Lstat(dst); !os.IsNotExist(err) {
			return "", ErrSpecUnapproved
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return "", err
		}
		seen, err := dependency(ctx, c.Root, d.Mount, dst)
		if err != nil || seen != d {
			return "", ErrSpecUnapproved
		}
	}
	sandbox, err := candidateSandbox(runtime.GOOS, dir, scratch, c.SubjectOID)
	if err != nil {
		return "", err
	}
	if err = sandbox.probe(ctx); err != nil {
		return "", err
	}
	ev := Evaluator{Store: c.Store, SessionID: c.SessionID, Workspace: dir, WorktreeID: "candidate:" + id, sandbox: sandbox}
	if err := run(&ev); err != nil {
		return "", err
	}
	for _, d := range spec.ReadOnlyDeps {
		if err := os.RemoveAll(filepath.Join(dir, d.Mount)); err != nil {
			return "", err
		}
	}
	if err := verifySubject(ctx, dir, c.SubjectOID); err != nil {
		return "", err
	}
	return strings.TrimSpace(string(tree)), nil
}

func (c CandidateVerification) check(ctx context.Context, spec Spec, id string) (checkProof, string, error) {
	var proof checkProof
	tree, err := c.withSubject(ctx, spec, id, func(ev *Evaluator) error {
		verdicts, err := ev.Decide(ctx, []Spec{spec}, id, c.Unchanged)
		if err != nil {
			return err
		}
		if len(verdicts) != 1 {
			return ErrSpecUnapproved
		}
		v := verdicts[0]
		r := v.Result
		if !candidateVerdict(v, spec, ev.sandbox.episode, ev.InRun(r.Seq)) {
			return ErrSpecUnapproved
		}
		proof = checkProof{spec.ID, r.SpecDigest, r.EpisodeID, OpaqueFingerprint(r.Fingerprint), sandboxPolicy, r.Seq, v.Passed}
		return nil
	})
	return proof, tree, err
}

// DetermineBaseline never produces a certificate. Only a completed, approved
// negative verdict proves that H0 was not already green. A timeout, changed
// input, unavailable sandbox or interrupted execution is inconclusive.
func (c CandidateVerification) DetermineBaseline(ctx context.Context, specs []Spec) string {
	if len(specs) == 0 || c.SubjectOID != c.BaseOID || c.Unchanged == nil {
		return dispatch.BaselineUnknown
	}
	status := dispatch.BaselineGreen
	for _, spec := range specs {
		if !Approved(spec) {
			return dispatch.BaselineUnknown
		}
		_, err := c.withSubject(ctx, spec, "baseline", func(ev *Evaluator) error {
			if ev.changedInput(spec) != "" {
				return ErrSpecUnapproved
			}
			verdict, _, exit, err := ev.executeCheck(ctx, spec)
			if err != nil {
				return err
			}
			if ev.changedInput(spec) != "" || (exit != nil && *exit < 0) {
				return ErrSpecUnapproved
			}
			switch verdict {
			case StatusPassed:
			case StatusFailed:
				status = dispatch.BaselineNotGreen
			default:
				return ErrSpecUnapproved
			}
			return nil
		})
		if err != nil {
			return dispatch.BaselineUnknown
		}
		if status == dispatch.BaselineNotGreen {
			break
		}
	}
	if same, err := c.Unchanged(ctx); err != nil || !same {
		return dispatch.BaselineUnknown
	}
	return status
}

func (c CandidateVerification) VerifyCandidate(ctx context.Context, specs []Spec) (*dispatch.VerificationCertificate, error) {
	if len(specs) == 0 || len(specs) > 32 || !dispatch.ValidOID(c.SubjectOID) || !dispatch.ValidOID(c.BaseOID) {
		return nil, ErrSpecUnapproved
	}
	specs = slices.Clone(specs)
	slices.SortFunc(specs, func(a, b Spec) int { return strings.Compare(a.ID, b.ID) })
	var raw [16]byte
	rand.Read(raw[:])
	cert := &dispatch.VerificationCertificate{BaseOID: c.BaseOID, SubjectOID: c.SubjectOID, VerificationID: hex.EncodeToString(raw[:]), ApprovalEpoch: specs[0].ApprovalEpoch}
	proofs := make([]checkProof, len(specs))
	pins := make([]dispatch.PinnedCheck, len(specs))
	for i, s := range specs {
		if !Approved(s) || s.ApprovalEpoch != cert.ApprovalEpoch || i > 0 && specs[i-1].ID == s.ID {
			return nil, ErrSpecUnapproved
		}
		p, tree, err := c.check(ctx, s, cert.VerificationID)
		if err != nil {
			return nil, err
		}
		if i > 0 && cert.TreeOID != tree {
			return nil, ErrSpecUnapproved
		}
		cert.TreeOID = tree
		proofs[i] = p
		pins[i] = PinCheck(s)
		if p.Passed {
			cert.PassedBitmap |= 1 << i
		}
	}
	cert.CheckSetDigest = dispatch.CheckSetDigest(pins)
	cert.EvidenceDigest = digest(proofs)
	return cert, nil
}

var ErrGuardFailed = errors.New("candidate guard failed")

func (c CandidateVerification) VerifyGuards(ctx context.Context, specs []Spec) error {
	cert, err := c.VerifyCandidate(ctx, specs)
	if err != nil {
		return err
	}
	if !cert.AllPassed(len(specs)) {
		return ErrGuardFailed
	}
	return nil
}
