package verify

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/diag"
)

const maxGaps = 32

func (r *Report) gap(kind, ref string) {
	if len(r.Gaps) >= maxGaps {
		return
	}
	g := Gap{Kind: kind, Ref: truncate(diag.MaskSecrets(ref), 192)}
	if !slices.Contains(r.Gaps, g) {
		r.Gaps = append(r.Gaps, g)
	}
}

// Preserve a parseable list even under the compact feedback limit. Free-form
// diagnostic tails follow it, so one verbose command cannot bury all gaps.
func (r Report) RepairFeedback() string {
	if len(r.Gaps) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nEvidence gaps: [")
	for i, gap := range r.Gaps {
		data, _ := json.Marshal(gap)
		if i > 0 && b.Len()+len(data) > 800 {
			break
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(data)
	}
	b.WriteString("]\n")
	return b.String()
}

// AssessProposal indexes only observed evidence. A claim cannot introduce its
// own witness by naming a check, or by citing an execution from another run.
func AssessProposal(final string, facts RunEvidence, claims []Claim, execution, semantic []Verdict) Report {
	r := Report{Levels: map[Level]Status{LevelArtifact: StatusUnknown, LevelReporting: StatusPassed}}
	if facts.Partial {
		r.Scope.Coverage = CoveragePartial
		r.gap("incomplete_coverage", "run_evidence")
	}
	for _, g := range facts.Gaps {
		r.gap(g.Kind, g.Ref)
	}
	var checks checkWitnesses
	for _, vs := range [][]Verdict{execution, semantic} {
		for _, v := range vs {
			if v.Status == StatusPassed && v.Source.Trusted() && (v.Level == LevelExecution || v.Level == LevelSemantic) {
				checks.all = append(checks.all, v.Evidence...)
				switch v.CheckKind {
				case "test":
					checks.tests = append(checks.tests, v.Evidence...)
				case "build":
					checks.builds = append(checks.builds, v.Evidence...)
				}
			}
		}
	}
	r.EvidenceIDs = checks.all
	for _, x := range facts.Executions {
		if x.Outcome == "completed" && x.ID != "" {
			r.EvidenceIDs = append(r.EvidenceIDs, x.ID)
		}
	}
	for _, a := range facts.Artifacts {
		if !a.Verified || a.ID == "" || !slices.Contains(r.EvidenceIDs, a.ExecutionID) {
			r.gap("invalid_artifact", a.Path)
			continue
		}
		r.EvidenceIDs = append(r.EvidenceIDs, a.ID)
		r.Levels[LevelArtifact] = StatusPassed
	}
	for _, c := range claims {
		if !c.CountsAsRequired() || (c.Status != ClaimConfirmed && c.Status != ClaimRevalidated) {
			continue
		}
		link := Link{ClaimID: c.ID}
		for _, ref := range c.Evidence {
			if ref != "" && slices.Contains(r.EvidenceIDs, ref) {
				link.Evidence = append(link.Evidence, ref)
			}
		}
		if len(link.Evidence) == 0 {
			r.gap("missing_evidence", c.ID)
		} else {
			r.Links = append(r.Links, link)
		}
	}
	for _, c := range facts.Constraints {
		if len(facts.Artifacts) != 0 && readOnly.MatchString(strings.TrimSpace(c.Text)) {
			r.gap("constraint_unmet", c.ID)
		}
	}
	r.mapStatements(final, facts.Artifacts, checks)
	for _, gap := range r.Gaps {
		switch gap.Kind {
		case "invalid_artifact":
			r.Levels[LevelArtifact] = StatusFailed
		case "incomplete_coverage":
			if r.Levels[LevelReporting] != StatusFailed {
				r.Levels[LevelReporting] = StatusUnknown
			}
		default:
			r.Levels[LevelReporting] = StatusFailed
		}
	}
	return r
}

// Only unequivocal assertions are machine-checkable. Free-form conclusions
// stay with the semantic verifier; prose is never itself positive proof.
var (
	readOnly        = regexp.MustCompile(`(?i)(?:^|[\n.!;。；])\s*(?:read[ -]only\b|do not (?:write|modify|edit|change) (?:any )?files\b|只读(?:[，、。；：: ]|$)|(?:严禁|不要|禁止)(?:修改|写入)(?:任何)?文件)`)
	writeStatement  = regexp.MustCompile(`(?i)^(?:[-*] |\d+\. )?(?:(?:I|we) (?:have )?)?(modified|updated|created|added|edited|wrote|deleted|removed|changed|(?:已|已经)?(?:修改|更新|创建|新增|写入|删除))(?:\s+|[:：]|了|` + "`" + `|$)`)
	fileToken       = regexp.MustCompile("`([^`\\n]+)`" + `|(?:[[:alnum:]_./-]+/)*[[:alnum:]_./-]+\.[[:alpha:]][[:alnum:]_-]*`)
	passedStatement = regexp.MustCompile(`(?i)^(?:[-*] )?(?:(?:all |the )?(tests|checks|build|test suite) (?:have )?passed\b|(?:所有|全部)?(测试|检查|构建)(?:均|全部|已)*通过)`)
)

type checkWitnesses struct{ all, tests, builds []string }

func (r *Report) mapStatements(final string, artifacts []ArtifactFact, checks checkWitnesses) {
	offset := 0
	for line := range strings.SplitSeq(final, "\n") {
		start := offset
		offset += len(line) + 1
		line = strings.TrimSpace(line)
		if len(r.Links) >= MaxClaims*2 {
			r.Scope = ReviewScope{Coverage: CoveragePartial, Uncovered: []ByteRange{{From: start, To: len(final)}}}
			r.gap("incomplete_coverage", "claims")
			return
		}
		if check := passedStatement.FindStringSubmatch(line); check != nil {
			id := fmt.Sprintf("final:%d", start)
			refs := checks.all
			switch strings.ToLower(check[1] + check[2]) {
			case "tests", "test suite", "测试":
				refs = checks.tests
			case "build", "构建":
				refs = checks.builds
			}
			if len(refs) == 0 {
				r.gap("missing_evidence", id)
			} else {
				r.Links = append(r.Links, Link{ClaimID: id, Evidence: refs[:min(len(refs), MaxClaimEvidence)]})
			}
		}
		match := writeStatement.FindStringSubmatchIndex(line)
		if match == nil {
			continue
		}
		verb := strings.ToLower(line[match[2]:match[3]])
		deleted := verb == "deleted" || verb == "removed" || strings.HasSuffix(verb, "删除")
		rest := line[match[3]:]
		for i, loc := range fileToken.FindAllStringSubmatchIndex(rest, MaxClaims+1) {
			if i == MaxClaims || len(r.Links) >= MaxClaims*2 || len(r.Gaps) >= maxGaps {
				r.Scope = ReviewScope{Coverage: CoveragePartial, Uncovered: []ByteRange{{From: start, To: len(final)}}}
				r.gap("incomplete_coverage", "claims")
				return
			}
			path := strings.TrimPrefix(strings.Trim(rest[loc[0]:loc[1]], "`"), "./")
			if !strings.ContainsAny(path, "./") {
				continue
			}
			found := false
			for _, a := range artifacts {
				if a.Verified && a.Path == path && a.Exists != deleted && slices.Contains(r.EvidenceIDs, a.ID) {
					r.Links = append(r.Links, Link{ClaimID: fmt.Sprintf("final:%d", start+match[3]+loc[0]), Evidence: []string{a.ID, a.ExecutionID}})
					found = true
					break
				}
			}
			if !found {
				r.gap("missing_diff", path)
			}
		}
	}
}

// RecordReview attributes a refusal only to constraints actually supplied to
// the reviewer. An opaque string in an untrusted finding is not a new fact.
func (r *Report) RecordReview(review ReviewResult, constraints []Constraint) {
	if r.Scope.Coverage != CoveragePartial {
		r.Scope = review.Scope
	}
	if !review.Scope.Complete() {
		r.gap("incomplete_coverage", "independent_review")
	}
	if review.Passed && review.Scope.Complete() {
		if review.RequestID != "" {
			r.EvidenceIDs = append(r.EvidenceIDs, "review:"+review.RequestID)
		}
		return
	}
	r.gap("review_blocked", "independent_review")
	for _, f := range review.Findings {
		if !f.Blocking() {
			continue
		}
		for _, c := range constraints {
			if slices.Contains(f.Evidence, c.ID) {
				r.gap("constraint_unmet", c.ID)
			}
		}
	}
}

// assess never mutates an input proof: Evaluate also runs speculatively to
// decide whether an independent reviewer could close the remaining gap.
func (g *GateResult) assess(in GateInput) {
	proof := in.Proof
	if proof == nil {
		p := AssessProposal("", RunEvidence{}, in.Claims, in.Execution, in.Semantic)
		proof = &p
	}
	g.Report = *proof
	g.Report.Gaps = slices.Clip(proof.Gaps)
	g.Levels[LevelArtifact] = proof.Levels[LevelArtifact]
	g.Levels[LevelReporting] = proof.Levels[LevelReporting]
	g.Report.Levels = g.Levels
	if in.Proof != nil && g.Report.Scope.Coverage == "" && (g.Levels[LevelExecution] == StatusPassed || g.Levels[LevelSemantic] == StatusPassed) {
		g.Report.Scope.Coverage = CoverageFull
	}
	for _, v := range g.Blocking {
		if v.Check == "independent_review" {
			g.Report.gap("review_blocked", v.Check)
		} else {
			g.Report.gap("check_failed", v.Check)
		}
	}
	for _, v := range g.Unknown {
		g.Report.gap("unresolved_check", v.Check)
	}
	for _, id := range g.Claims.Missing {
		g.Report.gap("constraint_unmet", id)
	}
	if g.Levels[LevelSemantic] == StatusUnknown && in.RequireSemantic {
		g.Report.gap("unverified_semantics", "semantic")
	}
}
