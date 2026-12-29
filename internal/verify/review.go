package verify

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

// Verifier decides semantic verdicts for a run in its own context. The runtime implements it over
// the host's approved checks; a test supplies a fake. It must not call a model unless the host
// explicitly enabled a reviewer, and it never reads hidden reasoning.
type Verifier interface {
	Verify(ctx context.Context, req VerifyRequest) ([]Verdict, error)
}

// VerifyRequest is what a semantic verifier reads: the task's explicit inputs and what already ran,
// never the transcript or the model's reasoning.
type VerifyRequest struct {
	SessionID string
	RunID     string
	Goal      string
	Final     string
	// Attempt is the completion attempt number, starting at 1.
	Attempt int
	Claims  []Claim
	// Execution are the execution-level verdicts the run already decided.
	Execution []Verdict
}

// Reviewer performs the single, opt-in, read-only independent review of a completed run (spec §22).
// It runs in an independent context and is metered like any other model request.
type Reviewer interface {
	Review(ctx context.Context, req ReviewRequest) (ReviewResult, error)
}

// ReviewRequest is the read-only input of one review. It carries the task contract and the
// verification evidence, never the agent's transcript or reasoning.
type ReviewRequest struct {
	SessionID string
	RunID     string
	Goal      string
	Final     string
	Claims    []Claim
	Verdicts  []Verdict
	// Evidence are locators the reviewer may cite, e.g. "check:io@eval:12".
	Evidence []string
	Facts    RunEvidence
	Links    []Link
}

// Review severities.
const (
	SeverityBlocker = "blocker"
	SeverityMajor   = "major"
	SeverityMinor   = "minor"
	SeverityNote    = "note"
)

// ReviewFinding is one issue the reviewer found, with a suggestion another agent can act on.
type ReviewFinding struct {
	Severity   string   `json:"severity"`
	Issue      string   `json:"issue"`
	Suggestion string   `json:"suggestion,omitempty"`
	Evidence   []string `json:"evidence,omitempty"`
}

// ReviewAttemptState reports how far a reviewer attempt progressed before returning.
// The zero value (ReviewAttemptAmbiguous) is fail-closed: an empty RequestID alone never
// proves non-transmission.
type ReviewAttemptState int

const (
	ReviewAttemptAmbiguous ReviewAttemptState = iota
	ReviewAttemptPreSendRefused
	ReviewAttemptSent
	ReviewAttemptAnswered
)

// ReviewResult is the reviewer's verdict and its metering. Usage is included in the run's spend;
// Source is independent by construction.
type ReviewResult struct {
	Passed    bool            `json:"passed"`
	Findings  []ReviewFinding `json:"findings,omitempty"`
	Source    Source          `json:"source"`
	RequestID string          `json:"requestId,omitempty"`
	Model     string          `json:"model,omitempty"`
	Usage     protocol.Usage  `json:"usage"`
	// CostUSD is the review's list-price charge or estimate. CostKnown marks an exact price;
	// otherwise a positive value is estimated and zero remains unknown.
	CostUSD   float64 `json:"costUsd,omitempty"`
	CostKnown bool    `json:"costKnown,omitempty"`
	// CostUnpriced reports a cache category without a configured rate.
	CostUnpriced bool      `json:"-"`
	At           time.Time `json:"at,omitempty"`
	// Internal non-persisted metering handoff for the agent budget gate (never changes persisted review schema).
	AttemptState         ReviewAttemptState `json:"-"`
	ObservedOutputTokens int                `json:"-"`
	ModelPrice           *config.Cost       `json:"-"`
	ModelResolved        bool               `json:"-"`
	// The host determines coverage; it is neither a model field nor part of Task State.
	Scope ReviewScope `json:"-"`
}

// ReviewSegmentBytes is the largest answer a single review segment can cover.
const ReviewSegmentBytes = 16 << 10

// WithRequestScope binds an opinion to the actual proposal. Only a trusted
// single-segment reviewer may omit scope. A long answer needs affirmative
// coverage of every segment, not a pass over an unspecified prefix.
func (r ReviewResult) WithRequestScope(req ReviewRequest) ReviewResult {
	unanswered := r.AttemptState == ReviewAttemptPreSendRefused || r.AttemptState == ReviewAttemptSent
	missingSegments := len(req.Final) > ReviewSegmentBytes && r.Scope.Coverage != CoverageChunked && r.Scope.Coverage != CoveragePartial
	if unanswered || missingSegments || !utf8.ValidString(req.Final) {
		r.Scope = UnreviewedScope(req.Final)
	} else if r.Scope.Coverage == "" && len(r.Scope.Uncovered) == 0 {
		r.Scope.Coverage = CoverageFull
	}
	if req.Facts.Partial || !r.Scope.Complete() {
		r.Scope.Coverage = CoveragePartial
		r.Passed = false
	}
	return r
}

// UnreviewedScope attributes no coverage to a refused or unsuccessful request.
func UnreviewedScope(final string) ReviewScope {
	s := ReviewScope{Coverage: CoveragePartial}
	if len(final) > 0 {
		s.Uncovered = []ByteRange{{To: len(final)}}
	}
	return s
}

func (r ReviewResult) incomplete() bool {
	return r.AttemptState == ReviewAttemptPreSendRefused || r.AttemptState == ReviewAttemptSent ||
		len(r.Scope.Uncovered) != 0 || (r.Scope.Coverage != "" && !r.Scope.Complete())
}

// Blocking reports whether a finding must be fixed before the task can be accepted.
func (f ReviewFinding) Blocking() bool {
	return f.Severity == SeverityBlocker || f.Severity == SeverityMajor
}

// Verdict converts the review to a semantic verdict. A review that did not pass blocks; a review
// that passed satisfies the semantic level only as an independent source, never as an official one.
func (r ReviewResult) Verdict() Verdict {
	source := r.Source
	if source == "" {
		source = SourceIndependent
	}
	status := StatusPassed
	detail := ""
	if !r.Passed || r.incomplete() || len(BlockingFindings(r.Findings)) > 0 {
		status = StatusFailed
		detail = FindingsFeedback(r.Findings, MaxGateFeedbackBytes)
		if detail == "" && r.incomplete() {
			detail = "The independent review did not cover the complete answer and evidence."
		}
	}
	return Verdict{Level: LevelSemantic, Source: source, Check: "independent_review", Status: status, Detail: detail, At: r.At}
}

// BlockingFindings returns the findings a repair must address.
func BlockingFindings(findings []ReviewFinding) []ReviewFinding {
	var out []ReviewFinding
	for _, f := range findings {
		if f.Blocking() {
			out = append(out, f)
		}
	}
	return out
}

// FindingsFeedback renders bounded, actionable feedback from review findings.
func FindingsFeedback(findings []ReviewFinding, limit int) string {
	var b strings.Builder
	for _, f := range findings {
		if !f.Blocking() {
			continue
		}
		fmt.Fprintf(&b, "- [%s] %s", f.Severity, strings.TrimSpace(f.Issue))
		if s := strings.TrimSpace(f.Suggestion); s != "" {
			fmt.Fprintf(&b, " Suggestion: %s", s)
		}
		b.WriteString("\n")
		if b.Len() > limit {
			break
		}
	}
	return truncate(strings.TrimSpace(b.String()), limit)
}

// NormalizeReview validates a reviewer's answer: a passed review may not carry a blocking finding,
// and every severity is one of the four. It bounds the findings to MaxReviewFindings.
func NormalizeReview(r ReviewResult, at time.Time) (ReviewResult, error) {
	// Validate the whole answer before bounding the stored findings. A late
	// blocker must not turn a contradictory answer into a pass.
	for i := range r.Findings {
		f := &r.Findings[i]
		f.Issue = strings.TrimSpace(f.Issue)
		f.Suggestion = strings.TrimSpace(f.Suggestion)
		switch f.Severity {
		case SeverityBlocker, SeverityMajor, SeverityMinor, SeverityNote:
		default:
			return ReviewResult{}, fmt.Errorf("unknown review severity %q", f.Severity)
		}
		if f.Issue == "" {
			return ReviewResult{}, fmt.Errorf("review finding %d has no issue", i+1)
		}
		if r.Passed && f.Blocking() {
			return ReviewResult{}, fmt.Errorf("a passed review cannot carry a %s or %s finding", SeverityBlocker, SeverityMajor)
		}
	}
	if len(r.Findings) > MaxReviewFindings {
		kept := make([]ReviewFinding, 0, MaxReviewFindings)
		for _, blocking := range []bool{true, false} {
			for _, f := range r.Findings {
				if len(kept) == MaxReviewFindings {
					break
				}
				if f.Blocking() == blocking {
					kept = append(kept, f)
				}
			}
		}
		r.Findings = kept
	}
	if r.Source == "" {
		r.Source = SourceIndependent
	}
	if r.Source != SourceIndependent && r.Source != SourceOfficial {
		return ReviewResult{}, fmt.Errorf("a review's source must be independent or official")
	}
	if r.incomplete() {
		r.Passed = false
	}
	if r.At.IsZero() {
		r.At = at
	}
	return r, nil
}

// MaxReviewFindings bounds one review's findings.
const MaxReviewFindings = 16
