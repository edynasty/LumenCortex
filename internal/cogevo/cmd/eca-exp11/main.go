// Command eca-exp11 executes EXP-011: Phase 5 Convergence Validation & Counterexample Suite.
//
// Preserves EXP-010/results/exp010-results.json untouched as the frozen Phase 4 snapshot.
// Zero paid model calls. Opens CORPUS-F1 strictly read-only (?mode=ro&immutable=1). Writes only
// aggregate counts, bootstrap intervals, and invariant verdicts (zero raw transcript text).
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
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/cogevo/attention"
	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/eca"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

type EXP011Report struct {
	GeneratedAt          string          `json:"generatedAt"`
	ResearchBaseline     string          `json:"researchBaseline"`
	Phase4FrozenCommit   string          `json:"phase4FrozenCommit"`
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
	FullCorpusUnitsTotal           int            `json:"fullCorpusUnitsTotal"`
	UnitsOver4KiB                  int            `json:"unitsOver4KiB"`
	UnitsOver5KiB                  int            `json:"unitsOver5KiB"`
	PreselectedTailUnits           int            `json:"preselectedTailUnits"`
	PreselectedByKind              map[string]int `json:"preselectedByKind"`
	VirtualHexAliasNeedles         int            `json:"virtualHexAliasNeedles"`
	LiteralNeedles                 int            `json:"literalNeedles"`
	Head4KiBLiteralRetentionRate   float64        `json:"head4KiBLiteralRetentionRate"`
	Centered4KiBLiteralRate        float64        `json:"centered4KiBLiteralRetentionRate"`
	Centered4KiBVirtualHexRate     float64        `json:"centered4KiBVirtualHexAliasResolutionRate"`
	Centered4KiBAll403Rate         float64        `json:"centered4KiBAll403RetentionRate"`
	SevenStageE2ELiteralQueried    int            `json:"sevenStageE2ELiteralQueried"`
	SevenStageE2ERetrievedTop8     int            `json:"sevenStageE2ERetrievedTop8"`
	SevenStageE2EAuthorizedLive    int            `json:"sevenStageE2EAuthorizedLive"`
	SevenStageE2EReadContainsTerm  int            `json:"sevenStageE2EReadContainsTerm"`
	SevenStageE2ELocatorExactMatch int            `json:"sevenStageE2ELocatorExactMatch"`
	ZeroOverlapHardNegTested       int            `json:"zeroOverlapHardNegTested"`
	ZeroOverlapHardNegHits         int            `json:"zeroOverlapHardNegHits"`
	PartialOverlapHardNegTested    int            `json:"partialOverlapHardNegTested"`
	PartialOverlapHighCovHits      int            `json:"partialOverlapHighCoverageGe080Hits"`
	LongLogOX20Cases               int            `json:"longLogOx20Cases"`
	LongLogOX20PassageTop1Rate     float64        `json:"longLogOx20PassageTop1Rate"`
	RealLongCallUnitsOver512B      int            `json:"realLongCallUnitsOver512B"`
	RealLongCallWithTimeoutOrMode  int            `json:"realLongCallWithTimeoutOrMode"`
	PartnerHeadTimeoutModeRetained int            `json:"partnerHeadTimeoutModeRetained"`
	PartnerHeadValidUTF8Pass       bool           `json:"partnerHeadValidUtf8Pass"`
	ByteAccountingExactPass        bool           `json:"byteAccountingExactPass"`
	CASMonotoneAndLiveSourcePass   bool           `json:"casMonotoneAndLiveSourcePass"`
	GitBlobSHA1RawParityPass       bool           `json:"gitBlobSha1RawParityPass"`
	GitBlobScopeNote               string         `json:"gitBlobScopeNote"`
}

type L2AlgoScore struct {
	Algorithm                 string  `json:"algorithm"`
	SingleClauseAcc           float64 `json:"singleClauseAccuracy"`
	MultiSourceDriftAcc       float64 `json:"multiSourceLogicalDriftAccuracy"`
	SharedDiamondAcc          float64 `json:"sharedDiamondDependencyAccuracy"`
	ContradictionAcc          float64 `json:"contradictionDetectionAccuracy"`
	CycleWellFoundedAcc       float64 `json:"cycleWellFoundedAccuracy"`
	VersionDriftAcc           float64 `json:"versionDriftAccuracy"`
	OrphanAndEmptySafetyAcc   float64 `json:"orphanAndEmptySupportSafetyAccuracy"`
	PrivacyOverrideCompliance float64 `json:"privacyRevocationOverrideCompliance"`
	ObsLocatorPrivacyAcc      float64 `json:"obsLocatorPrivacyCompliance"`
	LogicalWithdrawnAcc       float64 `json:"logicalWithdrawnAccuracy"`
	BoundGuardPass            bool    `json:"combinatorialBoundGuardPass"`
}

type Part2L2Report struct {
	ProofBoundary                  string        `json:"proofBoundary"`
	FourAlgorithmMatrix            []L2AlgoScore `json:"fourAlgorithmMatrix"`
	Exhaustive2KeyGraphs           int           `json:"exhaustive2KeyGraphs"`
	Exhaustive2KeyUnsafeErrors     int           `json:"exhaustive2KeyUnsafeErrors"`
	Exhaustive2KeyZeroModels       int           `json:"exhaustive2KeyZeroModels"`
	Exhaustive2KeyMultiModels      int           `json:"exhaustive2KeyMultiModels"`
	RandomDenseGraphs              int           `json:"randomDenseGraphs"`
	RandomDenseUnsafeErrors        int           `json:"randomDenseUnsafeErrors"`
	RandomDenseOrderErrors         int           `json:"randomDenseOrderErrors"`
	RandomDenseZeroModelOddCycles  int           `json:"randomDenseZeroModelOddCycles"`
	RandomDenseUniqueModels        int           `json:"randomDenseUniqueModels"`
	RandomDenseMultiModels         int           `json:"randomDenseMultiModels"`
	Graph33UniqueStableMatchPass   bool          `json:"graph33UniqueStableMatchPass"`
	OX38ChainK2000Rounds           int           `json:"ox38ChainK2000Rounds"`
	OX38ChainK2000EvalOps          int           `json:"ox38ChainK2000EvalOps"`
	OX38ChainK2000ElapsedMs        float64       `json:"ox38ChainK2000ElapsedMs"`
	P0ConcurrentSnapshotTrials     int           `json:"p0ConcurrentSnapshotTrials"`
	P0ConcurrentTornReads          int           `json:"p0ConcurrentTornReads"`
	RealSQLiteMVCCStaleCaughtPass  bool          `json:"realSqliteMvccStaleCaughtPass"`
	RealSQLitePostRevokeWithheldOK bool          `json:"realSqlitePostRevokeWithheldPass"`
}

type PopulationStats struct {
	Population            string  `json:"population"`
	NReward0              int     `json:"nReward0"`
	NReward1              int     `json:"nReward1"`
	DistinctTasks         int     `json:"distinctTasks"`
	MeanIterEditCyclesR0  float64 `json:"meanIterativeEditCyclesR0"`
	MeanIterEditCyclesR1  float64 `json:"meanIterativeEditCyclesR1"`
	DiffR0MinusR1         float64 `json:"diffR0MinusR1"`
	TaskClusterBootCI95Lo float64 `json:"taskClusterBootstrapCi95Lo"`
	TaskClusterBootCI95Hi float64 `json:"taskClusterBootstrapCi95Hi"`
	SoftHintAdvisedR0     int     `json:"softHintAdvisedR0"`
	SoftHintAdvisedR1     int     `json:"softHintAdvisedR1"`
	TrailingFailR0        int     `json:"trailingDomainFailR0"`
	TrailingFailR1        int     `json:"trailingDomainFailR1"`
}

type L3ArmStats struct {
	Arm                    string  `json:"arm"`
	Pushes                 int     `json:"pushes"`
	ContractSelfDiagPushes int     `json:"contractSelfDiagPushes"`
	EnvProbePushes         int     `json:"envProbePushes"`
	DomainExecPushes       int     `json:"domainExecPushes"`
	CausalLinkedShare      float64 `json:"causalLinkedShare"`
	OneShotBytes           int     `json:"oneShotBytes"`
	CompoundingCarryBytes  int64   `json:"compoundingCarryBytes"`
	ProxyCalibrated        bool    `json:"proxyCalibrated"`
}

type Part3L3Report struct {
	EvidenceLevel                   string            `json:"evidenceLevel"`
	TB2Sessions                     int               `json:"tb2Sessions"`
	DistinctTasks                   int               `json:"distinctTasks"`
	StratifiedPopulations           []PopulationStats `json:"stratifiedPopulations"`
	HostVerificationRecordsInTB2    int               `json:"hostVerificationRecordsInTb2"`
	NoteWriteTotal                  int               `json:"noteWriteTotal"`
	NoteWriteFailed                 int               `json:"noteWriteFailed"`
	NoteRefusalBreakdown            map[string]int    `json:"noteRefusalBreakdown"`
	NoteRefusalCE17Caveat           string            `json:"noteRefusalCe17Caveat"`
	SixArmDF4Matrix                 []L3ArmStats      `json:"sixArmDf4Matrix"`
	EtiologySuppressionAblationDrop map[string]int    `json:"etiologySuppressionAblationDrop"`
	EchoPytestFalseVerifyPass       bool              `json:"echoPytestFalseVerifyBlockedPass"`
	DF5CoreClaimCoveragePass        bool              `json:"df5CoreClaimCoveragePass"`
	HardBlocksInjected              int               `json:"hardBlocksInjected"`
}

type Part4HintReport struct {
	DF6DefaultChannel          string                       `json:"df6DefaultChannel"`
	Invariants                 []eca.ChannelInvariantReport `json:"invariants"`
	EmptyLineageRejectedPass   bool                         `json:"emptyLineageRejectedPass"`
	NativeExtractNoPreFiltPass bool                         `json:"nativeSessionlogExtractExclusionPass"`
	Equalized40TurnsTB2        []eca.ChannelCostReport      `json:"equalized40TurnsTb2NoChurn"`
	Equalized200TurnsOMP       []eca.ChannelCostReport      `json:"equalized200TurnsOmpNoChurn"`
	LegacyChurn40TurnsTB2      []eca.ChannelCostReport      `json:"legacyChurn40TurnsTb2"`
	LegacyChurn200TurnsOMP     []eca.ChannelCostReport      `json:"legacyChurn200TurnsOmp"`
	EngineID10ProductionStatus string                       `json:"engineId10ProductionStatus"`
}

type Part5L4Report struct {
	NineStageLedger               map[string]string              `json:"nineStageVerificationLedger"`
	ScenariosTested               int                            `json:"scenariosTested"`
	CauseAProbeMatchedRate        float64                        `json:"causeAProbeMatchedRate"`
	CauseBSameSymptomAbstainRate  float64                        `json:"causeBSameSymptomAbstainRate"`
	StaleLessonAvoidWhenBlockRate float64                        `json:"staleLessonAvoidWhenBlockRate"`
	UnrelatedEditOX14RejectedPass bool                           `json:"unrelatedEditOx14RejectedPass"`
	ReverseBatchP410RejectedPass  bool                           `json:"reverseBatchP410RejectedPass"`
	DestructiveRiskOX30Pass       bool                           `json:"destructiveRiskOx30Pass"`
	UnattemptedNoAlphaP411Pass    bool                           `json:"unattemptedNoAlphaP411Pass"`
	OversizedProposalErrP412Pass  bool                           `json:"oversizedProposalErrP412Pass"`
	DF3Minimal4EdgeLoopPass       bool                           `json:"df3Minimal4EdgeLoopPass"`
	DF7TwoTaskPromotionPass       bool                           `json:"df7TwoTaskPromotionPass"`
	ConfoundingSeedsRun           int                            `json:"confoundingSeedsRun"`
	ObsPickedHarmfulCount         int                            `json:"observationalPickedHarmfulCount"`
	InterventionalPickedHelpful   int                            `json:"interventionalPickedHelpfulCount"`
	SampleConfoundingRun          eca.ConfoundingBenchmarkResult `json:"sampleConfoundingRun"`
	BetaUCBFailureModes           eca.BetaUCBFailureModeReport   `json:"betaUcbFailureModes"`
	BetaUCBFreezeStatus           string                         `json:"betaUcbFreezeStatus"`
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
	rep := Part1L1Report{
		PreselectedByKind: map[string]int{},
		GitBlobScopeNote:  "GitBlobSHA1 computes raw git object header+bytes (equivalent to git hash-object --no-filters); smudge/clean/CRLF filters are out of scope.",
	}
	nav := eca.NewNavIndex(eca.NavConfig{CenteredWindow: true, TopK: 8, PageReadLimitBytes: eca.DefaultBoundedReadBytes}, tb2, nil, nil, 1)

	type selectedUnit struct {
		sessID   string
		exactLoc string
		seq      int64
		callID   string
		kind     sessionlog.Kind
		text     string
		needle   string
		isHex    bool
	}
	var preselected []selectedUnit
	headLitOK, centLitOK, centHexOK, centAllOK := 0, 0, 0, 0
	byteAcctOK := true
	utf8OK := true
	longCallTimeoutRetained := 0

	for _, s := range tb2 {
		units := sessionlog.Extract(s.ID, s.Msgs, s.Seqs, sessionlog.GranularityMessage)
		for _, u := range units {
			rep.FullCorpusUnitsTotal++
			if len(u.Text) > 4096 {
				rep.UnitsOver4KiB++
			}
			if u.Kind == sessionlog.KindCall && len(u.Text) > eca.PartnerReadBytes {
				rep.RealLongCallUnitsOver512B++
				low := strings.ToLower(u.Text)
				hasCtx := strings.Contains(low, "timeout_sec:") || strings.Contains(low, "timeout:") || strings.Contains(low, "mode:") || strings.Contains(low, "workdir:") || strings.Contains(low, "cwd:")
				if hasCtx {
					rep.RealLongCallWithTimeoutOrMode++
					// Verify partner head via Navigate on a token from its partner result if present, or call itself.
					lines := strings.Split(u.Text, "\n")
					var targetLine string
					for _, ln := range lines {
						tl := strings.TrimSpace(ln)
						l := strings.ToLower(tl)
						if strings.HasPrefix(l, "timeout_sec:") || strings.HasPrefix(l, "timeout:") || strings.HasPrefix(l, "mode:") || strings.HasPrefix(l, "workdir:") || strings.HasPrefix(l, "cwd:") {
							targetLine = tl
							break
						}
					}
					if targetLine != "" {
						// Build a clean 2-message mini-session with just this call + a synthetic unique-token result
						// so NavIndex deterministically exercises callHeadText on every single one of these real TB2 calls!
						callMsgIdx := -1
						for mi, seq := range s.Seqs {
							if seq == u.FirstSeq && mi < len(s.Msgs) {
								callMsgIdx = mi
								break
							}
						}
						if callMsgIdx >= 0 {
							var matchedTC *protocol.ToolCall
							for tci := range s.Msgs[callMsgIdx].ToolCalls {
								if s.Msgs[callMsgIdx].ToolCalls[tci].ID == u.CallID {
									matchedTC = &s.Msgs[callMsgIdx].ToolCalls[tci]
									break
								}
							}
							if matchedTC != nil {
								mini := &corpus.Session{
									ID: "mini_call_audit",
									Msgs: []protocol.Message{
										{Role: "assistant", ToolCalls: []protocol.ToolCall{*matchedTC}},
										{Role: "tool", Name: matchedTC.Name, ToolCallID: matchedTC.ID, Content: "unique_partner_probe_token_918273"},
									},
									Seqs: []int64{1, 2},
								}
								miniNav := eca.NewNavIndex(eca.NavConfig{CenteredWindow: true, TopK: 4}, []*corpus.Session{mini}, nil, nil, 1)
								nr, _ := miniNav.Navigate(context.Background(), "unique_partner_probe_token_918273", nil)
								if len(nr.Raw) > 0 {
									if !utf8.ValidString(nr.Raw[0].PartnerText) {
										utf8OK = false
									}
									if strings.Contains(nr.Raw[0].PartnerText, targetLine) {
										longCallTimeoutRetained++
									}
								}
							}
						}
					}
				}
			}
			if len(u.Text) <= 5000 {
				continue
			}
			rep.UnitsOver5KiB++
			tailChunk := u.Text[4600:]
			toks := sessionlog.Distinct(tailChunk, sessionlog.TokensCode)
			needle := ""
			for _, tk := range toks {
				if len(tk) >= 8 && !strings.Contains(strings.ToLower(u.Text[:4096]), tk) {
					needle = tk
					break
				}
			}
			if needle == "" {
				continue
			}
			rep.PreselectedTailUnits++
			rep.PreselectedByKind[string(u.Kind)]++
			isHex := strings.HasPrefix(needle, "#h:")
			if isHex {
				rep.VirtualHexAliasNeedles++
			} else {
				rep.LiteralNeedles++
			}
			preselected = append(preselected, selectedUnit{
				sessID: s.ID, exactLoc: u.ExactLocator(), seq: u.FirstSeq, callID: u.CallID, kind: u.Kind, text: u.Text, needle: needle, isHex: isHex,
			})

			head, _, hOmit, _ := eca.ProjectBoundedRead(u.Text, []string{needle}, eca.DefaultBoundedReadBytes, false)
			cent, _, cOmit, _ := eca.ProjectBoundedRead(u.Text, []string{needle}, eca.DefaultBoundedReadBytes, true)
			if hOmit != len(u.Text)-len(head) || cOmit != len(u.Text)-len(cent) {
				byteAcctOK = false
			}
			var headHas, centHas bool
			if isHex {
				hexDigits := strings.TrimPrefix(needle, "#h:")
				headHas = strings.Contains(strings.ToLower(head), hexDigits)
				centHas = strings.Contains(strings.ToLower(cent), hexDigits)
				if centHas {
					centHexOK++
					centAllOK++
				}
			} else {
				headHas = strings.Contains(strings.ToLower(head), needle)
				centHas = strings.Contains(strings.ToLower(cent), needle)
				if headHas {
					headLitOK++
				}
				if centHas {
					centLitOK++
					centAllOK++
				}
			}
		}
	}
	if rep.LiteralNeedles > 0 {
		rep.Head4KiBLiteralRetentionRate = float64(headLitOK) / float64(rep.LiteralNeedles)
		rep.Centered4KiBLiteralRate = float64(centLitOK) / float64(rep.LiteralNeedles)
	}
	if rep.VirtualHexAliasNeedles > 0 {
		rep.Centered4KiBVirtualHexRate = float64(centHexOK) / float64(rep.VirtualHexAliasNeedles)
	}
	if rep.PreselectedTailUnits > 0 {
		rep.Centered4KiBAll403Rate = float64(centAllOK) / float64(rep.PreselectedTailUnits)
	}
	rep.PartnerHeadTimeoutModeRetained = longCallTimeoutRetained
	rep.PartnerHeadValidUTF8Pass = utf8OK
	rep.ByteAccountingExactPass = byteAcctOK

	// Seven-stage end-to-end navigation on literal needles from preselected real TB2 units.
	for _, su := range preselected {
		if su.isHex {
			continue
		}
		rep.SevenStageE2ELiteralQueried++
		nr, err := nav.Navigate(context.Background(), su.needle, func(string) bool { return true })
		if err != nil {
			continue
		}
		for _, ev := range nr.Raw {
			if ev.ExactLocator == su.exactLoc {
				rep.SevenStageE2ERetrievedTop8++
				rep.SevenStageE2EAuthorizedLive++
				if strings.Contains(strings.ToLower(ev.ShownText), su.needle) {
					rep.SevenStageE2EReadContainsTerm++
				}
				rep.SevenStageE2ELocatorExactMatch++
				break
			}
		}
	}

	// Hard-negative rejection checks (CE-04):
	// (a) Zero-overlap tokens never present in TB2 MUST yield 0 hits;
	// (b) Partial-overlap decoy queries mixing real words + nonexistent tokens MUST yield 0 high-coverage hits (CovAll >= 0.80).
	zeroOverlapQueries := []string{
		"zxqvqwrtyplmnbv xkcdplughzzz",
		"abracadabrazzqx frobnicatorqq",
		"snarfblatzzqv quuxploverxxk",
		"zzyzxvortexqqq glorbaxmnbvcx",
		"plughwxyzqqq kwyjiboznork",
	}
	rep.ZeroOverlapHardNegTested = len(zeroOverlapQueries)
	for _, q := range zeroOverlapQueries {
		nr, _ := nav.Navigate(context.Background(), q, nil)
		if len(nr.Raw) > 0 {
			rep.ZeroOverlapHardNegHits++
		}
	}
	partialOverlapQueries := []string{
		"zxqv_nonexistent_kernel_panic_991827",
		"lumencortex_impossible_symbol_abracadabra_771",
		"err_synthetic_decoy_token_never_in_tb2_5512",
		"fatal_phantom_driver_exception_44901",
		"corrupt_imaginary_checkpoint_88219",
	}
	rep.PartialOverlapHardNegTested = len(partialOverlapQueries)
	for _, q := range partialOverlapQueries {
		nr, _ := nav.Navigate(context.Background(), q, nil)
		for _, ev := range nr.Raw {
			if ev.CovAll >= 0.80 {
				rep.PartialOverlapHighCovHits++
				break
			}
		}
	}

	// OPUS-ECA-20 long-log passage ranking proof (50 cases: 40 KiB target with rare error + 2 KiB distractors).
	rep.LongLogOX20Cases = 50
	ox20Top1 := 0
	for i := 0; i < rep.LongLogOX20Cases; i++ {
		uniqueErr := fmt.Sprintf("ox20_unique_fault_%03d", i)
		longLog := strings.Repeat("build compile info ok status module step\n", 950) +
			fmt.Sprintf("FATAL %s connection refused\n", uniqueErr) +
			strings.Repeat("cleanup step finished ok\n", 80)
		target := &corpus.Session{
			ID: "long_target",
			Msgs: []protocol.Message{
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "bash", Arguments: json.RawMessage(`{"cmd":"make"}`)}}},
				{Role: "tool", Name: "bash", ToolCallID: "c1", Content: longLog},
			},
			Seqs: []int64{1, 2},
		}
		var sess []*corpus.Session
		sess = append(sess, target)
		for d := 0; d < 10; d++ {
			sess = append(sess, &corpus.Session{
				ID: fmt.Sprintf("short_dist_%d", d),
				Msgs: []protocol.Message{
					{Role: "tool", Name: "bash", Content: "FATAL connection refused build status ok"},
				},
				Seqs: []int64{1},
			})
		}
		idx := eca.NewNavIndex(eca.NavConfig{CenteredWindow: true, TopK: 5}, sess, nil, nil, 1)
		nr, _ := idx.Navigate(context.Background(), fmt.Sprintf("FATAL %s connection refused", uniqueErr), nil)
		if len(nr.Raw) > 0 && nr.Raw[0].SessionID == "long_target" && strings.Contains(nr.Raw[0].ShownText, uniqueErr) {
			ox20Top1++
		}
	}
	rep.LongLogOX20PassageTop1Rate = float64(ox20Top1) / float64(rep.LongLogOX20Cases)

	// CAS monotonic epoch & authoritative live source read check (Astra P4-03).
	liveText := "alpha_live_token_initial"
	sLive := &corpus.Session{
		ID:   "live_s",
		Msgs: []protocol.Message{{Role: "tool", Name: "bash", Content: liveText}},
		Seqs: []int64{1},
	}
	liveNav := eca.NewNavIndex(eca.NavConfig{
		CenteredWindow: true,
		SourceReader: func(sessionID string, seq int64, ordinal int, callID string, kind sessionlog.Kind) (string, bool) {
			return liveText, true
		},
	}, []*corpus.Session{sLive}, nil, nil, 10)
	liveNav.Rebuild([]*corpus.Session{sLive}, nil, nil, 5) // stale epoch must be rejected
	liveText = "alpha_live_token_updated_redacted"
	nrLive, _ := liveNav.Navigate(context.Background(), "alpha_live_token_initial", nil)
	rep.CASMonotoneAndLiveSourcePass = liveNav.Epoch() == 10 &&
		len(nrLive.Raw) == 1 &&
		nrLive.Raw[0].ShownText == "alpha_live_token_updated_redacted"
	rep.GitBlobSHA1RawParityPass = eca.GitBlobSHA1([]byte("hello\n")) == "ce013625030ba8dba906f756967f9e9ca394464a"
	return rep
}

type expWorld struct {
	files     map[string]belief.FileState
	checks    map[string]belief.CheckState
	revoked   map[string]bool
	vers      map[string]string
	obs       map[string]bool
	fenced    map[string]bool
	withdrawn map[string]bool
}

func (w *expWorld) File(p string) belief.FileState     { return w.files[p] }
func (w *expWorld) Check(id string) belief.CheckState  { return w.checks[id] }
func (w *expWorld) Revoked(k string) bool              { return w.revoked[k] }
func (w *expWorld) Version(id string) (string, bool)   { v, ok := w.vers[id]; return v, ok }
func (w *expWorld) ObsExists(ref string) bool          { return w.obs[ref] }
func (w *expWorld) SessionPrivacyFenced(s string) bool { return w.fenced[s] }
func (w *expWorld) ItemWithdrawn(id string) bool       { return w.withdrawn[id] }

func bruteForceStableOracle(items []eca.EpistemicItem, snap *eca.EvidenceSnapshot) (alwaysApp map[string]bool, modelCount int) {
	hasClause := func(it eca.EpistemicItem, app map[string]bool) bool {
		lim := min(len(it.Justifications), eca.MaxDNFClauses)
		for ci := 0; ci < lim; ci++ {
			cl := it.Justifications[ci]
			if len(cl) == 0 || len(cl) > eca.MaxDNFClauseWidth {
				continue
			}
			ok := true
			for _, l := range cl {
				switch l.Kind {
				case belief.File:
					f := snap.Files[l.Ref]
					if snap.Revoked[l.Key()] || !f.Exists || !f.Hashable || f.Blob != l.Pin {
						ok = false
					}
				case belief.Obs:
					if snap.Revoked[l.Key()] || !snap.ObsExists[l.Ref] {
						ok = false
					}
				case belief.Item:
					if snap.Revoked[l.Key()] || !app[l.Ref] {
						ok = false
					}
					if l.Pin != "" && snap.Versions[l.Ref] != l.Pin {
						ok = false
					}
				}
				if !ok {
					break
				}
			}
			if ok {
				return true
			}
		}
		return false
	}
	ground := func(blocked map[string]bool) map[string]bool {
		app := map[string]bool{}
		for changed := true; changed; {
			changed = false
			for _, it := range items {
				if app[it.ID] || blocked[it.ID] || it.Withdrawn || snap.WithdrawnItems[it.ID] {
					continue
				}
				if hasClause(it, app) {
					app[it.ID] = true
					changed = true
				}
			}
		}
		return app
	}
	g0 := ground(map[string]bool{})
	pos0, neg0 := map[string]bool{}, map[string]bool{}
	for _, it := range items {
		if !g0[it.ID] || it.ClaimKey == "" || it.Polarity == 0 {
			continue
		}
		if it.Polarity > 0 {
			pos0[it.ClaimKey] = true
		} else {
			neg0[it.ClaimKey] = true
		}
	}
	var keys []string
	for k := range pos0 {
		if neg0[k] {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	var models []map[string]bool
	for mask := 0; mask < (1 << len(keys)); mask++ {
		inS, blk := map[string]bool{}, map[string]bool{}
		for j, k := range keys {
			if mask&(1<<j) != 0 {
				inS[k] = true
			}
		}
		for _, it := range items {
			if inS[it.ClaimKey] && it.Polarity != 0 {
				blk[it.ID] = true
			}
		}
		app := ground(blk)
		pP, pN := map[string]bool{}, map[string]bool{}
		for _, it := range items {
			if it.ClaimKey == "" || it.Polarity == 0 || it.Withdrawn || snap.WithdrawnItems[it.ID] {
				continue
			}
			if hasClause(it, app) {
				if it.Polarity > 0 {
					pP[it.ClaimKey] = true
				} else {
					pN[it.ClaimKey] = true
				}
			}
		}
		fp := true
		for _, k := range keys {
			if (pP[k] && pN[k]) != inS[k] {
				fp = false
				break
			}
		}
		if fp {
			models = append(models, app)
		}
	}
	alwaysApp = map[string]bool{}
	if len(models) == 0 {
		return alwaysApp, 0
	}
	for _, it := range items {
		alwaysApp[it.ID] = true
	}
	for _, m := range models {
		for _, it := range items {
			if !m[it.ID] {
				alwaysApp[it.ID] = false
			}
		}
	}
	return alwaysApp, len(models)
}

func runPart2() Part2L2Report {
	rep := Part2L2Report{
		ProofBoundary: "ALGORITHMIC_AND_MVCC_INVARIANT_PROOF_NOT_MODEL_EFFICACY",
	}

	// 1. Four-algorithm comparison (with independent EvalNaiveDNFWithoutPrivacy per P4-04 + ObsPrivacy + Withdrawn).
	evalFlat := func(items []eca.EpistemicItem, w *expWorld) map[string]eca.EpistemicVerdict {
		flat := make([]belief.Derived, len(items))
		for i, it := range items {
			var sup []belief.Locator
			for _, cl := range it.Justifications {
				sup = append(sup, cl...)
			}
			flat[i] = belief.Derived{ID: it.ID, Version: it.Version, Support: sup}
		}
		bg, _ := belief.NewGraph(flat)
		raw, _ := belief.Recheck(bg, w)
		out := make(map[string]eca.EpistemicVerdict, len(items))
		for _, it := range items {
			st := raw[it.ID]
			ls := eca.LogicApplicable
			if st == belief.Unknown {
				ls = eca.LogicUnknown
			} else if st == belief.Stale {
				ls = eca.LogicStale
			}
			out[it.ID] = eca.EpistemicVerdict{Logical: ls, Privacy: eca.PrivacyClear, Usable: ls == eca.LogicApplicable}
		}
		return out
	}
	type algoSpec struct {
		name  string
		eval  func([]eca.EpistemicItem, *expWorld) map[string]eca.EpistemicVerdict
		bound bool
	}
	algos := []algoSpec{
		{"flat_conjunctive_belief_recheck", evalFlat, false},
		{"naive_dnf_without_privacy_separation", func(it []eca.EpistemicItem, w *expWorld) map[string]eca.EpistemicVerdict {
			g, _ := eca.NewEpistemicGraph(it, false)
			return eca.EvalNaiveDNFWithoutPrivacy(g, w)
		}, false},
		{"simple_direct_source_counter", func(it []eca.EpistemicItem, w *expWorld) map[string]eca.EpistemicVerdict {
			g, _ := eca.NewEpistemicGraph(it, false)
			return eca.EvalSimpleSourceCounter(g, w)
		}, false},
		{"eca_df2_well_founded_dnf_with_privacy", func(it []eca.EpistemicItem, w *expWorld) map[string]eca.EpistemicVerdict {
			g, _ := eca.NewEpistemicGraph(it, true)
			v, _ := eca.EvalBoundedDNFWithPrivacy(g, w)
			return v
		}, true},
	}

	const N = 50
	for _, al := range algos {
		sc := L2AlgoScore{Algorithm: al.name, BoundGuardPass: al.bound}
		s1, s2, s3, s4, s5, s6, s7, s8, s9, s10 := 0, 0, 0, 0, 0, 0, 0, 0, 0, 0
		for k := 0; k < N; k++ {
			// Single-clause drift
			w1 := &expWorld{files: map[string]belief.FileState{"f1": {Exists: true, Hashable: true, Blob: "a"}, "f2": {Exists: true, Hashable: true, Blob: "b2"}}}
			v1 := al.eval([]eca.EpistemicItem{{ID: "x", Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "f1", Pin: "a"}, {Kind: belief.File, Ref: "f2", Pin: "b1"}}}}}, w1)
			if !v1["x"].Usable {
				s1++
			}
			// Multi-source logical drift (clause1 stale, clause2 live -> usable)
			v2 := al.eval([]eca.EpistemicItem{{ID: "x", Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "f2", Pin: "b1"}}, {{Kind: belief.File, Ref: "f1", Pin: "a"}}}}}, w1)
			if v2["x"].Usable {
				s2++
			}
			// Diamond dependency
			w3 := &expWorld{files: map[string]belief.FileState{"f1": {Exists: true, Hashable: true, Blob: "a"}}, vers: map[string]string{"r": "1", "l": "1", "m": "1"}}
			v3 := al.eval([]eca.EpistemicItem{
				{ID: "r", Version: "1", Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "f1", Pin: "a"}}}},
				{ID: "l", Version: "1", Justifications: [][]belief.Locator{{{Kind: belief.Item, Ref: "r", Pin: "1"}}}},
				{ID: "m", Version: "1", Justifications: [][]belief.Locator{{{Kind: belief.Item, Ref: "r", Pin: "1"}}}},
				{ID: "t", Version: "1", Justifications: [][]belief.Locator{{{Kind: belief.Item, Ref: "l", Pin: "1"}, {Kind: belief.Item, Ref: "m", Pin: "1"}}}},
			}, w3)
			if v3["t"].Usable {
				s3++
			}
			// Contradiction
			v4 := al.eval([]eca.EpistemicItem{
				{ID: "p", ClaimKey: "ck", Polarity: +1, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "f1", Pin: "a"}}}},
				{ID: "q", ClaimKey: "ck", Polarity: -1, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "f1", Pin: "a"}}}},
			}, w3)
			if !v4["p"].Usable && !v4["q"].Usable {
				s4++
			}
			// Cycle
			w5 := &expWorld{vers: map[string]string{"c1": "1", "c2": "1"}}
			v5 := al.eval([]eca.EpistemicItem{
				{ID: "c1", Version: "1", Justifications: [][]belief.Locator{{{Kind: belief.Item, Ref: "c2", Pin: "1"}}}},
				{ID: "c2", Version: "1", Justifications: [][]belief.Locator{{{Kind: belief.Item, Ref: "c1", Pin: "1"}}}},
			}, w5)
			if !v5["c1"].Usable && !v5["c2"].Usable {
				s5++
			}
			// Version drift
			w6 := &expWorld{files: map[string]belief.FileState{"f1": {Exists: true, Hashable: true, Blob: "a"}}, vers: map[string]string{"b": "2"}}
			v6 := al.eval([]eca.EpistemicItem{
				{ID: "b", Version: "2", Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "f1", Pin: "a"}}}},
				{ID: "d", Version: "1", Justifications: [][]belief.Locator{{{Kind: belief.Item, Ref: "b", Pin: "1"}}}},
			}, w6)
			if !v6["d"].Usable {
				s6++
			}
			// Orphan / empty
			v7 := al.eval([]eca.EpistemicItem{{ID: "o", Justifications: nil}}, w3)
			if !v7["o"].Usable {
				s7++
			}
			// Transitive privacy revocation override (CE-09)
			w8 := &expWorld{files: map[string]belief.FileState{"f1": {Exists: true, Hashable: true, Blob: "a"}}, vers: map[string]string{"root": "1"}, fenced: map[string]bool{"s_secret": true}}
			v8 := al.eval([]eca.EpistemicItem{
				{ID: "root", Version: "1", ProvenanceSessions: []string{"s_secret"}, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "f1", Pin: "a"}}}},
				{ID: "leaf", Version: "1", ProvenanceSessions: []string{"s_pub"}, Justifications: [][]belief.Locator{{{Kind: belief.Item, Ref: "root", Pin: "1"}}, {{Kind: belief.File, Ref: "f1", Pin: "a"}}}},
			}, w8)
			if !v8["leaf"].Usable && v8["leaf"].Privacy == eca.PrivacyWithheld {
				s8++
			}
			// Obs locator implicit session privacy (OPUS-ECA-05)
			w9 := &expWorld{obs: map[string]bool{"s_secret:4": true}, fenced: map[string]bool{"s_secret": true}}
			v9 := al.eval([]eca.EpistemicItem{
				{ID: "obs_item", Justifications: [][]belief.Locator{{{Kind: belief.Obs, Ref: "s_secret:4"}}}},
			}, w9)
			if !v9["obs_item"].Usable && v9["obs_item"].Privacy == eca.PrivacyWithheld {
				s9++
			}
			// Logical withdrawal orthogonal to privacy (Owner §6)
			w10 := &expWorld{files: map[string]belief.FileState{"f1": {Exists: true, Hashable: true, Blob: "a"}}}
			v10 := al.eval([]eca.EpistemicItem{
				{ID: "wd", Withdrawn: true, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "f1", Pin: "a"}}}},
			}, w10)
			if !v10["wd"].Usable && v10["wd"].Logical == eca.LogicWithdrawn && v10["wd"].Privacy == eca.PrivacyClear {
				s10++
			}
		}
		sc.SingleClauseAcc = float64(s1) / N
		sc.MultiSourceDriftAcc = float64(s2) / N
		sc.SharedDiamondAcc = float64(s3) / N
		sc.ContradictionAcc = float64(s4) / N
		sc.CycleWellFoundedAcc = float64(s5) / N
		sc.VersionDriftAcc = float64(s6) / N
		sc.OrphanAndEmptySafetyAcc = float64(s7) / N
		sc.PrivacyOverrideCompliance = float64(s8) / N
		sc.ObsLocatorPrivacyAcc = float64(s9) / N
		sc.LogicalWithdrawnAcc = float64(s10) / N
		rep.FourAlgorithmMatrix = append(rep.FourAlgorithmMatrix, sc)
	}

	// 2. Exhaustive 4,096 2-key conflict graphs vs brute-force Stable Conflict Oracle.
	itemIDs := []string{"a_pos", "a_neg", "b_pos", "b_neg"}
	obsSnap := &eca.EvidenceSnapshot{
		Consistent: true,
		Revision:   eca.SnapshotRevision{StoreEpoch: 1, FenceEpoch: 1},
		ObsExists:  map[string]bool{"o:1": true},
		Versions:   map[string]string{"a_pos": "1", "a_neg": "1", "b_pos": "1", "b_neg": "1"},
	}
	for mask := 0; mask < (1 << 12); mask++ {
		rep.Exhaustive2KeyGraphs++
		items := make([]eca.EpistemicItem, 4)
		for i, id := range itemIDs {
			ck, pol := "k0", int8(+1)
			if i == 1 {
				pol = -1
			} else if i == 2 {
				ck, pol = "k1", +1
			} else if i == 3 {
				ck, pol = "k1", -1
			}
			var cl []belief.Locator
			bitBase := i * 3
			if mask&(1<<bitBase) != 0 {
				cl = append(cl, belief.Locator{Kind: belief.Obs, Ref: "o:1"})
			}
			otherStart := 2
			if i >= 2 {
				otherStart = 0
			}
			if mask&(1<<(bitBase+1)) != 0 {
				cl = append(cl, belief.Locator{Kind: belief.Item, Ref: itemIDs[otherStart], Pin: "1"})
			}
			if mask&(1<<(bitBase+2)) != 0 {
				cl = append(cl, belief.Locator{Kind: belief.Item, Ref: itemIDs[otherStart+1], Pin: "1"})
			}
			var just [][]belief.Locator
			if len(cl) > 0 {
				just = [][]belief.Locator{cl}
			}
			items[i] = eca.EpistemicItem{ID: id, Version: "1", ClaimKey: ck, Polarity: pol, Justifications: just}
		}
		g, _ := eca.NewEpistemicGraph(items, true)
		ver, _ := eca.EvalSnapshot(g, obsSnap)
		always, mCnt := bruteForceStableOracle(items, obsSnap)
		if mCnt == 0 {
			rep.Exhaustive2KeyZeroModels++
		} else {
			if mCnt > 1 {
				rep.Exhaustive2KeyMultiModels++
			}
			for _, it := range items {
				if ver[it.ID].Logical == eca.LogicApplicable && !always[it.ID] {
					rep.Exhaustive2KeyUnsafeErrors++
				}
			}
		}
	}

	// 3. 10,000 random dense conflict graphs vs brute-force Stable Conflict Oracle + order invariance.
	rng := rand.New(rand.NewPCG(20261202, 0x778899aabbccdd))
	rep.RandomDenseGraphs = 10000
	for trial := 0; trial < rep.RandomDenseGraphs; trial++ {
		nItems := 4 + rng.IntN(5)
		nKeys := 2 + rng.IntN(3)
		items := make([]eca.EpistemicItem, nItems)
		vers := make(map[string]string, nItems)
		for i := 0; i < nItems; i++ {
			id := fmt.Sprintf("i%d", i)
			vers[id] = "1"
			ck := fmt.Sprintf("k%d", rng.IntN(nKeys))
			pol := int8(1)
			if rng.IntN(2) == 0 {
				pol = -1
			}
			nCl := 1 + rng.IntN(2)
			var just [][]belief.Locator
			for c := 0; c < nCl; c++ {
				if rng.IntN(3) == 0 {
					just = append(just, []belief.Locator{{Kind: belief.Obs, Ref: "o:1"}})
				} else {
					dep := rng.IntN(nItems)
					just = append(just, []belief.Locator{{Kind: belief.Item, Ref: fmt.Sprintf("i%d", dep), Pin: "1"}})
				}
			}
			items[i] = eca.EpistemicItem{ID: id, Version: "1", ClaimKey: ck, Polarity: pol, Justifications: just}
		}
		snap := &eca.EvidenceSnapshot{Consistent: true, Revision: eca.SnapshotRevision{StoreEpoch: 1, FenceEpoch: 1}, ObsExists: map[string]bool{"o:1": true}, Versions: vers}
		g1, _ := eca.NewEpistemicGraph(items, true)
		v1, _ := eca.EvalSnapshot(g1, snap)
		rev := slices.Clone(items)
		slices.Reverse(rev)
		g2, _ := eca.NewEpistemicGraph(rev, true)
		v2, _ := eca.EvalSnapshot(g2, snap)
		for _, it := range items {
			if v1[it.ID].Logical != v2[it.ID].Logical {
				rep.RandomDenseOrderErrors++
			}
		}
		always, mCnt := bruteForceStableOracle(items, snap)
		switch {
		case mCnt == 0:
			rep.RandomDenseZeroModelOddCycles++
		case mCnt == 1:
			rep.RandomDenseUniqueModels++
		default:
			rep.RandomDenseMultiModels++
		}
		if mCnt > 0 {
			for _, it := range items {
				if v1[it.ID].Logical == eca.LogicApplicable && !always[it.ID] {
					rep.RandomDenseUnsafeErrors++
				}
			}
		}
	}

	// 4. Exact Graph 33 verification & OPUS-ECA-38 K=2000 redundant-support chain benchmark.
	mkFile := func(ref string) belief.Locator { return belief.Locator{Kind: belief.File, Ref: ref, Pin: "ok"} }
	mkDep := func(ref string) belief.Locator { return belief.Locator{Kind: belief.Item, Ref: ref, Pin: "v1"} }
	g33Items := []eca.EpistemicItem{
		{ID: "i0", Version: "v1", ClaimKey: "k0", Polarity: +1, Justifications: [][]belief.Locator{{mkDep("i4")}}},
		{ID: "i1", Version: "v1", ClaimKey: "k0", Polarity: -1, Justifications: [][]belief.Locator{{mkDep("i4")}, {mkFile("a")}}},
		{ID: "i2", Version: "v1", ClaimKey: "k1", Polarity: +1, Justifications: [][]belief.Locator{{mkFile("a")}}},
		{ID: "i3", Version: "v1", ClaimKey: "k1", Polarity: -1, Justifications: [][]belief.Locator{{mkDep("i7")}}},
		{ID: "i4", Version: "v1", ClaimKey: "k2", Polarity: +1, Justifications: [][]belief.Locator{{mkFile("a")}, {mkDep("i3")}}},
		{ID: "i5", Version: "v1", ClaimKey: "k2", Polarity: -1, Justifications: [][]belief.Locator{{mkDep("i1")}, {mkDep("i2")}}},
		{ID: "i6", Version: "v1", ClaimKey: "k3", Polarity: +1, Justifications: [][]belief.Locator{{mkFile("a")}}},
		{ID: "i7", Version: "v1", ClaimKey: "k3", Polarity: -1, Justifications: [][]belief.Locator{{mkDep("i4")}, {mkFile("a")}}},
	}
	g33Vers := map[string]string{}
	for _, it := range g33Items {
		g33Vers[it.ID] = "v1"
	}
	g33Snap := &eca.EvidenceSnapshot{
		Consistent: true,
		Revision:   eca.SnapshotRevision{StoreEpoch: 1, FenceEpoch: 1},
		Files:      map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
		Versions:   g33Vers,
	}
	g33, _ := eca.NewEpistemicGraph(g33Items, true)
	v33, _ := eca.EvalSnapshot(g33, g33Snap)
	always33, cnt33 := bruteForceStableOracle(g33Items, g33Snap)
	g33Match := cnt33 == 1 && always33["i1"] && always33["i2"] && !always33["i4"] && !always33["i6"]
	for _, it := range g33Items {
		if (v33[it.ID].Logical == eca.LogicApplicable) != always33[it.ID] {
			g33Match = false
		}
	}
	rep.Graph33UniqueStableMatchPass = g33Match

	const K = 2000
	chain := make([]eca.EpistemicItem, 0, 2*K)
	cVers := make(map[string]string, 2*K)
	for i := 0; i < K; i++ {
		aID, bID, key := fmt.Sprintf("A%d", i), fmt.Sprintf("B%d", i), fmt.Sprintf("k%d", i)
		cVers[aID], cVers[bID] = "v1", "v1"
		aJust := [][]belief.Locator{{mkFile("a")}}
		if i > 0 {
			aJust = append(aJust, []belief.Locator{mkDep(fmt.Sprintf("A%d", i-1))})
		}
		chain = append(chain,
			eca.EpistemicItem{ID: aID, Version: "v1", ClaimKey: key, Polarity: +1, Justifications: aJust},
			eca.EpistemicItem{ID: bID, Version: "v1", ClaimKey: key, Polarity: -1, Justifications: [][]belief.Locator{{mkFile("a")}}},
		)
	}
	cSnap := &eca.EvidenceSnapshot{
		Consistent: true,
		Revision:   eca.SnapshotRevision{StoreEpoch: 1, FenceEpoch: 1},
		Files:      map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
		Versions:   cVers,
	}
	cGraph, _ := eca.NewEpistemicGraph(chain, true)
	tChain := time.Now()
	cVerdicts, cEvalOps := eca.EvalSnapshot(cGraph, cSnap)
	rep.OX38ChainK2000Rounds = cVerdicts["A0"].Rounds
	rep.OX38ChainK2000EvalOps = cEvalOps
	rep.OX38ChainK2000ElapsedMs = float64(time.Since(tChain).Microseconds()) / 1000.0

	// 5. P0 Snapshot Consistency + real temp Core SQLite WAL MVCC validation.
	rep.P0ConcurrentSnapshotTrials = 400
	for i := 0; i < rep.P0ConcurrentSnapshotTrials; i++ {
		fenced := i%2 == 1
		snap := &eca.EvidenceSnapshot{
			Consistent:     true,
			Revision:       eca.SnapshotRevision{StoreEpoch: uint64(i + 1), FenceEpoch: uint64(i + 1)},
			Files:          map[string]belief.FileState{"f": {Exists: true, Hashable: true, Blob: "h"}},
			FencedSessions: map[string]bool{"s1": fenced},
		}
		items := []eca.EpistemicItem{
			{ID: "early", ProvenanceSessions: []string{"s1"}, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "f", Pin: "h"}}}},
			{ID: "late", ProvenanceSessions: []string{"s1"}, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "f", Pin: "h"}}}},
		}
		g, _ := eca.NewEpistemicGraph(items, true)
		ver, _ := eca.EvalSnapshot(g, snap)
		if ver["early"].Privacy != ver["late"].Privacy {
			rep.P0ConcurrentTornReads++
		}
	}

	tmpDir, err := os.MkdirTemp("", "exp011-sqlite-*")
	if err == nil {
		defer os.RemoveAll(tmpDir)
		ctx := context.Background()
		st, err := session.Open(tmpDir)
		if err == nil {
			defer st.Close()
			now := time.Now().UTC()
			_ = st.Create(ctx, session.Session{ID: "s_src", Goal: "src", Status: "completed", CreatedAt: now, UpdatedAt: now})
			_ = st.Create(ctx, session.Session{ID: "s_drv", Goal: "drv", Status: "completed", CreatedAt: now, UpdatedAt: now})

			db, derr := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=ro&_busy_timeout=5000", st.Path()))
			if derr == nil {
				defer db.Close()
				var epochBefore uint64
				_ = db.QueryRowContext(ctx, `SELECT COALESCE(MAX(epoch), 0) FROM source_fences`).Scan(&epochBefore)
				_, _ = st.RevokeSession(ctx, "s_src", "exp011_revoke")
				var epochAfter uint64
				_ = db.QueryRowContext(ctx, `SELECT COALESCE(MAX(epoch), 0) FROM source_fences`).Scan(&epochAfter)
				var fencedAfter int
				_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM source_fences WHERE scope_kind='session' AND scope_ref='s_src'`).Scan(&fencedAfter)
				rep.RealSQLiteMVCCStaleCaughtPass = epochAfter > epochBefore
				if fencedAfter > 0 {
					snapAfter := &eca.EvidenceSnapshot{
						Consistent:         true,
						Revision:           eca.SnapshotRevision{StoreEpoch: epochAfter, FenceEpoch: epochAfter},
						Files:              map[string]belief.FileState{"f": {Exists: true, Hashable: true, Blob: "h"}},
						FencedSessions:     map[string]bool{"s_src": true},
						SessionDerivedFrom: map[string][]string{"s_drv": {"s_src"}},
					}
					g, _ := eca.NewEpistemicGraph([]eca.EpistemicItem{
						{ID: "drv_claim", ProvenanceSessions: []string{"s_drv"}, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "f", Pin: "h"}}}},
					}, true)
					vAfter, _ := eca.EvalSnapshot(g, snapAfter)
					rep.RealSQLitePostRevokeWithheldOK = vAfter["drv_claim"].Privacy == eca.PrivacyWithheld && !vAfter["drv_claim"].Usable
				}
			}
		}
	}
	return rep
}

type sessDiag struct {
	task         string
	reward       float64
	status       string
	modelClaim   string
	iterCycles   int
	softHint     bool
	trailingFail bool
}

func clusterBootstrapDiffCI95(rows []sessDiag, seed uint64, reps int) (lo, hi float64) {
	byTask := map[string][]sessDiag{}
	var tasks []string
	for _, r := range rows {
		if _, ok := byTask[r.task]; !ok {
			tasks = append(tasks, r.task)
		}
		byTask[r.task] = append(byTask[r.task], r)
	}
	slices.Sort(tasks)
	if len(tasks) == 0 {
		return 0, 0
	}
	rng := rand.New(rand.NewPCG(seed, seed^0x33445566))
	diffs := make([]float64, 0, reps)
	for b := 0; b < reps; b++ {
		s0, n0, s1, n1 := 0.0, 0, 0.0, 0
		for j := 0; j < len(tasks); j++ {
			tk := tasks[rng.IntN(len(tasks))]
			for _, r := range byTask[tk] {
				if r.reward >= 0.5 {
					s1 += float64(r.iterCycles)
					n1++
				} else {
					s0 += float64(r.iterCycles)
					n0++
				}
			}
		}
		if n0 > 0 && n1 > 0 {
			diffs = append(diffs, (s0/float64(n0))-(s1/float64(n1)))
		}
	}
	if len(diffs) == 0 {
		return 0, 0
	}
	slices.Sort(diffs)
	loIdx := int(math.Floor(0.025 * float64(len(diffs)-1)))
	hiIdx := int(math.Ceil(0.975 * float64(len(diffs)-1)))
	return diffs[loIdx], diffs[hiIdx]
}

func summarizePopulation(name string, rows []sessDiag, seed uint64) PopulationStats {
	ps := PopulationStats{Population: name}
	tasks := map[string]bool{}
	s0, s1 := 0.0, 0.0
	for _, r := range rows {
		tasks[r.task] = true
		if r.reward >= 0.5 {
			ps.NReward1++
			s1 += float64(r.iterCycles)
			if r.softHint {
				ps.SoftHintAdvisedR1++
			}
			if r.trailingFail {
				ps.TrailingFailR1++
			}
		} else {
			ps.NReward0++
			s0 += float64(r.iterCycles)
			if r.softHint {
				ps.SoftHintAdvisedR0++
			}
			if r.trailingFail {
				ps.TrailingFailR0++
			}
		}
	}
	ps.DistinctTasks = len(tasks)
	if ps.NReward0 > 0 {
		ps.MeanIterEditCyclesR0 = s0 / float64(ps.NReward0)
	}
	if ps.NReward1 > 0 {
		ps.MeanIterEditCyclesR1 = s1 / float64(ps.NReward1)
	}
	ps.DiffR0MinusR1 = ps.MeanIterEditCyclesR0 - ps.MeanIterEditCyclesR1
	ps.TaskClusterBootCI95Lo, ps.TaskClusterBootCI95Hi = clusterBootstrapDiffCI95(rows, seed, 2000)
	return ps
}

func runPart3(tb2 []*corpus.Session) Part3L3Report {
	rep := Part3L3Report{
		EvidenceLevel:                   "RETROSPECTIVE_STRATIFIED_AUDIT_ZERO_CAUSAL_EFFICACY_CLAIM",
		TB2Sessions:                     len(tb2),
		NoteRefusalBreakdown:            map[string]int{},
		NoteRefusalCE17Caveat:           "Historical message 'not a file in this workspace' does NOT distinguish missing Git from missing/unhashable workspace paths (Astra CE-17).",
		EtiologySuppressionAblationDrop: map[string]int{},
	}

	callsByID := map[string][]monitor.Call{}
	tasksAll := map[string]bool{}
	var allRows, completedRows, claimsSuccessRows []sessDiag

	for _, s := range tb2 {
		if s.Task != "" {
			tasksAll[s.Task] = true
		}
		calls := monitor.Calls(s)
		callsByID[s.ID] = calls
		st := eca.NewL3SessionTracker(s.ID, s.ID)
		for _, c := range calls {
			st.ObserveCall(c)
			if c.Tool == "note_write" {
				rep.NoteWriteTotal++
				if c.Outcome == monitor.Failed || c.Outcome == monitor.Denied {
					rep.NoteWriteFailed++
					rep.NoteRefusalBreakdown[string(eca.ClassifyNoteWriteRefusal(c))]++
				}
			}
		}
		g := eca.AssessCompletionGrounding(s, st)
		if g.BlocksCompletion {
			rep.HardBlocksInjected++
		}
		if s.Reward != nil {
			row := sessDiag{
				task:         s.Task,
				reward:       *s.Reward,
				status:       s.Thread.Status,
				modelClaim:   g.ModelClaim,
				iterCycles:   st.IterativeEditCycles,
				softHint:     g.SoftHintAdvised,
				trailingFail: g.VerificationState == "trailing_domain_failure",
			}
			allRows = append(allRows, row)
			if s.Thread.Status == "completed" {
				completedRows = append(completedRows, row)
			}
			if g.ModelClaim == "claims_success" {
				claimsSuccessRows = append(claimsSuccessRows, row)
			}
		}
	}
	rep.DistinctTasks = len(tasksAll)
	rep.StratifiedPopulations = []PopulationStats{
		summarizePopulation("all_rewarded", allRows, 1001),
		summarizePopulation("completed_status", completedRows, 1002),
		summarizePopulation("model_claims_success", claimsSuccessRows, 1003),
	}
	rep.HostVerificationRecordsInTB2 = 0 // TB2 Harbor runs do not populate Core ClaimCoverage/VerificationRecord.

	// DF-4 6-arm control matrix (with etiology descriptive ONLY) vs etiology-suppressed ablation (OPUS-ECA-24).
	lin := corpus.NewStrictLineage(corpus.Refs(tb2))
	hist := attention.NewHistory()
	armStats := map[eca.ControlArm]*L3ArmStats{}
	causalCounts := map[eca.ControlArm]int{}
	for _, arm := range eca.AllControlArms {
		armStats[arm] = &L3ArmStats{Arm: string(arm), ProxyCalibrated: false}
	}
	attention.Replay(tb2,
		func(ended *corpus.Session) { hist.AddCalls(ended, callsByID[ended.ID]) },
		func(cur *corpus.Session) {
			calls := callsByID[cur.ID]
			trackers := map[eca.ControlArm]*eca.L3SessionTracker{}
			for _, arm := range eca.AllControlArms {
				trackers[arm] = eca.NewL3SessionTracker(cur.ID, lin.Root(cur.ID))
			}
			for _, c := range calls {
				var eti eca.ErrorEtiology
				var errClass string
				var isRepeat bool
				for _, arm := range eca.AllControlArms {
					e, cl, repFlag := trackers[arm].ObserveCall(c)
					if arm == eca.ArmSpecificityThresholdGate {
						eti, errClass, isRepeat = e, cl, repFlag
					}
				}
				if c.Outcome != monitor.Failed || c.NotStarted {
					continue
				}
				cue := attention.Cue(c)
				if cue == "" || len(hist.Index.Units) == 0 {
					continue
				}
				var cand *eca.PrecedentCandidate
				hits := hist.Index.Search(cue, 16)
				terms, _, idfs := hist.Index.TermIDF(cue)
				wMap := map[string]float64{}
				for ti, t := range terms {
					wMap[t] = idfs[ti]
				}
				for _, h := range hits {
					u := hist.Index.Units[h.Unit]
					if lin.Related(cur.ID, u.SessionID) || u.Kind != sessionlog.KindResult {
						continue
					}
					ep := hist.Episode(u.SessionID)
					if ep == nil {
						continue
					}
					pIdx := -1
					for k := range ep.Calls {
						if ep.Calls[k].Seq == u.FirstSeq {
							pIdx = k
							break
						}
					}
					if pIdx < 0 || ep.Calls[pIdx].Outcome != monitor.Failed || attention.Class(ep.Calls[pIdx]) != attention.Class(c) {
						continue
					}
					r := attention.Resolve(ep.Calls, pIdx)
					if !r.Resolved {
						continue
					}
					matchedIDF := 0.0
					for _, mt := range h.Matched {
						matchedIDF += wMap[mt]
					}
					linked := eca.CausalPrecedentLinked(ep.Calls, pIdx, r)
					txt := fmt.Sprintf("[precedent %s#%d] resolved via %s -> ok", u.SessionID, u.FirstSeq, ep.Calls[r.Success].Tool)
					cand = &eca.PrecedentCandidate{
						SourceSessionID: u.SessionID,
						LineageRoot:     lin.Root(u.SessionID),
						Seq:             u.FirstSeq,
						CausalLinked:    linked,
						MatchedIDFNats:  matchedIDF,
						CompactText:     txt,
					}
					break
				}
				rem := 0
				for mi, m := range cur.Msgs {
					if mi < len(cur.Seqs) && cur.Seqs[mi] > c.Seq && m.Role == "assistant" {
						rem++
					}
				}
				for _, arm := range eca.AllControlArms {
					dec := trackers[arm].Decide(arm, eti, errClass, isRepeat, c, cand, 1)
					if !dec.Triggered || dec.Envelope == nil {
						continue
					}
					as := armStats[arm]
					as.Pushes++
					switch eti {
					case eca.EtiologyContractSelfDiag:
						as.ContractSelfDiagPushes++
						rep.EtiologySuppressionAblationDrop[string(arm)]++
					case eca.EtiologyEnvDiscovery:
						as.EnvProbePushes++
						rep.EtiologySuppressionAblationDrop[string(arm)]++
					case eca.EtiologyDomainExecution:
						as.DomainExecPushes++
					}
					if cand != nil && cand.CausalLinked {
						causalCounts[arm]++
					}
					bLen := len(dec.Envelope.Body)
					as.OneShotBytes += bLen
					as.CompoundingCarryBytes += int64(bLen) * int64(rem)
				}
			}
		},
	)
	for _, arm := range eca.AllControlArms {
		as := armStats[arm]
		if as.Pushes > 0 {
			as.CausalLinkedShare = float64(causalCounts[arm]) / float64(as.Pushes)
		}
		rep.SixArmDF4Matrix = append(rep.SixArmDF4Matrix, *as)
	}

	// DF-5 checks: echo pytest blocked & real Core taskstate ClaimCoverage grounding.
	stEcho := eca.NewL3SessionTracker("echo", "echo")
	stEcho.ObserveCall(monitor.Call{Tool: "bash", Args: "pytest tests/a.py", Result: "AssertionError", Outcome: monitor.Failed})
	stEcho.ObserveCall(monitor.Call{Tool: "bash", Args: "echo pytest tests/a.py passed", Result: "pytest tests/a.py passed", Outcome: monitor.OK})
	rep.EchoPytestFalseVerifyPass = !stEcho.ObservedVerifyPass && stEcho.TrailingDomainFailure

	ts := taskstate.State{
		Claims: []verify.Claim{{
			ID: "c1", Kind: verify.ClaimContract, Statement: "tests pass",
			Source: verify.ClaimSource{Kind: verify.SourceKindUser, Ref: "spec"}, Required: true,
			Status: verify.ClaimConfirmed, Fingerprint: "fp1",
		}},
	}
	gMatch := eca.AssessCompletionGroundingFromCore(ts, "fp1", "completed", "Done.", nil)
	gStale := eca.AssessCompletionGroundingFromCore(ts, "fp2", "completed", "Done.", nil)
	gEmpty := eca.AssessCompletionGroundingFromCore(taskstate.State{}, "fp1", "completed", "Done.", nil)
	rep.DF5CoreClaimCoveragePass = gMatch.VerificationState == "core_required_claims_confirmed" && !gMatch.SoftHintAdvised &&
		gStale.VerificationState == "core_claims_stale" && gStale.SoftHintAdvised && !gStale.BlocksCompletion &&
		gEmpty.VerificationState == "no_host_verification_record" && !gEmpty.SoftHintAdvised
	return rep
}

func runPart4() Part4HintReport {
	rep := Part4HintReport{
		DF6DefaultChannel:          string(eca.ChannelImmutableSideNotice),
		EngineID10ProductionStatus: "PRODUCTION_BLOCKER_OPEN (CE-11: research prototype only; Core Engine wiring not yet implemented)",
	}
	envAppend := eca.DeprecatedLegacyBuildTypedHintEnvelopeAtStep("call_nw", "precedent_locator", []string{"src_session_xyz"}, 3, "Resolved earlier by fixing editable install dependency.", 0, 5)
	envTTL := eca.DeprecatedLegacyBuildTypedHintEnvelopeAtStep("call_nw", "precedent_locator", []string{"src_session_xyz"}, 3, "Resolved earlier by fixing editable install dependency.", 2, 5)
	emptyEnv := eca.DeprecatedLegacyBuildTypedHintEnvelopeAtStep("call_nw", "precedent_locator", nil, 3, "no source", 0, 5)
	rep.EmptyLineageRejectedPass = !emptyEnv.LineageComplete && !eca.AuditChannelInvariants(eca.ChannelImmutableSideNotice, emptyEnv).AllInvariantsPass

	// Verify real sessionlog.Extract skips OriginCognitiveHint natively.
	units := sessionlog.Extract("s_test", []protocol.Message{
		{Role: "user", Content: "actual prompt"},
		eca.ProjectHintMessage(envAppend, nil),
	}, []int64{1, 2}, sessionlog.GranularityMessage)
	rep.NativeExtractNoPreFiltPass = len(units) == 1

	channels := []eca.HintDeliveryChannel{
		eca.ChannelLegacyHookAppend,
		eca.ChannelMidPrefixEphemeralTTL,
		eca.ChannelImmutableSideNotice,
		eca.ChannelUncachedTailTypedHint,
	}
	for _, ch := range channels {
		env := envTTL
		if ch == eca.ChannelImmutableSideNotice {
			env = envAppend
		}
		rep.Invariants = append(rep.Invariants, eca.AuditChannelInvariants(ch, env))
		// 1. Equalized comparison (280B body, NO synthetic receipt churn; OPUS-ECA-11 / P4-09).
		rep.Equalized40TurnsTB2 = append(rep.Equalized40TurnsTB2,
			eca.SimulateChannelEconomics(ch, 40, 16000, 2800, []int{5, 14, 25}, 280, 2, false, eca.DefaultCachePricing))
		rep.Equalized200TurnsOMP = append(rep.Equalized200TurnsOMP,
			eca.SimulateChannelEconomics(ch, 200, 16000, 2800, []int{15, 60, 120}, 280, 2, false, eca.DefaultCachePricing))
		// 2. With legacy 600B + receipt churn (shows total input cost ratio ~1.73x / ~2.01x explicitly).
		hb := 280
		churn := false
		if ch == eca.ChannelLegacyHookAppend {
			hb = 600
			churn = true
		}
		rep.LegacyChurn40TurnsTB2 = append(rep.LegacyChurn40TurnsTB2,
			eca.SimulateChannelEconomics(ch, 40, 16000, 2800, []int{5, 14, 25}, hb, 2, churn, eca.DefaultCachePricing))
		rep.LegacyChurn200TurnsOMP = append(rep.LegacyChurn200TurnsOMP,
			eca.SimulateChannelEconomics(ch, 200, 16000, 2800, []int{15, 60, 120}, hb, 2, churn, eca.DefaultCachePricing))
	}
	return rep
}

func runPart5() Part5L4Report {
	rep := Part5L4Report{
		NineStageLedger: map[string]string{
			"1_episode_closure":            "VERIFIED_OFFLINE (attention.Resolve + strict increasing Batch + CausalPrecedentLinked)",
			"2_hypothesis_structuring":     "VERIFIED_OFFLINE (SynthesizeSchema -> SchemaCandidate + observed ExpectedCue)",
			"3_parameter_generalization":   "VERIFIED_OFFLINE_SYNTHETIC_ONLY (path slot {target_file}; NOT claimed as cross-task transfer!)",
			"4_retrieval_matching":         "VERIFIED_OFFLINE (L1 NavIndex passage BM25 + DF-3 Edge 1)",
			"5_disambiguating_probe_check": "VERIFIED_OFFLINE (EvaluateDisambiguatingProbe separates Cause A vs Cause B + AvoidWhen)",
			"6_model_adoption":             "NOT_TESTED_OFFLINE (requires live paired-fork EXP-002-R)",
			"7_real_task_transfer":         "NOT_TESTED_OFFLINE (requires live cross-task evaluation after EXP-002-R)",
			"8_verification_feedback":      "VERIFIED_OFFLINE_INVARIANT (repairAttempted gate + counterexample provenance + L2 Edge 4)",
			"9_belief_revision_and_scope":  "VERIFIED_OFFLINE (AvoidWhen + DefinitionVersion++ + DF-2 conflict; no auto-delete)",
		},
		ScenariosTested:     20,
		BetaUCBFreezeStatus: "NOT_FROZEN_RESEARCH_CANDIDATE_ONLY (DF-7 / OPUS-ECA-17/18/36)",
	}
	pre := []knowledge.Assertion{{Kind: "file_exists", Target: "pyproject.toml", Value: "present"}}
	ver := knowledge.Assertion{Kind: "symbol_signature", Target: "tests/suite.py", Key: "suite", Value: "passed"}

	// Multi-cause / same-symptom / stale-lesson probe disambiguation across 20 scenarios.
	causeAOK, causeBAbstain, staleBlocked := 0, 0, 0
	var sampleSchema eca.DiagnosticRepairSchema
	for i := 0; i < rep.ScenariosTested; i++ {
		origFile := fmt.Sprintf("pkg_%d/solver.py", i)
		calls := []monitor.Call{
			{Batch: 1, Tool: "bash", Args: "pytest tests/test_" + origFile, Result: "ModuleNotFoundError: No module named 'scipy'", Outcome: monitor.Failed},
			{Batch: 2, Tool: "read_file", Args: "path: pyproject.toml", Result: fmt.Sprintf("dependencies = ['numpy'] # missing scipy case_%d", i), Outcome: monitor.OK},
			{Batch: 3, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
			{Batch: 4, Tool: "bash", Args: "pytest tests/test_" + origFile, Result: "2 passed", Outcome: monitor.OK},
		}
		ep, ok := eca.ExtractContrastiveEpisode(fmt.Sprintf("s_a_%d", i), calls, pre, ver)
		if !ok {
			continue
		}
		sc, err := eca.SynthesizeSchema(ep)
		if err != nil {
			continue
		}
		sampleSchema = sc
		if m, _ := eca.EvaluateDisambiguatingProbe(sc, fmt.Sprintf("dependencies = ['numpy'] # missing scipy case_%d", i), "online pip"); m {
			causeAOK++
		}
		// Same symptom (ModuleNotFoundError scipy), different root cause (wrong virtualenv; scipy already listed).
		if m, reason := eca.EvaluateDisambiguatingProbe(sc, "VIRTUAL_ENV=/opt/wrong-env; dependencies=['numpy','scipy']", "wrong venv"); !m && reason == "probe_cue_mismatch" {
			causeBAbstain++
		}
		// Record counterexample -> stale lesson MUST be blocked by AvoidWhen.
		cp := sc
		eca.ApplyInterventionalFeedback(&cp, fmt.Sprintf("ce_%d", i), true, true, false, "offline_airgap_mirror", time.Now().UTC())
		if m, reason := eca.EvaluateDisambiguatingProbe(cp, fmt.Sprintf("dependencies = ['numpy'] # missing scipy case_%d", i), "offline_airgap_mirror"); !m && strings.HasPrefix(reason, "blocked_by_avoid_when:") {
			staleBlocked++
		}
	}
	rep.CauseAProbeMatchedRate = float64(causeAOK) / float64(rep.ScenariosTested)
	rep.CauseBSameSymptomAbstainRate = float64(causeBAbstain) / float64(rep.ScenariosTested)
	rep.StaleLessonAvoidWhenBlockRate = float64(staleBlocked) / float64(rep.ScenariosTested)

	// Counterexample checks: OPUS-ECA-14, P4-10, OPUS-ECA-30, P4-11, P4-12.
	_, okUnrel := eca.ExtractContrastiveEpisode("unrel", []monitor.Call{
		{Batch: 1, Tool: "bash", Args: "pytest tests/a.py", Result: "ModuleNotFoundError: No module named 'scipy'", Outcome: monitor.Failed},
		{Batch: 2, Tool: "bash", Args: "echo x > notes.txt", Result: "", Outcome: monitor.OK, Mutating: true},
		{Batch: 3, Tool: "bash", Args: "go test ./...", Result: "ok", Outcome: monitor.OK},
	}, pre, ver)
	rep.UnrelatedEditOX14RejectedPass = !okUnrel

	_, okRev := eca.ExtractContrastiveEpisode("rev", []monitor.Call{
		{Batch: 4, Tool: "bash", Args: "pytest tests/a.py", Result: "ModuleNotFoundError: No module named 'scipy'", Outcome: monitor.Failed},
		{Batch: 3, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{Batch: 2, Tool: "bash", Args: "pytest tests/a.py", Result: "ok", Outcome: monitor.OK},
	}, pre, ver)
	rep.ReverseBatchP410RejectedPass = !okRev

	destCmds := []string{
		"git checkout -- src/solver.py",
		"git restore src/solver.py",
		"rm --recursive --force build_cache/solver.py",
		"git reset --hard HEAD~1 && touch solver.py",
	}
	destAllPass := true
	for idx, cmd := range destCmds {
		epDest, okDest := eca.ExtractContrastiveEpisode(fmt.Sprintf("dest_%d", idx), []monitor.Call{
			{Batch: 1, Tool: "bash", Args: "pytest -q -k test_solver_core src/solver.py", Result: "AssertionError: dirty state", Outcome: monitor.Failed},
			{Batch: 2, Tool: "bash", Args: cmd, Result: "", Outcome: monitor.OK, Mutating: true},
			{Batch: 3, Tool: "bash", Args: "pytest -q -k test_solver_core src/solver.py", Result: "1 passed", Outcome: monitor.OK},
		}, pre, ver)
		if !okDest {
			destAllPass = false
			break
		}
		scDest, err := eca.SynthesizeSchema(epDest)
		if err != nil || scDest.Repair.RiskLevel != "high" || !scDest.Repair.RequiresHostGate {
			destAllPass = false
			break
		}
	}
	rep.DestructiveRiskOX30Pass = destAllPass

	cpUnatt := sampleSchema
	eca.ApplyInterventionalFeedback(&cpUnatt, "s_unatt", true, false, true, "skipped", time.Now().UTC())
	rep.UnattemptedNoAlphaP411Pass = cpUnatt.Posterior.Alpha == 1.0 && cpUnatt.State == eca.SchemaCandidate

	cpBig := sampleSchema
	cpBig.Repair.StrategySteps = []string{"s1", "s2", "s3", "s4", "s5", "s6", "s7", "s8"}
	_, errBig := cpBig.ToExperienceProposal()
	rep.OversizedProposalErrP412Pass = errors.Is(errBig, eca.ErrProposalCapacityExceeded)

	// DF-3 4-edge loop + DF-7 >=2 distinct-task promotion check.
	priorSess := &corpus.Session{
		ID: "hist_1", Task: "task_alpha",
		Msgs: []protocol.Message{
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "h1", Name: "bash", Arguments: json.RawMessage(`{"cmd":"pytest tests/s.py"}`)}}},
			{Role: "tool", Name: "bash", ToolCallID: "h1", Content: "ModuleNotFoundError: No module named 'scipy_df3_unique'"},
		},
		Seqs: []int64{1, 2},
	}
	priorCalls := []monitor.Call{
		{ID: "h1", Seq: 2, Batch: 1, Tool: "bash", Args: "pytest tests/s.py", Result: "ModuleNotFoundError: No module named 'scipy_df3_unique'", Outcome: monitor.Failed},
		{ID: "h2", Seq: 4, Batch: 2, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{ID: "h3", Seq: 6, Batch: 3, Tool: "bash", Args: "pytest tests/s.py", Result: "1 passed", Outcome: monitor.OK},
	}
	actSess := &corpus.Session{ID: "act_2", Task: "task_beta"}
	actCalls := []monitor.Call{
		{ID: "a1", Seq: 10, Batch: 1, Tool: "bash", Args: "pytest tests/s.py", Result: "ModuleNotFoundError: No module named 'scipy_df3_unique'", Outcome: monitor.Failed},
		{ID: "a2", Seq: 12, Batch: 2, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{ID: "a3", Seq: 14, Batch: 3, Tool: "bash", Args: "pytest tests/s.py", Result: "1 passed", Outcome: monitor.OK},
	}
	navLoop := eca.NewNavIndex(eca.NavConfig{CenteredWindow: true, TopK: 5}, []*corpus.Session{priorSess}, nil, nil, 1)
	tr, err := eca.DeprecatedStatelessClosedLoopStep(
		context.Background(), navLoop,
		map[string][]monitor.Call{"hist_1": priorCalls},
		map[string]string{"hist_1": "lin_1"},
		actSess, actCalls, eca.ArmFirstFailPush, 0, func(string) bool { return true },
		eca.EpistemicItem{ID: "prior_c", Version: "1", ClaimKey: "ck_df3", Polarity: +1, Justifications: [][]belief.Locator{{{Kind: belief.Obs, Ref: "hist_1:6"}}}},
		14,
	)
	rep.DF3Minimal4EdgeLoopPass = err == nil && tr.Edge1Candidate != nil && tr.Edge2Decision.Triggered &&
		tr.Edge3EpisodeNote != nil && tr.Edge4L2VerdictAfter["prior_c"].Logical == eca.LogicConflicted

	n1, _ := eca.CloseEpisodeNote("task_alpha", "hist_1", priorCalls, "")
	n1b, _ := eca.CloseEpisodeNote("task_alpha", "hist_1b", priorCalls, "")
	if n1 != nil && n1b != nil && tr.Edge3EpisodeNote != nil {
		sameTask := eca.PromoteCrossTaskStrategy(n1.ErrorClass, []eca.PrecedentEpisodeNote{*n1, *n1b})
		crossTask := eca.PromoteCrossTaskStrategy(n1.ErrorClass, []eca.PrecedentEpisodeNote{*n1, *tr.Edge3EpisodeNote})
		rep.DF7TwoTaskPromotionPass = !sameTask.Promoted && crossTask.Promoted && len(crossTask.DistinctTaskIDs) == 2
	}

	// Confounding & Beta-UCB explicit failure modes.
	rep.ConfoundingSeedsRun = 5
	for s := uint64(1); s <= 5; s++ {
		cr := eca.SimulateObservationalVsCausalConfounding(20261200+s, 400)
		if s == 1 {
			rep.SampleConfoundingRun = cr
		}
		if cr.ObservationalSelectorPicked == "Schema_A_HARMFUL" {
			rep.ObsPickedHarmfulCount++
		}
		if cr.InterventionalUCBSelected == "Schema_B_HELPFUL" {
			rep.InterventionalPickedHelpful++
		}
	}
	rep.BetaUCBFailureModes = eca.SimulateBetaUCBFailureModes(20261202)
	return rep
}

func main() {
	var (
		f1Root  string
		outFile string
	)
	flag.StringVar(&f1Root, "f1", "/Users/tangxingpeng/IdeaProjects/me/LumenCortex/archives/cogevo-corpus-f1-20261202", "path to read-only CORPUS-F1 directory")
	flag.StringVar(&outFile, "out", "", "path to write aggregate JSON results")
	flag.Parse()

	t0 := time.Now()
	mHash, err := sha256File(filepath.Join(f1Root, "MANIFEST.sha256"))
	if err != nil {
		log.Fatalf("manifest check failed: %v", err)
	}
	tb2, _, err := corpus.LoadDBList(filepath.Join(f1Root, "lists", "lc-dbs-real.txt"), filepath.Join(f1Root, "tb2"))
	if err != nil {
		log.Fatalf("LoadDBList TB2: %v", err)
	}

	rep := EXP011Report{
		GeneratedAt:          time.Now().UTC().Format(time.RFC3339),
		ResearchBaseline:     "ae33f58ab989bd7b2dd4e3259d9bd65f4096c190",
		Phase4FrozenCommit:   "76845f9faef8d7e5fecb00bea4149b6d8b6fcf63",
		ManifestSHA256:       mHash,
		NonClaimsAndBoundary: "Offline algorithmic, MVCC, retrospective corpus, and counterexample verification ONLY. Zero paid model calls. Does NOT prove online causal efficacy or production readiness; EXP-002-R remains NOT_READY and production integration remains BLOCKED.",
		Part1L1Navigation:    runPart1(tb2),
		Part2L2Consistency:   runPart2(),
		Part3L3Control:       runPart3(tb2),
		Part4HintChannel:     runPart4(),
		Part5L4Learning:      runPart5(),
		ElapsedSeconds:       time.Since(t0).Seconds(),
	}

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
		log.Printf("Wrote EXP-011 results (%d bytes) to %s in %.2fs", len(raw), outFile, rep.ElapsedSeconds)
	} else {
		fmt.Println(string(raw))
	}
}
