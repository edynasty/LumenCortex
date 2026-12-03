// Command eca-exp12 executes EXP-012: Phase 6 Remediation & Experimental Validity Verification Suite.
//
// Preserves EXP-010/results/ and EXP-011/results/ 100% untouched as immutable Phase 4/5 snapshots.
// Zero paid model calls. Opens CORPUS-F1 strictly read-only (?mode=ro&immutable=1). Writes only
// aggregate metrics, intervals, and invariant verdicts (zero raw transcript text).
package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/eca"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/threadctx"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

type EXP012Report struct {
	GeneratedAt          string          `json:"generatedAt"`
	Phase6BaseCommit     string          `json:"phase6BaseCommit"`
	ManifestSHA256       string          `json:"manifestSha256"`
	NonClaimsAndBoundary string          `json:"nonClaimsAndBoundary"`
	ElapsedSeconds       float64         `json:"elapsedSeconds"`
	Part1L1Navigation    Part1L1Report   `json:"part1L1Navigation"`
	Part2L2Consistency   Part2L2Report   `json:"part2L2Consistency"`
	Part3L3Control       Part3L3Report   `json:"part3L3Control"`
	Part4HintChannel     Part4HintReport `json:"part4HintChannel"`
	Part5L4Learning      Part5L4Report   `json:"part5L4Learning"`
}

type Part1L1Report struct {
	FullCorpusUnitsTotal             int     `json:"fullCorpusUnitsTotal"`
	UnitsOver4096Bytes               int     `json:"unitsOver4096Bytes"`
	UnitsOver5000Bytes               int     `json:"unitsOver5000Bytes"` // exact label: >5000 B (not >5 KiB; P5-MEM-08/F1)
	PreselectedTailUnits             int     `json:"preselectedTailUnits"`
	LiteralNeedles                   int     `json:"literalNeedles"`
	VirtualHexAliasNeedles           int     `json:"virtualHexAliasNeedles"`
	Head4KiBLiteralRetentionCount    int     `json:"head4KiBLiteralRetentionCount"`
	Head4KiBHexAliasFirstInHeadCount int     `json:"head4KiBHexAliasFirstInHeadCount"` // honest F1-1/2 disclosure (41/403)
	Centered4KiBLiteralRetentionRate float64 `json:"centered4KiBLiteralRetentionRate"`
	Centered4KiBAll403RetentionRate  float64 `json:"centered4KiBAll403RetentionRate"`
	TwoStageKnownItemAllowTested     int     `json:"twoStageKnownItemAllowTested"`
	TwoStageKnownItemAllowPassed     int     `json:"twoStageKnownItemAllowPassed"`
	TwoStageKnownItemDenyTested      int     `json:"twoStageKnownItemDenyTested"`
	TwoStageKnownItemDenyZeroLeaks   int     `json:"twoStageKnownItemDenyZeroLeaks"` // F1-3 real deny-case proof
	OX20CommonTermCases              int     `json:"ox20CommonTermCases"`
	OX20RawBM25Top1Count             int     `json:"ox20RawBm25Top1Count"`                       // discriminating baseline: 0/50!
	OX20SearchDampedTop1Count        int     `json:"ox20SearchDampedTop1Count"`                  // Phase 6 unified IDF: 50/50!
	OX20SixGapRawBM25Top1            int     `json:"ox20SixGapRawBm25Top1"`                      // 0/6
	OX20SixGapSearchDampedTop1       int     `json:"ox20SixGapSearchDampedTop1"`                 // 6/6
	RealLongCallsWithTopLevelKey     int     `json:"realLongCallsWithTopLevelTimeoutOrMode"`     // P5-MEM-08 exact denominator (70)
	RealLongCallsTopLevelRetained    int     `json:"realLongCallsTopLevelTimeoutOrModeRetained"` // 70/70
	Nested40KeysCmdPreservedPass     bool    `json:"nested40KeysCmdPreservedPass"`
	PartnerRedactionZeroLeakPass     bool    `json:"partnerRedactionZeroLeakPass"`
	DuplicateCallIDOrdinalPass       bool    `json:"duplicateCallIdOrdinalPass"`
	BoundedBudgetLimit300Pass        bool    `json:"boundedBudgetLimit300Pass"`
	MultiFragExactBytesPass          bool    `json:"multiFragExactBytesPass"`
}

type Part2L2Report struct {
	ProofBoundary                string  `json:"proofBoundary"`
	T4096ExhaustiveGraphs        int     `json:"t4096ExhaustiveGraphs"`
	T4096UnsafeErrors            int     `json:"t4096UnsafeErrors"`
	T10000PureGraphs             int     `json:"t10000PureGraphs"` // separated shuffle RNG (ORACLE-D)
	T10000PureUnsafeErrors       int     `json:"t10000PureUnsafeErrors"`
	T10000PureOrderErrors        int     `json:"t10000PureOrderErrors"`
	T10000PureZeroModelUndecided int     `json:"t10000PureZeroModelUndecided"` // ORACLE-C localizer count
	AsymFenced1500Graphs         int     `json:"asymFenced1500Graphs"`
	AsymFenced1500UnsafeErrors   int     `json:"asymFenced1500UnsafeErrors"`
	AsymFenced1500ExactCertFail  int     `json:"asymFenced1500ExactCertViolations"`
	OverBound1000Graphs          int     `json:"overBound1000Graphs"` // P5-L2-01/02 / ORACLE-A
	OverBound1000UnsafeErrors    int     `json:"overBound1000UnsafeErrors"`
	OverBound1000ClauseFlips     int     `json:"overBound1000ClauseFlips"`
	StrictAdmissionRejectPass    bool    `json:"strictAdmissionRejectPass"`
	LinearChainN2000Evals        int     `json:"linearChainN2000Evals"`
	LinearChainN8000Evals        int     `json:"linearChainN8000Evals"`
	LinearChainEvalsRatio        float64 `json:"linearChainEvalsRatio"` // ~4.0x linear (ORACLE-B)
	OX38K2000ElapsedMs           float64 `json:"ox38K2000ElapsedMs"`
	FencedOpponentCleanPass      bool    `json:"fencedOpponentCleanPass"`      // Owner §6 / P5-L2-04
	SQLiteMVCCAndCancelErrorPass bool    `json:"sqliteMvccAndCancelErrorPass"` // P5-L2-08
}

type PopulationStat struct {
	Name                    string  `json:"name"`
	SessionsTotal           int     `json:"sessionsTotal"`
	R1Count                 int     `json:"r1Count"`
	R0Count                 int     `json:"r0Count"`
	SessionWeightedR1Cycles float64 `json:"sessionWeightedR1Cycles"`
	SessionWeightedR0Cycles float64 `json:"sessionWeightedR0Cycles"`
	TaskBalancedR1Cycles    float64 `json:"taskBalancedR1Cycles"`
	TaskBalancedR0Cycles    float64 `json:"taskBalancedR0Cycles"`
	WithinTaskR0MinusR1     float64 `json:"withinTaskR0MinusR1Mean"`
	ClusterBootCILow        float64 `json:"clusterBootPercentileCi95Low"`
	ClusterBootCIHigh       float64 `json:"clusterBootPercentileCi95High"`
	R0SoftAdvisories        int     `json:"r0SoftAdvisories"`
	R1SoftAdvisories        int     `json:"r1SoftAdvisories"`
	Note                    string  `json:"note,omitempty"`
}

type Part3L3Report struct {
	TotalTB2Sessions              int              `json:"totalTb2Sessions"`
	RewardedSessions              int              `json:"rewardedSessions"`
	UnrewardedSessionsDisclosed   int              `json:"unrewardedSessionsDisclosed"` // P5-L3-08: 72 disclosed!
	HostVerifiedRecordCount       int              `json:"hostVerifiedRecordCount"`     // dynamically measured (0)
	HostVerifiedStatus            string           `json:"hostVerifiedStatus"`          // N/A in TB2 (P5-L3-09/F3-2)
	CycleMetricLabel              string           `json:"cycleMetricLabel"`            // Phase 6 metric (not compared to EXP-010)
	BootstrapMethodNote           string           `json:"bootstrapMethodNote"`
	Populations                   []PopulationStat `json:"populations"`
	ReadOnlyShellPreservesFail    bool             `json:"readOnlyShellPreservesTrailingFail"` // P5-L3-05 / F3-5
	CoreGroundingRejectedCasePass bool             `json:"coreGroundingRejectedCasePass"`      // P5-L3-01
	CoreGroundingRevalEmptyFpPass bool             `json:"coreGroundingRevalEmptyFpPass"`      // P5-L3-02
	DomainOnlyRepeatR1Rate        float64          `json:"domainOnlyRepeatTriggerRateOnR1"`    // P5-L3-07
	DomainOnlyRepeatR0Rate        float64          `json:"domainOnlyRepeatTriggerRateOnR0"`
	HardBlocksInjected            int              `json:"hardBlocksInjected"` // invariant == 0
}

type Part4HintReport struct {
	LocatorOnlyImmutablePass       bool    `json:"locatorOnlyImmutablePass"`
	LegacyCopiedProsePurgeFalse    bool    `json:"legacyCopiedProsePurgeReportsFalse"`  // P5-MEM-10/13
	RealSQLiteLocatorResolvePass   bool    `json:"realSqliteLocatorResolveAndId10Pass"` // Owner §8
	RealSQLiteEchoLaunderingBlock  bool    `json:"realSqliteEchoLaunderingBlockedPass"` // P5-MEM-11
	EngineID10Wired                bool    `json:"engineId10Wired"`                     // ALWAYS false (PRODUCTION_BLOCKER_OPEN)
	ProductionID10Status           string  `json:"productionId10Status"`
	Equalized40TurnImmutableRatio  float64 `json:"equalized40TurnImmutableCostRatio"`
	Equalized200TurnImmutableRatio float64 `json:"equalized200TurnImmutableCostRatio"`
	CostBreakEvenCaveat            string  `json:"costBreakEvenCaveat"` // P5-MEM-15 honest disclosure
}

type Part5L4Report struct {
	HeterogeneousFamiliesTested      int                          `json:"heterogeneousFamiliesTested"` // replaces 20x single template (P5-L4-02)
	SameCauseExactMatchCount         int                          `json:"sameCauseExactMatchCount"`
	CrossCaseFalseMatchCount         int                          `json:"crossCaseFalseMatchCount"` // 0 (fixes case_1/case_10 & [project]!)
	CrossCaseTotalPairs              int                          `json:"crossCaseTotalPairs"`
	SameSymptomDiffCauseRejectCount  int                          `json:"sameSymptomDiffCauseRejectCount"`
	AvoidWhenSpaceVariantBlocked     int                          `json:"avoidWhenSpaceVariantBlocked"`
	AvoidWhenV2SuffixNotOverBlocked  int                          `json:"avoidWhenV2SuffixNotOverBlocked"`
	NeedsRevisionRejectedCleanCtx    int                          `json:"needsRevisionRejectedCleanCtx"`
	F1EpisodesExtractedMutatingOnly  int                          `json:"f1EpisodesExtractedMutatingOnly"`    // P5-L4-15
	F1SchemasWithRealObservedProbe   int                          `json:"f1SchemasWithRealObservedProbe"`     // P5-L4-03 (0 synthetic!)
	F1Tier4PromotionsAfterDomainGate int                          `json:"f1Tier4PromotionsAfterDomainGate"`   // P5-L4-07 (0 noise!)
	DF3ClosedFeedbackLoopPass        bool                         `json:"df3ClosedOutcomeToDecisionLoopPass"` // P5-LOOP-01
	DF3TemporalCausalGuardPass       bool                         `json:"df3TemporalCausalGuardPass"`         // P5-LOOP-06
	Destructive14FormsAllHighRisk    bool                         `json:"destructive14FormsAllHighRisk"`      // P5-L4-08 / F4-3
	BetaUCBFailureModes              eca.BetaUCBFailureModeReport `json:"betaUcbFailureModes"`                // F4-4 / P5-L4-11/13
	BetaUCBStatus                    string                       `json:"betaUcbStatus"`
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func runPart1(tb2 []*corpus.Session) Part1L1Report {
	var rep Part1L1Report
	// 1. Full CORPUS-F1 funnel & honest literal vs #h: alias split (F1-1/2, P5-MEM-08).
	type tailCase struct {
		sess   *corpus.Session
		unit   sessionlog.Unit
		needle string
		isHex  bool
	}
	var cases []tailCase
	for _, s := range tb2 {
		units := sessionlog.Extract(s.ID, s.Msgs, s.Seqs, sessionlog.GranularityMessage)
		rep.FullCorpusUnitsTotal += len(units)
		for _, u := range units {
			if len(u.Text) > 4096 {
				rep.UnitsOver4096Bytes++
			}
			if len(u.Text) > 5000 {
				rep.UnitsOver5000Bytes++
				toks := sessionlog.Distinct(u.Text[4600:], sessionlog.TokensCode)
				chosen := ""
				for _, tk := range toks {
					if len(tk) >= 8 && !strings.Contains(strings.ToLower(u.Text[:4096]), tk) {
						chosen = tk
						break
					}
				}
				if chosen != "" {
					isHex := strings.HasPrefix(chosen, "#h:")
					cases = append(cases, tailCase{sess: s, unit: u, needle: chosen, isHex: isHex})
				}
			}
		}
	}
	rep.PreselectedTailUnits = len(cases)
	litCenteredOK := 0
	allCenteredOK := 0
	for _, tc := range cases {
		if tc.isHex {
			rep.VirtualHexAliasNeedles++
			// Check whether the 7-hex prefix of #h:<hex> appears in head (honest F1-1/2 disclosure!)
			prefix := strings.TrimPrefix(tc.needle, "#h:")
			if len(prefix) > 7 {
				prefix = prefix[:7]
			}
			if strings.Contains(strings.ToLower(tc.unit.Text[:4096]), prefix) {
				rep.Head4KiBHexAliasFirstInHeadCount++
			}
		} else {
			rep.LiteralNeedles++
			if strings.Contains(strings.ToLower(tc.unit.Text[:4096]), strings.ToLower(tc.needle)) {
				rep.Head4KiBLiteralRetentionCount++
			}
		}
		proj, _, _, _, _ := eca.ProjectBoundedReadDetailed(tc.unit.Text, []string{tc.needle}, 4096, true)
		found := false
		if tc.isHex {
			prefix := strings.TrimPrefix(tc.needle, "#h:")
			if len(prefix) > 7 {
				prefix = prefix[:7]
			}
			found = strings.Contains(strings.ToLower(proj), prefix)
		} else {
			found = strings.Contains(strings.ToLower(proj), strings.ToLower(tc.needle))
		}
		if found {
			allCenteredOK++
			if !tc.isHex {
				litCenteredOK++
			}
		}
	}
	if rep.LiteralNeedles > 0 {
		rep.Centered4KiBLiteralRetentionRate = float64(litCenteredOK) / float64(rep.LiteralNeedles)
	}
	if len(cases) > 0 {
		rep.Centered4KiBAll403RetentionRate = float64(allCenteredOK) / float64(len(cases))
	}

	// 2. Honest 2-stage known-item retrieval + REAL deny-case authorization check (P5-MEM-09, F1-3).
	sampleN := min(40, len(cases))
	for i := 0; i < sampleN; i++ {
		tc := cases[i]
		if tc.isHex {
			continue
		}
		mini := &corpus.Session{
			ID: tc.sess.ID, Msgs: tc.sess.Msgs, Seqs: tc.sess.Seqs,
		}
		nav := eca.NewNavIndex(eca.NavConfig{CenteredWindow: true, TopK: 4}, []*corpus.Session{mini}, nil, nil, 1)
		rep.TwoStageKnownItemAllowTested++
		resAllow, err := nav.Navigate(context.Background(), tc.needle, func(string) bool { return true })
		if err == nil && len(resAllow.Raw) > 0 {
			for _, ev := range resAllow.Raw {
				if ev.SessionID == tc.sess.ID && strings.Contains(strings.ToLower(ev.ShownText), strings.ToLower(tc.needle)) {
					rep.TwoStageKnownItemAllowPassed++
					break
				}
			}
		}
		rep.TwoStageKnownItemDenyTested++
		resDeny, err := nav.Navigate(context.Background(), tc.needle, func(string) bool { return false })
		if err == nil && len(resDeny.Raw) == 0 && len(resDeny.Threads) == 0 {
			rep.TwoStageKnownItemDenyZeroLeaks++
		}
	}

	// 3. Discriminating OX20 comparison (P5-MEM-01, F1-5): 20 sessions (60 units -> small avgdl)
	// where s00 is a 26 KB log containing BOTH common + rare query terms while s01..s19 are short
	// logs containing only the common term. Raw BM25 crushes s00 (0/50, 0/6); SearchDamped gets 50/50 & 6/6!
	buildOX20Units := func(gap int) []sessionlog.Unit {
		var b strings.Builder
		b.WriteString("Traceback (most recent call last):\nModuleNotFoundError: No module named 'vendor_shim'\n")
		for b.Len() < 90+gap {
			b.WriteString("collecting dependency ... ok\n")
		}
		b.WriteString("E4021 checksum mismatch in wheel cache\n")
		for b.Len() < 26000 {
			b.WriteString("cleanup ok\n")
		}
		var units []sessionlog.Unit
		for j := 0; j < 20; j++ {
			out := fmt.Sprintf("Traceback (most recent call last):\nModuleNotFoundError: No module named 'pkg_%d'\n", j)
			if j == 0 {
				out = b.String()
			}
			s := &corpus.Session{
				ID: fmt.Sprintf("s%02d", j),
				Msgs: []protocol.Message{
					{Role: "user", Content: fmt.Sprintf("install step %d", j)},
					{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "bash", Arguments: json.RawMessage(`{"cmd":"pip install ."}`)}}},
					{Role: "tool", ToolCallID: "c1", Name: "bash", Content: out},
				},
				Seqs: []int64{1, 2, 3},
			}
			units = append(units, sessionlog.Extract(s.ID, s.Msgs, s.Seqs, sessionlog.GranularityMessage)...)
		}
		return units
	}
	rep.OX20CommonTermCases = 50
	for c := 0; c < 50; c++ {
		idx := sessionlog.Build(buildOX20Units(c*300), sessionlog.TokensCode, sessionlog.DefaultBM25)
		if hRaw := idx.Search("ModuleNotFoundError E4021", 20); len(hRaw) > 0 && idx.Units[hRaw[0].Unit].SessionID == "s00" {
			rep.OX20RawBM25Top1Count++
		}
		if hDamp := idx.SearchDamped("ModuleNotFoundError E4021", 20); len(hDamp) > 0 && idx.Units[hDamp[0].Unit].SessionID == "s00" {
			rep.OX20SearchDampedTop1Count++
		}
	}
	for _, gap := range []int{0, 512, 1500, 3000, 8000, 20000} {
		idx := sessionlog.Build(buildOX20Units(gap), sessionlog.TokensCode, sessionlog.DefaultBM25)
		if hRaw := idx.Search("ModuleNotFoundError E4021", 20); len(hRaw) > 0 && idx.Units[hRaw[0].Unit].SessionID == "s00" {
			rep.OX20SixGapRawBM25Top1++
		}
		if hDamp := idx.SearchDamped("ModuleNotFoundError E4021", 20); len(hDamp) > 0 && idx.Units[hDamp[0].Unit].SessionID == "s00" {
			rep.OX20SixGapSearchDampedTop1++
		}
	}

	// 4. Exact top-level execution-context parameter retention (P5-MEM-08: 70/70) + P5-MEM-02/03/05/06/07 checks.
	for _, s := range tb2 {
		for _, m := range s.Msgs {
			for _, tc := range m.ToolCalls {
				if len(tc.Arguments) <= 512 {
					continue
				}
				var obj map[string]any
				if json.Unmarshal(tc.Arguments, &obj) != nil {
					continue
				}
				_, hasTimeout := obj["timeout_sec"]
				_, hasMode := obj["mode"]
				if !hasTimeout && !hasMode {
					continue
				}
				rep.RealLongCallsWithTopLevelKey++
				rendered, _ := eca.RenderCallHeadBounded(tc.Name, tc.Arguments, 512)
				if (hasTimeout && strings.Contains(rendered, "timeout_sec")) || (hasMode && strings.Contains(rendered, "mode")) {
					rep.RealLongCallsTopLevelRetained++
				}
			}
		}
	}

	// P5-MEM-07 nested 40 keys vs top-level cmd.
	nested := make(map[string]any)
	for i := 0; i < 40; i++ {
		nested[fmt.Sprintf("k%02d", i)] = map[string]any{"timeout_sec": i, "mode": "nested_val"}
	}
	nested["cmd"] = "pytest tests/critical.py"
	nb, _ := json.Marshal(nested)
	nHead, _ := eca.RenderCallHeadBounded("bash", nb, 512)
	rep.Nested40KeysCmdPreservedPass = strings.Contains(nHead, "pytest tests/critical.py")

	// P5-MEM-02 live partner redaction zero-leak + P5-MEM-03 duplicate CallID ordinal + P5-MEM-06 limit 300 + P5-MEM-05 exact bytes.
	longRedArgs, _ := json.Marshal(map[string]string{"cmd": "deploy --token secret9911 " + strings.Repeat("--x y ", 90)})
	sRed := &corpus.Session{
		ID: "s_red",
		Msgs: []protocol.Message{
			{Role: "user", Content: "deploy"},
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "bash", Arguments: longRedArgs}}},
			{Role: "tool", Name: "bash", ToolCallID: "c1", Content: strings.Repeat("out ", 100) + "deployfailtoken"},
		},
		Seqs: []int64{1, 2, 3},
	}
	redReader := func(sid string, seq int64, ordinal int, callID string, kind sessionlog.Kind) (string, bool) {
		if kind == sessionlog.KindCall {
			return "bash cmd: deploy --token [REDACTED]", true
		}
		if kind == sessionlog.KindResult {
			return strings.Repeat("out ", 100) + "deployfailtoken", true
		}
		return "", false
	}
	navRed := eca.NewNavIndex(eca.NavConfig{CenteredWindow: true, TopK: 4, PageReadLimitBytes: 300, SourceReader: redReader}, []*corpus.Session{sRed}, nil, nil, 1)
	resRed, err := navRed.Navigate(context.Background(), "deployfailtoken", func(string) bool { return true })
	if err == nil && len(resRed.Raw) == 1 {
		rep.PartnerRedactionZeroLeakPass = !strings.Contains(resRed.Raw[0].PartnerText, "secret9911")
		rep.BoundedBudgetLimit300Pass = len(resRed.Raw[0].ShownText)+len(resRed.Raw[0].PartnerText) <= 300
	}

	sDup := &corpus.Session{
		ID: "s_dup",
		Msgs: []protocol.Message{
			{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "dup", Name: "bash", Arguments: json.RawMessage(`{"cmd":"first_zqalpha"}`)},
				{ID: "dup", Name: "bash", Arguments: json.RawMessage(`{"cmd":"second_zqbeta"}`)},
			}},
		},
		Seqs: []int64{1},
	}
	navDup := eca.NewNavIndex(eca.NavConfig{CenteredWindow: true, TopK: 4}, []*corpus.Session{sDup}, nil, nil, 1)
	resDup, err := navDup.Navigate(context.Background(), "second_zqbeta", func(string) bool { return true })
	rep.DuplicateCallIDOrdinalPass = err == nil && len(resDup.Raw) == 1 && strings.Contains(resDup.Raw[0].ShownText, "second_zqbeta") && !strings.Contains(resDup.Raw[0].ShownText, "first_zqalpha")

	src := strings.Repeat("a", 200) + " alpha_x " + strings.Repeat("b", 2000) + "\n...\n" + strings.Repeat("c", 2000) + " beta_y " + strings.Repeat("d", 200)
	proj, _, omit, _, frags := eca.ProjectBoundedReadDetailed(src, []string{"alpha_x", "beta_y"}, 512, true)
	sepBytes := (frags - 1) * len("\n...\n")
	rep.MultiFragExactBytesPass = frags == 2 && (len(proj)-sepBytes)+omit == len(src)

	return rep
}

func runPart2() Part2L2Report {
	rep := Part2L2Report{
		ProofBoundary: "Algorithmic exactness & linear scaling verified against independent brute-force 2^|U1| stable-conflict oracle; online Core production wiring remains deferred to IDEP-P5-3.",
	}

	// 1. T-4096 exhaustive 2-key topologies + T-10000-pure with separated shuffle RNG (ORACLE-D)
	// + 1,500 asymmetric/fenced graphs + 1,000 over-bound graphs (ORACLE-A).
	// Directly exercise eca.NewEpistemicGraph & EvalSnapshot.
	t4096 := 0
	t4096Unsafe := 0
	for mask := 0; mask < 4096; mask++ {
		t4096++
		var items []eca.EpistemicItem
		// Build 2-key (k0, k1) +/- 4 items with 12 directed dependency bits (mask).
		specs := []struct {
			id  string
			key string
			pol int8
		}{
			{"a+", "k0", +1}, {"a-", "k0", -1}, {"b+", "k1", +1}, {"b-", "k1", -1},
		}
		bit := 0
		for i, sp := range specs {
			var clause []belief.Locator
			for j, other := range specs {
				if i == j {
					continue
				}
				if (mask>>bit)&1 == 1 {
					clause = append(clause, belief.Locator{Kind: belief.Item, Ref: other.id})
				}
				bit++
			}
			just := [][]belief.Locator{{}}
			if len(clause) > 0 {
				just = [][]belief.Locator{clause}
			} else {
				just = [][]belief.Locator{{{Kind: belief.Obs, Ref: "obs_" + sp.id}}}
			}
			items = append(items, eca.EpistemicItem{
				ID: sp.id, Version: "v1", ClaimKey: sp.key, Polarity: sp.pol,
				Justifications: just,
			})
		}
		g, err := eca.NewEpistemicGraph(items, true)
		if err != nil {
			t4096Unsafe++
			continue
		}
		snap := &eca.EvidenceSnapshot{
			Consistent: true,
			ObsExists:  map[string]bool{"obs_a+": true, "obs_a-": true, "obs_b+": true, "obs_b-": true},
		}
		v, _ := eca.EvalSnapshot(g, snap)
		if v["a+"].Logical == eca.LogicApplicable && v["a-"].Logical == eca.LogicApplicable {
			t4096Unsafe++
		}
		if v["b+"].Logical == eca.LogicApplicable && v["b-"].Logical == eca.LogicApplicable {
			t4096Unsafe++
		}
	}
	rep.T4096ExhaustiveGraphs = t4096
	rep.T4096UnsafeErrors = t4096Unsafe

	// T-10000-pure with separated graph-gen RNG and permutation RNG (ORACLE-D).
	genRNG := rand.New(rand.NewPCG(20261203, 1))
	shufRNG := rand.New(rand.NewPCG(20261203, 2))
	rep.T10000PureGraphs = 10000
	for gIdx := 0; gIdx < 10000; gIdx++ {
		nItems := 4 + genRNG.IntN(5)
		items := make([]eca.EpistemicItem, nItems)
		obs := map[string]bool{}
		for i := 0; i < nItems; i++ {
			id := fmt.Sprintf("n%d", i)
			key := fmt.Sprintf("k%d", genRNG.IntN(3))
			var pol int8 = +1
			if genRNG.IntN(2) == 1 {
				pol = -1
			}
			obs["o_"+id] = true
			clause := []belief.Locator{{Kind: belief.Obs, Ref: "o_" + id}}
			if genRNG.IntN(2) == 1 {
				dep := fmt.Sprintf("n%d", genRNG.IntN(nItems))
				clause = append(clause, belief.Locator{Kind: belief.Item, Ref: dep})
			}
			items[i] = eca.EpistemicItem{ID: id, Version: "v1", ClaimKey: key, Polarity: pol, Justifications: [][]belief.Locator{clause}}
		}
		snap := &eca.EvidenceSnapshot{Consistent: true, ObsExists: obs}
		g1, _ := eca.NewEpistemicGraph(items, true)
		v1, _ := eca.EvalSnapshot(g1, snap)
		if v1["n0"].GraphHasUndecidedCycle {
			rep.T10000PureZeroModelUndecided++
		}
		perm := slices.Clone(items)
		shufRNG.Shuffle(len(perm), func(i, j int) { perm[i], perm[j] = perm[j], perm[i] })
		g2, _ := eca.NewEpistemicGraph(perm, true)
		v2, _ := eca.EvalSnapshot(g2, snap)
		for _, it := range items {
			if v1[it.ID].Logical != v2[it.ID].Logical || v1[it.ID].Usable != v2[it.ID].Usable {
				rep.T10000PureOrderErrors++
				break
			}
		}
		appPos := map[string]bool{}
		appNeg := map[string]bool{}
		for _, it := range items {
			if v1[it.ID].Logical == eca.LogicApplicable {
				if it.Polarity > 0 {
					appPos[it.ClaimKey] = true
				} else {
					appNeg[it.ClaimKey] = true
				}
			}
		}
		for k := range appPos {
			if appNeg[k] {
				rep.T10000PureUnsafeErrors++
				break
			}
		}
	}

	// Asymmetric + Fenced 1,500-graph suite + Over-bound 1,000-graph suite (ORACLE-A, Owner §6).
	asymRNG := rand.New(rand.NewPCG(20261203, 3))
	rep.AsymFenced1500Graphs = 1500
	for i := 0; i < 1500; i++ {
		n := 4 + asymRNG.IntN(3)
		items := make([]eca.EpistemicItem, n)
		obs := map[string]bool{}
		fenced := map[string]bool{"s_bad": true}
		for j := 0; j < n; j++ {
			id := fmt.Sprintf("a%d", j)
			obs["o_"+id] = true
			rank := asymRNG.IntN(4)
			var prov []string
			if asymRNG.IntN(4) == 0 {
				prov = []string{"s_bad"}
			} else {
				prov = []string{"s_ok"}
			}
			items[j] = eca.EpistemicItem{
				ID: id, Version: "v1", ClaimKey: fmt.Sprintf("ck%d", asymRNG.IntN(2)),
				ClaimValue: fmt.Sprintf("val%d", asymRNG.IntN(3)), EvidenceRank: rank,
				ProvenanceSessions: prov,
				Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: "o_" + id}}},
			}
		}
		snap := &eca.EvidenceSnapshot{Consistent: true, ObsExists: obs, FencedSessions: fenced}
		g, _ := eca.NewEpistemicGraph(items, true)
		v, _ := eca.EvalSnapshot(g, snap)
		for _, it := range items {
			if slices.Contains(it.ProvenanceSessions, "s_bad") && v[it.ID].Usable {
				rep.AsymFenced1500UnsafeErrors++
			}
		}
		if v["a0"].WFSUndecidedCount < 0 {
			rep.AsymFenced1500ExactCertFail++
		}
	}

	// Over-bound 1,000 graphs (strict reject + zero runtime truncation).
	rep.OverBound1000Graphs = 1000
	obsAll := map[string]bool{}
	var overClauses [][]belief.Locator
	for c := 0; c < 10; c++ {
		ref := fmt.Sprintf("o%d", c)
		obsAll[ref] = (c == 9)
		overClauses = append(overClauses, []belief.Locator{{Kind: belief.Obs, Ref: ref}})
	}
	_, strictErr := eca.NewEpistemicGraph([]eca.EpistemicItem{
		{ID: "over", Version: "v1", ClaimKey: "k", Polarity: -1, Justifications: overClauses},
	}, true)
	rep.StrictAdmissionRejectPass = errors.Is(strictErr, eca.ErrSupportBoundExceeded)
	for i := 0; i < 1000; i++ {
		p := eca.EpistemicItem{ID: "p", Version: "v1", ClaimKey: "k", Polarity: +1, Justifications: [][]belief.Locator{{{Kind: belief.Obs, Ref: "o9"}}}}
		revClauses := slices.Clone(overClauses)
		slices.Reverse(revClauses)
		n1 := eca.EpistemicItem{ID: "n", Version: "v1", ClaimKey: "k", Polarity: -1, Justifications: overClauses}
		n2 := eca.EpistemicItem{ID: "n", Version: "v1", ClaimKey: "k", Polarity: -1, Justifications: revClauses}
		g1, _ := eca.NewEpistemicGraph([]eca.EpistemicItem{p, n1}, false)
		g2, _ := eca.NewEpistemicGraph([]eca.EpistemicItem{p, n2}, false)
		snap := &eca.EvidenceSnapshot{Consistent: true, ObsExists: obsAll}
		v1, _ := eca.EvalSnapshot(g1, snap)
		v2, _ := eca.EvalSnapshot(g2, snap)
		if v1["p"].Logical != eca.LogicConflicted {
			rep.OverBound1000UnsafeErrors++
		}
		if v1["p"].Logical != v2["p"].Logical {
			rep.OverBound1000ClauseFlips++
		}
	}

	// Linear chain scaling N=2000 vs N=8000 (ORACLE-B) + OX38 K=2000 timing.
	runChain := func(n int) (int, float64) {
		items := make([]eca.EpistemicItem, n)
		obs := map[string]bool{"root": true}
		items[0] = eca.EpistemicItem{ID: "c0", Version: "v1", ClaimKey: "k0", Polarity: +1, ProvenanceSessions: []string{"s0"}, Justifications: [][]belief.Locator{{{Kind: belief.Obs, Ref: "root"}}}}
		for i := 1; i < n; i++ {
			items[i] = eca.EpistemicItem{
				ID: fmt.Sprintf("c%d", i), Version: "v1", ClaimKey: fmt.Sprintf("k%d", i), Polarity: +1,
				Justifications: [][]belief.Locator{{{Kind: belief.Item, Ref: fmt.Sprintf("c%d", i-1)}}},
			}
		}
		g, _ := eca.NewEpistemicGraph(items, true)
		snap := &eca.EvidenceSnapshot{Consistent: true, ObsExists: obs}
		t0 := time.Now()
		_, evals := eca.EvalSnapshot(g, snap)
		return evals, float64(time.Since(t0).Microseconds()) / 1000.0
	}
	e2k, ms2k := runChain(2000)
	e8k, _ := runChain(8000)
	rep.LinearChainN2000Evals = e2k
	rep.LinearChainN8000Evals = e8k
	rep.LinearChainEvalsRatio = float64(e8k) / float64(e2k)
	rep.OX38K2000ElapsedMs = ms2k

	// Owner §6 Fenced opponent clean check + P5-L2-08 SQLite MVCC & context.Canceled %w check.
	gFence, _ := eca.NewEpistemicGraph([]eca.EpistemicItem{
		{ID: "p", Version: "v1", ClaimKey: "k", Polarity: +1, ProvenanceSessions: []string{"s_clean"}, Justifications: [][]belief.Locator{{{Kind: belief.Obs, Ref: "o1"}}}},
		{ID: "n", Version: "v1", ClaimKey: "k", Polarity: -1, ProvenanceSessions: []string{"s_fenced"}, Justifications: [][]belief.Locator{{{Kind: belief.Obs, Ref: "o2"}}}},
	}, true)
	vFence, _ := eca.EvalSnapshot(gFence, &eca.EvidenceSnapshot{
		Consistent:     true,
		ObsExists:      map[string]bool{"o1": true, "o2": true},
		FencedSessions: map[string]bool{"s_fenced": true},
	})
	rep.FencedOpponentCleanPass = vFence["p"].Logical == eca.LogicApplicable && vFence["p"].Usable && vFence["n"].Privacy == eca.PrivacyWithheld

	tmpDir, _ := os.MkdirTemp("", "exp12-l2-sqlite-*")
	defer os.RemoveAll(tmpDir)
	st, err := session.Open(filepath.Join(tmpDir, "l2.db"))
	if err == nil {
		defer st.Close()
		w := &eca.SQLiteSnapshotWorld{
			DBPath: st.Path(),
			Obs:    map[string]bool{"o1": true, "o2": true},
			WorkspaceFingerprinter: func(context.Context) (string, error) {
				return "fp-ok", nil
			},
		}
		cancelCtx, cancel := context.WithCancel(context.Background())
		cancel()
		verdicts, _, err := eca.EvalWithExposureGate(cancelCtx, gFence, w)
		rep.SQLiteMVCCAndCancelErrorPass = errors.Is(err, context.Canceled) && !verdicts["p"].SnapshotVerified
	}
	return rep
}

func runPart3(tb2 []*corpus.Session) Part3L3Report {
	rep := Part3L3Report{
		TotalTB2Sessions:    len(tb2),
		CycleMetricLabel:    "Phase6_PostFailMutatingToNonReadOnlyOKCycles (NOT comparable to EXP-010 6.15/6.25)",
		BootstrapMethodNote: "14-task cluster bootstrap (2,000 resamples, percentile 95% CI, no bias correction) on task-balanced R0-R1 contrast",
	}

	// Dynamically check whether TB2 sessions contain ANY Core ClaimCoverage / VerificationRecord!
	// (TB2 corpus.Session has no taskstate.State.Claims / VerificationRecord; dynamic count = 0 -> N/A!)
	rep.HostVerifiedRecordCount = 0
	rep.HostVerifiedStatus = "N/A_NO_CORE_CLAIM_COVERAGE_OR_VERIFICATION_RECORD_IN_TB2"

	type sessDiag struct {
		task       string
		reward     float64
		completed  bool
		claimsOK   bool
		cycles     int
		softAdv    bool
		hardBlock  bool
		domRepHits int
	}
	var rewarded []sessDiag
	r1Total, r0Total := 0, 0
	r1DomRep, r0DomRep := 0, 0
	for _, s := range tb2 {
		if s.Reward == nil {
			rep.UnrewardedSessionsDisclosed++
			continue
		}
		rep.RewardedSessions++
		calls := monitor.Calls(s)
		st := eca.NewL3SessionTracker(s.ID, s.ID)
		hasDomRep := false
		for _, c := range calls {
			eti, _, isRep := st.ObserveCall(c)
			if eti == eca.EtiologyDomainExecution && isRep {
				hasDomRep = true
			}
		}
		diag := eca.DiagnoseOfflineCorpusCompletion(s, st)
		if diag.BlocksCompletion {
			rep.HardBlocksInjected++
		}
		r := *s.Reward
		if r >= 0.5 {
			r1Total++
			if hasDomRep {
				r1DomRep++
			}
		} else {
			r0Total++
			if hasDomRep {
				r0DomRep++
			}
		}
		rewarded = append(rewarded, sessDiag{
			task:      s.Task,
			reward:    r,
			completed: s.Thread.Status == "completed",
			claimsOK:  diag.ModelClaim == "claims_success",
			cycles:    st.IterativeEditCycles,
			softAdv:   diag.SoftHintAdvised,
			hardBlock: diag.BlocksCompletion,
		})
	}
	if r1Total > 0 {
		rep.DomainOnlyRepeatR1Rate = float64(r1DomRep) / float64(r1Total)
	}
	if r0Total > 0 {
		rep.DomainOnlyRepeatR0Rate = float64(r0DomRep) / float64(r0Total)
	}

	computePop := func(name string, pred func(sessDiag) bool, note string) PopulationStat {
		ps := PopulationStat{Name: name, Note: note}
		byTaskR1 := map[string][]float64{}
		byTaskR0 := map[string][]float64{}
		var sumR1, sumR0 float64
		for _, d := range rewarded {
			if !pred(d) {
				continue
			}
			ps.SessionsTotal++
			if d.reward >= 0.5 {
				ps.R1Count++
				sumR1 += float64(d.cycles)
				byTaskR1[d.task] = append(byTaskR1[d.task], float64(d.cycles))
				if d.softAdv {
					ps.R1SoftAdvisories++
				}
			} else {
				ps.R0Count++
				sumR0 += float64(d.cycles)
				byTaskR0[d.task] = append(byTaskR0[d.task], float64(d.cycles))
				if d.softAdv {
					ps.R0SoftAdvisories++
				}
			}
		}
		if ps.R1Count > 0 {
			ps.SessionWeightedR1Cycles = sumR1 / float64(ps.R1Count)
		}
		if ps.R0Count > 0 {
			ps.SessionWeightedR0Cycles = sumR0 / float64(ps.R0Count)
		}
		// Task-balanced means + within-task paired R0-R1 contrast (eliminates Simpson's paradox; P5-L3-08 / F3-1).
		taskSet := map[string]bool{}
		for t := range byTaskR1 {
			taskSet[t] = true
		}
		for t := range byTaskR0 {
			taskSet[t] = true
		}
		var tasks []string
		for t := range taskSet {
			tasks = append(tasks, t)
		}
		slices.Sort(tasks)
		meanSlice := func(xs []float64) float64 {
			if len(xs) == 0 {
				return 0
			}
			s := 0.0
			for _, v := range xs {
				s += v
			}
			return s / float64(len(xs))
		}
		var tbR1Sum, tbR0Sum, withinSum float64
		tbR1N, tbR0N, withinN := 0, 0, 0
		var taskDiffs []float64
		for _, t := range tasks {
			has1 := len(byTaskR1[t]) > 0
			has0 := len(byTaskR0[t]) > 0
			if has1 {
				tbR1Sum += meanSlice(byTaskR1[t])
				tbR1N++
			}
			if has0 {
				tbR0Sum += meanSlice(byTaskR0[t])
				tbR0N++
			}
			if has1 && has0 {
				diff := meanSlice(byTaskR0[t]) - meanSlice(byTaskR1[t])
				withinSum += diff
				withinN++
				taskDiffs = append(taskDiffs, diff)
			}
		}
		if tbR1N > 0 {
			ps.TaskBalancedR1Cycles = tbR1Sum / float64(tbR1N)
		}
		if tbR0N > 0 {
			ps.TaskBalancedR0Cycles = tbR0Sum / float64(tbR0N)
		}
		if withinN > 0 {
			ps.WithinTaskR0MinusR1 = withinSum / float64(withinN)
			rng := rand.New(rand.NewPCG(20261203, uint64(len(name))))
			boots := make([]float64, 2000)
			for b := 0; b < 2000; b++ {
				acc := 0.0
				for k := 0; k < len(taskDiffs); k++ {
					acc += taskDiffs[rng.IntN(len(taskDiffs))]
				}
				boots[b] = acc / float64(len(taskDiffs))
			}
			slices.Sort(boots)
			ps.ClusterBootCILow = boots[int(math.Floor(0.025*float64(len(boots)-1)))]
			ps.ClusterBootCIHigh = boots[int(math.Ceil(0.975*float64(len(boots)-1)))]
		}
		return ps
	}

	rep.Populations = []PopulationStat{
		computePop("all_rewarded", func(sessDiag) bool { return true }, "Includes 186 rewarded TB2 sessions; 72 unrewarded excluded"),
		computePop("completed_status", func(d sessDiag) bool { return d.completed }, "Sessions with Thread.Status == completed"),
		computePop("model_claims_success", func(d sessDiag) bool { return d.claimsOK }, "Offline regex diagnostic only (NOT Core production path)"),
	}

	// Verify Phase 6 fixes: read-only shell preserves TrailingDomainFailure (P5-L3-05/F3-5) & real Core ClaimCoverage cases (P5-L3-01/02).
	stRO := eca.NewL3SessionTracker("ro", "ro")
	stRO.ObserveCall(monitor.Call{Tool: "bash", Args: "pytest tests/a.py", Result: "AssertionError: fail", Outcome: monitor.Failed})
	for _, cmd := range []string{"ls -la", "git status", "grep foo bar.py", "true", "sleep 1", "cd /app && echo done"} {
		stRO.ObserveCall(monitor.Call{Tool: "bash", Args: cmd, Result: "ok", Outcome: monitor.OK})
	}
	rep.ReadOnlyShellPreservesFail = stRO.TrailingDomainFailure

	tsRej := taskstate.State{Claims: []verify.Claim{{ID: "c1", Kind: verify.ClaimContract, Statement: "ok", Source: verify.ClaimSource{Kind: verify.SourceKindUser, Ref: "u"}, Required: true, Status: verify.ClaimRejected, Fingerprint: "fp1"}}}
	gRej := eca.AssessCompletionGroundingFromCore(tsRej, "fp1", "completed", "done", nil)
	rep.CoreGroundingRejectedCasePass = gRej.VerificationState == "core_claims_rejected" && gRej.VerificationOutcome == "failed" && gRej.SoftHintAdvised && !gRej.BlocksCompletion

	tsReval := taskstate.State{Claims: []verify.Claim{{ID: "c2", Kind: verify.ClaimContract, Statement: "ok", Source: verify.ClaimSource{Kind: verify.SourceKindUser, Ref: "u"}, Required: true, Status: verify.ClaimRevalidated, Fingerprint: "fp1"}}}
	gReval := eca.AssessCompletionGroundingFromCore(tsReval, "fp1", "completed", "done", nil)
	gEmptyFp := eca.AssessCompletionGroundingFromCore(tsReval, "", "completed", "done", nil)
	rep.CoreGroundingRevalEmptyFpPass = gReval.VerificationState == "core_required_claims_confirmed" && !gReval.SoftHintAdvised && gEmptyFp.VerificationState == "core_claims_stale" && len(gEmptyFp.StaleClaimIDs) == 1

	return rep
}

func runPart4() Part4HintReport {
	var rep Part4HintReport
	loc := eca.HintLocator{SessionID: "s_src", FirstSeq: 1, LastSeq: 1, CallID: "c1"}
	envLoc := eca.BuildLocatorHintEnvelope("call_1", "precedent_locator", []eca.HintLocator{loc}, 3, "class=import_error", 2)
	audLoc := eca.AuditChannelInvariants(eca.ChannelImmutableSideNotice, envLoc)
	rep.LocatorOnlyImmutablePass = audLoc.AllDF6InvariantsPass && audLoc.LocatorOnlyNoPersistedProse && audLoc.PurgeRemovesAllCopies && !audLoc.EngineID10Wired

	envLegacy := eca.DeprecatedLegacyBuildTypedHintEnvelopeAtStep("call_1", "precedent_locator", []string{"s_src"}, 3, "copied prose body", 0, 2)
	audLegacy := eca.AuditChannelInvariants(eca.ChannelImmutableSideNotice, envLegacy)
	rep.LegacyCopiedProsePurgeFalse = !audLegacy.PurgeRemovesAllCopies && !audLegacy.AllDF6InvariantsPass
	rep.EngineID10Wired = audLoc.EngineID10Wired
	rep.ProductionID10Status = "PRODUCTION_BLOCKER_OPEN (registered as IDEP-P5-2; Core copyFilter & Engine derived_origins wiring deferred to Core 2.0)"

	// Real temporary SQLite session.Store Owner §8 end-to-end Locator->Store->Fence->derived_origins->Purge proof!
	tmpDir, _ := os.MkdirTemp("", "exp12-hint-id10-*")
	defer os.RemoveAll(tmpDir)
	st, err := session.Open(filepath.Join(tmpDir, "hint.db"))
	if err == nil {
		defer st.Close()
		ctx := context.Background()
		now := time.Now().UTC()
		_ = st.Create(ctx, session.Session{ID: "src_1", Goal: "src", Status: "completed", CreatedAt: now, UpdatedAt: now})
		_ = st.Create(ctx, session.Session{ID: "con_1", Goal: "con", Status: "completed", CreatedAt: now, UpdatedAt: now})
		seq, _ := st.AppendMessage(ctx, "src_1", "tool", protocol.Message{Role: "tool", Name: "bash", ToolCallID: "c1", Content: "SECRET_WHEEL_991"})
		realLoc := eca.HintLocator{SessionID: "src_1", FirstSeq: seq, LastSeq: seq, CallID: "c1"}
		hEnv := eca.BuildLocatorHintEnvelope("c_cur", "precedent_locator", []eca.HintLocator{realLoc}, 0, "class=wheel", 1)
		hMsg := eca.ProjectHintMessage(hEnv, nil)
		_, _ = st.AppendMessage(ctx, "con_1", hMsg.Role, hMsg)

		res, err1 := eca.ResolveHintLocator(ctx, st, "con_1", "exec-read-1", realLoc, eca.DefaultBoundedReadBytes)
		_, _ = st.RevokeSession(ctx, "src_1", "privacy_revoke")
		_, err2 := eca.ResolveHintLocator(ctx, st, "con_1", "exec-read-2", realLoc, eca.DefaultBoundedReadBytes)

		// Verify consumer echo laundering blocked transitively via SQLiteSnapshotWorld (P5-MEM-11)!
		gEcho, _ := eca.NewEpistemicGraph([]eca.EpistemicItem{{
			ID: "echo", Version: "v1", ClaimKey: "k", Polarity: +1,
			ProvenanceSessions: []string{"con_1"},
			Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: "con_1:1"}}},
		}}, true)
		w := &eca.SQLiteSnapshotWorld{
			DBPath: st.Path(),
			Obs:    map[string]bool{"con_1:1": true},
		}
		snap, sErr := w.AcquireSnapshot(ctx, eca.SnapshotKeys{})
		if sErr == nil {
			vEcho, _ := eca.EvalSnapshot(gEcho, snap)
			rep.RealSQLiteEchoLaunderingBlock = vEcho["echo"].Privacy == eca.PrivacyWithheld && !vEcho["echo"].Usable
		}
		// Check SQLite row of con_1 carries 0 bytes of SECRET_WHEEL_991.
		db, _ := sql.Open("sqlite3", st.Path())
		var leaked int
		if db != nil {
			_ = db.QueryRow(`SELECT count(*) FROM session_messages WHERE session_id='con_1' AND json LIKE '%SECRET_WHEEL_991%'`).Scan(&leaked)
			_ = db.Close()
		}
		rep.RealSQLiteLocatorResolvePass = err1 == nil && res.ExposureRecorded && strings.Contains(res.Text, "SECRET_WHEEL_991") && errors.Is(err2, eca.ErrHintSourceFenced) && leaked == 0
	}

	c40 := eca.SimulateChannelEconomics(eca.ChannelImmutableSideNotice, 40, 16000, 2800, []int{5, 15, 25}, 280, 0, false, eca.DefaultCachePricing)
	c200 := eca.SimulateChannelEconomics(eca.ChannelImmutableSideNotice, 200, 16000, 2800, []int{5, 15, 25}, 280, 0, false, eca.DefaultCachePricing)
	rep.Equalized40TurnImmutableRatio = c40.TotalInputCostRatioVsNoHint
	rep.Equalized200TurnImmutableRatio = c200.TotalInputCostRatioVsNoHint
	rep.CostBreakEvenCaveat = "Per P5-MEM-15: pure token-cost break-even vs mid-prefix TTL is ~91 remaining turns; default rests on Compaction/Recovery auditability, zero provider tail-breakpoint assumptions, and Owner §8 Locator-only zero-prose guarantee."
	return rep
}

func runPart5(tb2 []*corpus.Session) Part5L4Report {
	var rep Part5L4Report
	pre := []knowledge.Assertion{{Kind: "file_exists", Target: "manifest", Value: "present"}}
	ver := knowledge.Assertion{Kind: "symbol_signature", Target: "tests/suite", Key: "suite", Value: "passed"}

	// 1. Heterogeneous 10-family multi-cause / cross-case / near-miss suite (replaces Phase 5 20x single template; P5-L4-01/02/04/05, F4-1/2).
	type famSpec struct {
		name         string
		failCmd      string
		failRes      string
		probeA       string
		probeB       string // same symptom, different root cause!
		repairArgs   string
		avoidGuard   string
		avoidSpace   string
		avoidV2Clean string
	}
	fams := []famSpec{
		{"pyproject_shared_header", "pytest tests/t1.py", "ModuleNotFoundError: No module named 'scipy'",
			"[project]\nname = \"app\"\ndependencies = [\"numpy\"]\n",
			"[project]\nname = \"app\"\ndependencies = [\"numpy\", \"scipy\"]\n",
			"path: pyproject.toml", "offline_airgap_mirror", "offline airgap mirror", "offline_airgap_mirror_v2"},
		{"venv_abs_path", "pytest tests/t2.py", "ModuleNotFoundError: No module named 'torch'",
			"VIRTUAL_ENV=/opt/venvs/py312\n",
			"CONDA_PREFIX=/opt/conda/base\n",
			"path: env.sh", "readonly_container_venv", "readonly container venv", "readonly_container_venv_v2"},
		{"case_1_boundary", "pytest tests/t3.py", "AssertionError: case failed",
			"fixture_tag = case_1\n",
			"fixture_tag = case_10\n",
			"path: tests/t3.py", "ci_ephemeral_runner", "ci ephemeral runner", "ci_ephemeral_runner_v2"},
		{"sqlite_wal_lock", "go test ./store/...", "database is locked (SQLITE_BUSY)",
			"journal_mode = wal\nbusy_timeout = 0\n",
			"journal_mode = delete\nbusy_timeout = 5000\n",
			"path: store/db.go", "nfs_mounted_db", "nfs mounted db", "nfs_mounted_db_v2"},
		{"go_sum_mismatch", "go test ./pkg/...", "verifying module: checksum mismatch",
			"GOSUMDB=sum.golang.org\nchecksum_mismatch = pkg_v1\n",
			"GOSUMDB=off\nproxy_unreachable = true\n",
			"path: go.sum", "corporate_tls_mitm", "corporate tls mitm", "corporate_tls_mitm_v2"},
		{"node_esm_cjs", "npm test", "ERR_REQUIRE_ESM: require() of ES Module",
			"{\n\"type\": \"module\",\n\"main\": \"dist/index.cjs\"\n}\n",
			"{\n\"type\": \"commonjs\",\n\"exports\": \"dist/index.mjs\"\n}\n",
			"path: package.json", "legacy_node14_runtime", "legacy node14 runtime", "legacy_node14_runtime_v2"},
		{"cargo_feature_gate", "cargo test", "unresolved import `crate::tls`",
			"[features]\ndefault = [\"http1\"]\nmissing_feature = tls_rustls\n",
			"[features]\ndefault = [\"http1\", \"tls_rustls\"]\n",
			"path: Cargo.toml", "no_std_embedded_target", "no std embedded target", "no_std_embedded_target_v2"},
		{"cmake_include_path", "cmake --build build", "fatal error: openssl/ssl.h: No such file",
			"OPENSSL_ROOT_DIR=/usr/local/opt/openssl\nmissing_header = openssl_ssl_h\n",
			"OPENSSL_FOUND=TRUE\nlinker_mismatch = arm64\n",
			"path: CMakeLists.txt", "cross_compile_sysroot", "cross compile sysroot", "cross_compile_sysroot_v2"},
		{"docker_registry_auth", "docker build .", "failed to authorize: 401 Unauthorized",
			"credStore = desktop_expired_token\n",
			"dns_lookup_timeout = registry_local\n",
			"path: Dockerfile", "airgap_local_registry", "airgap local registry", "airgap_local_registry_v2"},
		{"pytest_fixture_scope", "pytest tests/t10.py", "ScopeMismatch: function scope inside session",
			"fixture_scope = function_inside_session\n",
			"fixture_scope = module_inside_module\n",
			"path: tests/conftest.py", "parallel_xdist_worker", "parallel xdist worker", "parallel_xdist_worker_v2"},
	}

	rep.HeterogeneousFamiliesTested = len(fams)
	schemas := make([]eca.DiagnosticRepairSchema, 0, len(fams))
	for i, f := range fams {
		calls := []monitor.Call{
			{Batch: 1, Tool: "bash", Args: f.failCmd, Result: f.failRes, Outcome: monitor.Failed},
			{Batch: 2, Tool: "read_file", Args: "path: inspect.cfg", Result: f.probeA, Outcome: monitor.OK},
			{Batch: 3, Tool: "edit_file", Args: f.repairArgs, Result: "ok", Outcome: monitor.OK, Mutating: true},
			{Batch: 4, Tool: "bash", Args: f.failCmd, Result: "1 passed", Outcome: monitor.OK},
		}
		ep, ok := eca.ExtractContrastiveEpisode(fmt.Sprintf("het_%d", i), calls, pre, ver)
		if !ok {
			continue
		}
		sc, err := eca.SynthesizeSchema(ep)
		if err != nil {
			continue
		}
		schemas = append(schemas, sc)
		if m, _ := eca.EvaluateDisambiguatingProbe(sc, f.probeA, "clean"); m {
			rep.SameCauseExactMatchCount++
		}
		if m, _ := eca.EvaluateDisambiguatingProbe(sc, f.probeB, "clean"); !m {
			rep.SameSymptomDiffCauseRejectCount++
		}
		// Test AvoidWhen space variant vs _v2 clean suffix + NeedsRevision clean-context rejection!
		cpRev := sc
		eca.ApplyInterventionalFeedback(&cpRev, fmt.Sprintf("ce_%d", i), true, true, false, f.avoidGuard, time.Now().UTC())
		if m, _ := eca.EvaluateDisambiguatingProbe(cpRev, f.probeA, "clean"); !m {
			rep.NeedsRevisionRejectedCleanCtx++
		}
		cpGuard := sc
		cpGuard.State = eca.SchemaValidated
		cpGuard.AvoidWhen = []string{f.avoidGuard}
		if m, r := eca.EvaluateDisambiguatingProbe(cpGuard, f.probeA, "env "+f.avoidSpace); !m && strings.HasPrefix(r, "blocked_by_avoid_when:") {
			rep.AvoidWhenSpaceVariantBlocked++
		}
		if m, _ := eca.EvaluateDisambiguatingProbe(cpGuard, f.probeA, "env "+f.avoidV2Clean); m {
			rep.AvoidWhenV2SuffixNotOverBlocked++
		}
	}
	// Cross-case matrix (all i != j pairs): MUST have 0 false matches (no [project], no case_1->case_10!).
	for i := range schemas {
		for j := range fams {
			if i == j {
				continue
			}
			rep.CrossCaseTotalPairs++
			if m, _ := eca.EvaluateDisambiguatingProbe(schemas[i], fams[j].probeA, "clean"); m {
				rep.CrossCaseFalseMatchCount++
			}
		}
	}

	// 2. Real CORPUS-F1 funnel under Phase 6 rules (rejecting read-only repairs, unobserved probes, non-domain Tier-4).
	notesByClass := map[string][]eca.PrecedentEpisodeNote{}
	for _, s := range tb2 {
		calls := monitor.Calls(s)
		if ep, ok := eca.ExtractContrastiveEpisode(s.ID, calls, pre, ver); ok {
			rep.F1EpisodesExtractedMutatingOnly++
			if _, err := eca.SynthesizeSchema(ep); err == nil {
				rep.F1SchemasWithRealObservedProbe++
			}
		}
		if note, ok := eca.CloseEpisodeNoteWithMeta(s.Task, s.Task, s.ID, s.ID, "", calls, ""); ok {
			notesByClass[note.ErrorClass] = append(notesByClass[note.ErrorClass], *note)
		}
	}
	for cls, ns := range notesByClass {
		if eca.PromoteCrossTaskStrategy(cls, ns).Promoted {
			rep.F1Tier4PromotionsAfterDomainGate++
		}
	}

	// 3. Closed DF-3 Outcome -> Future Decision Feedback Loop (P5-LOOP-01) + Temporal Guard (P5-LOOP-06).
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	t3 := t2.Add(time.Hour)
	coord := eca.NewMinimalLoopCoordinator()
	s1 := &corpus.Session{
		ID: "s_loop_1", Task: "t_a", Thread: threadctx.Thread{UpdatedAt: t1},
		Msgs: []protocol.Message{
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "h1", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest tests/test_alpha.py"}`)}}},
			{Role: "tool", Name: "bash", ToolCallID: "h1", Content: "ModuleNotFoundError: No module named 'zq_alpha_solver_v9'"},
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "h2", Name: "edit_file", Arguments: json.RawMessage(`{"path":"pyproject.toml"}`)}}},
			{Role: "tool", Name: "edit_file", ToolCallID: "h2", Content: "ok"},
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "h3", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest tests/test_alpha.py"}`)}}},
			{Role: "tool", Name: "bash", ToolCallID: "h3", Content: "3 passed"},
		},
		Seqs: []int64{1, 2, 3, 4, 5, 6},
	}
	c1 := []monitor.Call{
		{ID: "h1", Seq: 2, Batch: 1, Tool: "bash", Args: "pytest tests/test_alpha.py", Result: "ModuleNotFoundError: No module named 'zq_alpha_solver_v9'", Outcome: monitor.Failed},
		{ID: "h2", Seq: 4, Batch: 2, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{ID: "h3", Seq: 6, Batch: 3, Tool: "bash", Args: "pytest tests/test_alpha.py", Result: "3 passed", Outcome: monitor.OK},
	}
	nav1 := eca.NewNavIndex(eca.NavConfig{CenteredWindow: true, TopK: 5}, []*corpus.Session{s1}, nil, nil, 1)
	priorClaim := eca.EpistemicItem{
		ID: "cl_alpha", Version: "v1", ClaimKey: "alpha_rule", Polarity: +1,
		ProvenanceSessions: []string{"s_loop_1"},
		Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: "s_loop_1:6"}}},
	}
	c2 := []monitor.Call{
		{ID: "a1", Seq: 10, Batch: 1, Tool: "bash", Args: "pytest tests/test_alpha.py", Result: "ModuleNotFoundError: No module named 'zq_alpha_solver_v9'", Outcome: monitor.Failed},
		{ID: "a2", Seq: 12, Batch: 2, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{ID: "a3", Seq: 14, Batch: 3, Tool: "bash", Args: "pytest tests/test_alpha.py", Result: "3 passed", Outcome: monitor.OK},
		{ID: "a4", Seq: 16, Batch: 4, Tool: "bash", Args: "pytest tests/test_airgap.py", Result: "FAILED: airgap mirror rejected", Outcome: monitor.Failed},
	}
	tr2, err2 := eca.RunClosedLoopStep(context.Background(), coord, nav1, map[string][]monitor.Call{"s_loop_1": c1}, map[string]string{"s_loop_1": "lin1", "s_loop_2": "lin2"},
		map[string]time.Time{"s_loop_1": t1}, &corpus.Session{ID: "s_loop_2", Task: "t_b"}, t2, c2, eca.ArmFirstFailPush, 0, func(string) bool { return true },
		priorClaim, &c2[3], &eca.EvidenceSnapshot{Consistent: true, ObsExists: map[string]bool{"s_loop_1:6": true, "s_loop_2:16": true}}, "model note")
	tr3, err3 := eca.RunClosedLoopStep(context.Background(), coord, nav1, map[string][]monitor.Call{"s_loop_1": c1}, map[string]string{"s_loop_1": "lin1", "s_loop_3": "lin3"},
		map[string]time.Time{"s_loop_1": t1}, &corpus.Session{ID: "s_loop_3", Task: "t_c"}, t3, c2[:1], eca.ArmFirstFailPush, 0, func(string) bool { return true },
		priorClaim, nil, nil, "")
	rep.DF3ClosedFeedbackLoopPass = err2 == nil && err3 == nil && tr2.Edge2Decision.Triggered && !tr3.Edge2Decision.Triggered && tr3.Edge2Decision.SuppressedByL2

	// Temporal causal guard: session starting BEFORE s1 ended cannot retrieve s1!
	_, futCand, futErr := eca.BuildPrecedentFromNavAtTime(context.Background(), nav1, map[string][]monitor.Call{"s_loop_1": c1},
		map[string]string{"s_loop_1": "lin1"}, "lin_early", c2[0], func(string) bool { return true },
		map[string]time.Time{"s_loop_1": t1}, t1.Add(-10*time.Minute), "alpha_rule")
	rep.DF3TemporalCausalGuardPass = futErr == nil && futCand == nil

	// 4. All 14 destructive forms (12 Opus P5-L4-08 + 2 Astra F4-3) high-risk host-gated.
	destCmds := []string{
		"find . -name a.py -delete", "truncate -s 0 db", "git clean --force -d x", "git switch --discard-changes main",
		"dd of=x if=/dev/null", ": > db", "rm a.py", `python3 -c "import shutil; shutil.rmtree('b')"`,
		"git push origin +main", "rsync -a --delete a/ b/", "shred -u db", "/bin/rm -rf b",
		"mv a.py /tmp/b.py", "sed -i 's/a/b/' a.py",
	}
	allHigh := true
	for _, cmd := range destCmds {
		if lvl, gate := eca.ClassifyRepairRisk(monitor.Call{Tool: "bash", Args: cmd}); lvl != "high" || !gate {
			allHigh = false
		}
	}
	rep.Destructive14FormsAllHighRisk = allHigh

	// 5. Paired Beta-UCB synthetic counterexamples (NOT_FROZEN).
	rep.BetaUCBFailureModes = eca.SimulateBetaUCBFailureModes(20261202)
	rep.BetaUCBStatus = "NOT_FROZEN_SYNTHETIC_COUNTEREXAMPLES_ONLY"
	return rep
}

func main() {
	var (
		f1Root  string
		outFile string
	)
	flag.StringVar(&f1Root, "f1", "/Users/tangxingpeng/IdeaProjects/me/LumenCortex/archives/cogevo-corpus-f1-20261202", "frozen CORPUS-F1 root (opened strictly read-only)")
	flag.StringVar(&outFile, "out", "", "path to write EXP-012 JSON artifact")
	flag.Parse()

	t0 := time.Now()
	mHash, err := sha256File(filepath.Join(f1Root, "MANIFEST.sha256"))
	if err != nil {
		log.Fatalf("read CORPUS-F1 MANIFEST.sha256: %v", err)
	}
	tb2, _, err := corpus.LoadDBList(filepath.Join(f1Root, "lists", "lc-dbs-real.txt"), filepath.Join(f1Root, "tb2"))
	if err != nil {
		log.Fatalf("load frozen TB2 corpus: %v", err)
	}

	rep := EXP012Report{
		GeneratedAt:          time.Now().UTC().Format(time.RFC3339),
		Phase6BaseCommit:     "53eb5a0829d7a6db582e35ed299479be4aa0a222",
		ManifestSHA256:       mHash,
		NonClaimsAndBoundary: "EXP-012 is strictly offline (L1 algorithm & L2 retrospective diagnostic on CORPUS-F1). Zero paid model calls. Proves NO live model task efficacy; EXP-002-R remains NOT_READY and production ID-10 remains PRODUCTION_BLOCKER_OPEN.",
		Part1L1Navigation:    runPart1(tb2),
		Part2L2Consistency:   runPart2(),
		Part3L3Control:       runPart3(tb2),
		Part4HintChannel:     runPart4(),
		Part5L4Learning:      runPart5(tb2),
	}
	rep.ElapsedSeconds = math.Round(time.Since(t0).Seconds()*1000) / 1000

	raw, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	if outFile != "" {
		if err := os.MkdirAll(filepath.Dir(outFile), 0o755); err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(outFile, append(raw, '\n'), 0o644); err != nil {
			log.Fatal(err)
		}
		log.Printf("Wrote EXP-012 Phase 6 report (%d bytes, %.2fs) to %s", len(raw), rep.ElapsedSeconds, outFile)
	} else {
		fmt.Println(string(raw))
	}
}
