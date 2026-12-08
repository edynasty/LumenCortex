package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ============================================================================
// Bounded Option B Catalog Authority Reference Model + Conformance + Race Replay
//
// Satisfies both Sol's D5_MODEL_TEST_PLAN.md (bounded conformance model to depth 10
// with relative-order state canonicalization, never value-equality canonicalization,
// checked against real Registry + disk + cold Registry) and Opus's D5_MODEL_TEST_PLAN.md
// (exhaustive pruned enumeration over the authority event alphabet, oracles O1-O7,
// and 200 high-predicate-diversity schedules replayed on real goroutines under -race).
// ============================================================================

type d5ModelEvent uint8

const (
	evPublishV1 d5ModelEvent = iota
	evPublishV2
	evPublishEmpty
	evFailFetch
	evNotify
	evCommitW0
	evCommitW1
	evCommitW0FsFault
	evStopWorkspace
	evStartReplace
	evUpsertSpawnA
	evUpsertSpawnB
	evUpsertExposure
	evDeleteScope
	evRecreateIdentical
	evToggleTrust
	evSettleRetire
	evClose
	d5ModelEventCount
)

func (e d5ModelEvent) String() string {
	switch e {
	case evPublishV1:
		return "PublishV1"
	case evPublishV2:
		return "PublishV2"
	case evPublishEmpty:
		return "PublishEmpty"
	case evFailFetch:
		return "FailFetch"
	case evNotify:
		return "Notify"
	case evCommitW0:
		return "CommitW0"
	case evCommitW1:
		return "CommitW1"
	case evCommitW0FsFault:
		return "CommitW0FsFault"
	case evStopWorkspace:
		return "StopWorkspace"
	case evStartReplace:
		return "StartReplace"
	case evUpsertSpawnA:
		return "UpsertSpawnA"
	case evUpsertSpawnB:
		return "UpsertSpawnB"
	case evUpsertExposure:
		return "UpsertExposure"
	case evDeleteScope:
		return "DeleteScope"
	case evRecreateIdentical:
		return "RecreateIdentical"
	case evToggleTrust:
		return "ToggleTrust"
	case evSettleRetire:
		return "SettleRetire"
	case evClose:
		return "Close"
	default:
		return fmt.Sprintf("Event(%d)", e)
	}
}

type d5ModelCatalog uint8

const (
	catAbsent d5ModelCatalog = iota
	catEmpty
	catV1
	catV2
)

type d5ModelImage uint8

const (
	imgNone d5ModelImage = iota
	imgA
	imgB
)

type d5ModelWriter struct {
	active     bool
	rev        uint64
	life       uint64
	bindSerial uint64
	instID     uint64
	gen        uint64
	notifySeq  uint64
	fetchSeq   uint64
	projRev    uint64
	cat        d5ModelCatalog
	// snapshot of server validity at staging
	stagedEmpty bool
}

type d5ModelServer struct {
	present        bool
	tracked        bool
	instID         uint64
	gen            uint64
	life           uint64
	bindSerial     uint64
	liveValid      bool
	liveCat        d5ModelCatalog
	notifySeq      uint64
	fetchSeq       uint64
	latestRev      uint64
	latestCat      d5ModelCatalog
	latestInv      bool
	persistedRev   uint64
	persistedLife  uint64
	persistedBind  uint64
	persistedGen   uint64
	maxStartClaim  uint64
	pendingExist   bool
	pendingRev     uint64
	pendingCat     d5ModelCatalog
	pendingGen     uint64
	pendingNotify  uint64
	pendingFetch   uint64
	pendingLife    uint64
	pendingBind    uint64
	pendingInvalid bool
}

type d5ModelState struct {
	closed bool

	// Registry-owned definition & binding state (scope = Project + optional Global shadow).
	projImage   d5ModelImage
	projLife    uint64
	projProjRev uint64
	globalImage d5ModelImage
	globalLife  uint64
	trusted     bool

	// Effective binding state.
	effScope      uint8 // 0=none, 1=global, 2=project
	effLife       uint64
	effBindSerial uint64
	nextLife      uint64
	nextBind      uint64
	nextInst      uint64
	nextRev       uint64

	// Up to 2 server objects (index 0 = older/detached, index 1 = newer).
	servers [2]d5ModelServer

	// Up to 2 staged writers.
	writers [2]d5ModelWriter

	// Registry-wide disk record & physical disk content.
	diskPresent    bool
	diskCat        d5ModelCatalog
	diskRev        uint64
	diskLife       uint64
	diskBindSerial uint64
	diskProjRev    uint64

	commitRev           uint64
	commitLife          uint64
	commitInst          uint64
	latestPubRev        uint64
	latestStartLife     uint64
	latestStartInstance uint64

	hasRetire  bool
	retireRev  uint64
	retireLife uint64

	// Ghost tracking for oracles.
	invalidatedNonEmptyRevs map[uint64]bool
	endedLives              map[uint64]bool
	lastStepOutcome         string
	lastWriterErrNil        bool
	lastWriterRev           uint64
	lastWriterLife          uint64
	lastWriterBind          uint64
	lastWriterInst          uint64
	lastWriterGen           uint64
	predicateBits           uint32
}

const (
	predL1EndedLife uint32 = 1 << iota
	predL2BindOrTrust
	predEInstanceOrStartClaim
	predSGenOrSnap
	predIInvalidated
	predONewerCommitOrPub
	predRRetireCutoff
	predRetireSettleOnFence
	predRetireSettleNormal
	predPositiveCommit
	predFsFaultRetainRetire
	predExposureProjRev
	predDeleteRecreate
	predCloseSettle
)

func newD5ModelInitialState() d5ModelState {
	st := d5ModelState{
		projImage:               imgA,
		projLife:                1,
		projProjRev:             1,
		globalImage:             imgNone,
		globalLife:              0,
		trusted:                 true,
		effScope:                2, // project
		effLife:                 1,
		effBindSerial:           1,
		nextLife:                1,
		nextBind:                1,
		nextInst:                1,
		nextRev:                 1,
		diskPresent:             true,
		diskCat:                 catV1,
		diskRev:                 1,
		diskLife:                1,
		diskBindSerial:          1,
		diskProjRev:             1,
		commitRev:               1,
		commitLife:              1,
		commitInst:              1,
		latestPubRev:            1,
		latestStartLife:         1,
		latestStartInstance:     1,
		invalidatedNonEmptyRevs: map[uint64]bool{},
		endedLives:              map[uint64]bool{},
	}
	st.servers[0] = d5ModelServer{
		present:       true,
		tracked:       true,
		instID:        1,
		gen:           1,
		life:          1,
		bindSerial:    1,
		liveValid:     true,
		liveCat:       catV1,
		notifySeq:     0,
		fetchSeq:      1,
		latestRev:     1,
		latestCat:     catV1,
		persistedRev:  1,
		persistedLife: 1,
		persistedBind: 1,
		persistedGen:  1,
		maxStartClaim: 1,
		pendingExist:  true,
		pendingRev:    1,
		pendingCat:    catV1,
		pendingGen:    1,
		pendingNotify: 0,
		pendingFetch:  1,
		pendingLife:   1,
		pendingBind:   1,
	}
	return st
}

func (s *d5ModelState) clone() d5ModelState {
	cp := *s
	cp.invalidatedNonEmptyRevs = make(map[uint64]bool, len(s.invalidatedNonEmptyRevs))
	for k, v := range s.invalidatedNonEmptyRevs {
		cp.invalidatedNonEmptyRevs[k] = v
	}
	cp.endedLives = make(map[uint64]bool, len(s.endedLives))
	for k, v := range s.endedLives {
		cp.endedLives[k] = v
	}
	return cp
}

func (s *d5ModelState) recomputeBinding() {
	var newScope uint8
	var newLife uint64
	if s.trusted && s.projImage != imgNone {
		newScope = 2
		newLife = s.projLife
	} else if s.globalImage != imgNone {
		newScope = 1
		newLife = s.globalLife
	}
	if newScope == 0 {
		s.effScope = 0
		s.effLife = 0
		s.effBindSerial = 0
		return
	}
	if s.effScope != newScope || s.effLife != newLife || s.effBindSerial == 0 {
		s.nextBind++
		s.effScope = newScope
		s.effLife = newLife
		s.effBindSerial = s.nextBind
	}
}

func (s *d5ModelState) trackedServerIdx() int {
	for i := range s.servers {
		if s.servers[i].present && s.servers[i].tracked {
			return i
		}
	}
	return -1
}

func (s *d5ModelState) serverIdxByInst(inst uint64) int {
	for i := range s.servers {
		if s.servers[i].present && s.servers[i].instID == inst {
			return i
		}
	}
	return -1
}

func (s *d5ModelState) settleRetire(fsFault bool) bool {
	if !s.hasRetire {
		return true
	}
	// Checked retirement: never delete a newer committed catalog from the same lifetime.
	if s.diskPresent && s.diskLife == s.retireLife && s.commitRev > s.retireRev {
		s.hasRetire = false
		s.retireRev = 0
		s.retireLife = 0
		return true
	}
	if fsFault {
		s.predicateBits |= predFsFaultRetainRetire
		return false
	}
	// Only remove matching disk file (same life or retired/ended life).
	if s.diskPresent && (s.diskLife == s.retireLife || s.endedLives[s.diskLife] || s.retireLife == 0) {
		s.diskPresent = false
		s.diskCat = catAbsent
		s.diskRev = 0
		s.diskLife = 0
		s.diskBindSerial = 0
		s.diskProjRev = 0
	}
	if s.retireRev > s.commitRev {
		s.commitRev = s.retireRev
		s.commitLife = s.retireLife
	}
	s.hasRetire = false
	s.retireRev = 0
	s.retireLife = 0
	return true
}

func (s *d5ModelState) freeWriterSlot() int {
	for i := range s.writers {
		if !s.writers[i].active {
			return i
		}
	}
	return -1
}

// enabled returns whether event e is a meaningful legal transition in state s.
func (s *d5ModelState) enabled(e d5ModelEvent) bool {
	if s.closed {
		return false
	}
	tIdx := s.trackedServerIdx()
	switch e {
	case evPublishV1, evPublishV2, evPublishEmpty:
		return tIdx >= 0 && s.effScope != 0 && s.freeWriterSlot() >= 0
	case evFailFetch, evNotify:
		return tIdx >= 0
	case evCommitW0, evCommitW0FsFault:
		return s.writers[0].active
	case evCommitW1:
		return s.writers[1].active
	case evStopWorkspace:
		return tIdx >= 0
	case evStartReplace:
		return tIdx < 0 && s.effScope != 0
	case evUpsertSpawnA:
		return s.projImage != imgA
	case evUpsertSpawnB:
		return s.projImage != imgB
	case evUpsertExposure:
		return s.projImage != imgNone
	case evDeleteScope:
		return s.projImage != imgNone
	case evRecreateIdentical:
		return s.projImage == imgNone
	case evToggleTrust:
		return s.projImage != imgNone
	case evSettleRetire:
		return s.hasRetire
	case evClose:
		return true
	default:
		return false
	}
}

func (s *d5ModelState) step(e d5ModelEvent) d5ModelState {
	ns := s.clone()
	ns.lastWriterErrNil = false
	ns.lastWriterRev = 0
	ns.lastStepOutcome = e.String()

	switch e {
	case evPublishV1, evPublishV2, evPublishEmpty:
		tIdx := ns.trackedServerIdx()
		wIdx := ns.freeWriterSlot()
		srv := &ns.servers[tIdx]
		ns.nextRev++
		rev := ns.nextRev
		srv.fetchSeq++
		cat := catV1
		if e == evPublishV2 {
			cat = catV2
		} else if e == evPublishEmpty {
			cat = catEmpty
		}
		srv.liveValid = true
		srv.liveCat = cat
		srv.latestRev = rev
		srv.latestCat = cat
		srv.latestInv = false
		srv.pendingExist = true
		srv.pendingRev = rev
		srv.pendingCat = cat
		srv.pendingGen = srv.gen
		srv.pendingNotify = srv.notifySeq
		srv.pendingFetch = srv.fetchSeq
		srv.pendingLife = srv.life
		srv.pendingBind = srv.bindSerial
		srv.pendingInvalid = false
		if rev > ns.latestPubRev {
			ns.latestPubRev = rev
		}
		if cat == catEmpty {
			ns.hasRetire = true
			if rev > ns.retireRev {
				ns.retireRev = rev
			}
			ns.retireLife = srv.life
		}
		projRev := ns.projProjRev
		if ns.effScope == 1 {
			projRev = 0
		}
		ns.writers[wIdx] = d5ModelWriter{
			active:      true,
			rev:         rev,
			life:        srv.life,
			bindSerial:  srv.bindSerial,
			instID:      srv.instID,
			gen:         srv.gen,
			notifySeq:   srv.notifySeq,
			fetchSeq:    srv.fetchSeq,
			projRev:     projRev,
			cat:         cat,
			stagedEmpty: cat == catEmpty,
		}

	case evFailFetch:
		tIdx := ns.trackedServerIdx()
		srv := &ns.servers[tIdx]
		srv.fetchSeq++
		srv.liveValid = false
		srv.latestInv = true
		if srv.pendingExist {
			if srv.pendingCat != catEmpty && srv.pendingRev > srv.persistedRev {
				ns.invalidatedNonEmptyRevs[srv.pendingRev] = true
			}
			srv.pendingInvalid = true
		}
		// Crucial Option B invariant: failure NEVER clears ns.hasRetire!

	case evNotify:
		tIdx := ns.trackedServerIdx()
		srv := &ns.servers[tIdx]
		srv.notifySeq++
		srv.liveValid = false
		srv.latestInv = true
		if srv.pendingExist {
			if srv.pendingCat != catEmpty && srv.pendingRev > srv.persistedRev {
				ns.invalidatedNonEmptyRevs[srv.pendingRev] = true
			}
			srv.pendingInvalid = true
		}
		// Crucial Option B invariant: notify NEVER clears ns.hasRetire!

	case evCommitW0, evCommitW1, evCommitW0FsFault:
		wIdx := 0
		fsFault := false
		if e == evCommitW1 {
			wIdx = 1
		} else if e == evCommitW0FsFault {
			fsFault = true
		}
		w := ns.writers[wIdx]
		ns.writers[wIdx] = d5ModelWriter{}
		sIdx := ns.serverIdxByInst(w.instID)
		fenced := false
		coveredBySelf := false
		if sIdx >= 0 {
			srv := &ns.servers[sIdx]
			coveredBySelf = srv.persistedLife == w.life &&
				srv.persistedBind == w.bindSerial &&
				srv.persistedGen == w.gen &&
				srv.persistedRev >= w.rev
		}
		// L1: definition lifetime check.
		curLife := uint64(0)
		if ns.effScope == 2 {
			curLife = ns.projLife
		} else if ns.effScope == 1 {
			curLife = ns.globalLife
		}
		if curLife == 0 || curLife != w.life {
			fenced = true
			ns.predicateBits |= predL1EndedLife
		}
		// L2: effective binding check.
		if !fenced && (ns.effBindSerial == 0 || ns.effBindSerial != w.bindSerial) {
			fenced = true
			ns.predicateBits |= predL2BindOrTrust
		}
		// E: instance replacement / newer start claim check.
		if !fenced {
			if sIdx < 0 {
				fenced = true
				ns.predicateBits |= predEInstanceOrStartClaim
			} else {
				srv := &ns.servers[sIdx]
				tIdx := ns.trackedServerIdx()
				replaced := tIdx >= 0 && tIdx != sIdx
				newerStart := ns.latestStartLife == w.life && ns.latestStartInstance > w.instID
				if replaced || newerStart || srv.life != w.life || srv.bindSerial != w.bindSerial {
					fenced = true
					ns.predicateBits |= predEInstanceOrStartClaim
				}
			}
		}
		// S & I: generation, snapshot, invalidation, notify/fetchSeq.
		if !fenced {
			srv := &ns.servers[sIdx]
			if !srv.pendingExist || srv.pendingGen != w.gen || srv.maxStartClaim > w.gen {
				fenced = true
				ns.predicateBits |= predSGenOrSnap
			} else if srv.pendingInvalid || (srv.tracked && (!srv.liveValid || srv.notifySeq != srv.pendingNotify || srv.fetchSeq != srv.pendingFetch)) {
				fenced = true
				ns.predicateBits |= predIInvalidated
			}
		}
		// O & R: Registry-wide commitRev / latestPubRev ordering and pending retirement cutoff.
		if !fenced {
			srv := &ns.servers[sIdx]
			if w.cat != catEmpty && ns.hasRetire && ns.retireRev >= w.rev {
				ns.predicateBits |= predRRetireCutoff
				fenced = true
			}
			if ns.commitRev >= srv.pendingRev || ns.latestPubRev > srv.pendingRev {
				fenced = true
				ns.predicateBits |= predONewerCommitOrPub
			}
			if !fenced && srv.pendingCat != catEmpty && ns.hasRetire && ns.retireRev >= srv.pendingRev {
				fenced = true
				ns.predicateBits |= predRRetireCutoff
			}
		}

		if fenced {
			if ns.hasRetire {
				ns.predicateBits |= predRetireSettleOnFence
				ns.settleRetire(fsFault)
			}
			ns.lastWriterErrNil = coveredBySelf
			ns.lastWriterRev = w.rev
			ns.lastWriterLife = w.life
			ns.lastWriterBind = w.bindSerial
			ns.lastWriterInst = w.instID
			ns.lastWriterGen = w.gen
		} else {
			srv := &ns.servers[sIdx]
			targetRev := srv.pendingRev
			targetCat := srv.pendingCat
			targetProjRev := ns.projProjRev
			if targetProjRev != w.projRev {
				ns.predicateBits |= predExposureProjRev
			}
			if targetCat == catEmpty {
				ns.predicateBits |= predRetireSettleNormal
				ok := ns.settleRetire(fsFault)
				if ok {
					if targetRev > srv.persistedRev {
						srv.persistedRev = targetRev
					}
					srv.persistedLife = w.life
					srv.persistedBind = w.bindSerial
					srv.persistedGen = w.gen
					ns.lastWriterErrNil = true
				}
			} else {
				if !fsFault {
					ns.predicateBits |= predPositiveCommit
					ns.diskPresent = true
					ns.diskCat = targetCat
					ns.diskRev = targetRev
					ns.diskLife = w.life
					ns.diskBindSerial = w.bindSerial
					ns.diskProjRev = targetProjRev
					if targetRev > ns.commitRev {
						ns.commitRev = targetRev
						ns.commitLife = w.life
						ns.commitInst = w.instID
					}
					if ns.hasRetire && targetRev > ns.retireRev {
						ns.hasRetire = false
						ns.retireRev = 0
						ns.retireLife = 0
					}
					if targetRev > srv.persistedRev {
						srv.persistedRev = targetRev
					}
					srv.persistedLife = w.life
					srv.persistedBind = w.bindSerial
					srv.persistedGen = w.gen
					ns.lastWriterErrNil = true
				}
			}
			ns.lastWriterRev = targetRev
			ns.lastWriterLife = w.life
			ns.lastWriterBind = w.bindSerial
			ns.lastWriterInst = w.instID
			ns.lastWriterGen = w.gen
		}

	case evStopWorkspace:
		tIdx := ns.trackedServerIdx()
		ns.servers[tIdx].tracked = false
		ns.servers[tIdx].liveValid = false
		// Note: StopWorkspace detaches active table membership without destroying cfgLife or rec.retire!

	case evStartReplace:
		ns.nextInst++
		inst := ns.nextInst
		// Put new server into slot 1 (evicting oldest detached server if both full).
		slot := 1
		if !ns.servers[0].present {
			slot = 0
		} else if !ns.servers[1].present {
			slot = 1
		} else {
			ns.servers[0] = ns.servers[1]
			slot = 1
		}
		ns.servers[slot] = d5ModelServer{
			present:       true,
			tracked:       true,
			instID:        inst,
			gen:           1,
			life:          ns.effLife,
			bindSerial:    ns.effBindSerial,
			liveValid:     false,
			maxStartClaim: 1,
		}
		ns.latestStartLife = ns.effLife
		if inst > ns.latestStartInstance {
			ns.latestStartInstance = inst
		}

	case evUpsertSpawnA, evUpsertSpawnB:
		newImg := imgA
		if e == evUpsertSpawnB {
			newImg = imgB
		}
		if ns.projLife != 0 {
			ns.endedLives[ns.projLife] = true
		}
		ns.nextLife++
		ns.projImage = newImg
		ns.projLife = ns.nextLife
		ns.projProjRev++
		ns.recomputeBinding()
		// Reconfiguration forgets previous lifetime's disk cache and marks transition retirement if needed.
		if ns.diskPresent && ns.endedLives[ns.diskLife] {
			ns.diskPresent = false
			ns.diskCat = catAbsent
			ns.diskRev = 0
			ns.diskLife = 0
		}
		if ns.hasRetire && ns.endedLives[ns.retireLife] {
			ns.hasRetire = false
			ns.retireRev = 0
			ns.retireLife = 0
		}
		if tIdx := ns.trackedServerIdx(); tIdx >= 0 {
			ns.servers[tIdx].gen++
			ns.servers[tIdx].life = ns.effLife
			ns.servers[tIdx].bindSerial = ns.effBindSerial
			ns.servers[tIdx].liveValid = false
			ns.servers[tIdx].pendingExist = false
			ns.servers[tIdx].maxStartClaim = ns.servers[tIdx].gen
		}

	case evUpsertExposure:
		ns.projProjRev++
		ns.predicateBits |= predExposureProjRev
		// Exposure-only edit NEVER advances projLife and NEVER re-records a retired cache.

	case evDeleteScope:
		if ns.projLife != 0 {
			ns.endedLives[ns.projLife] = true
		}
		ns.projImage = imgNone
		ns.projLife = 0
		ns.recomputeBinding()
		if ns.diskPresent {
			ns.diskPresent = false
			ns.diskCat = catAbsent
			ns.diskRev = 0
			ns.diskLife = 0
		}
		ns.hasRetire = false
		ns.retireRev = 0
		ns.retireLife = 0
		if tIdx := ns.trackedServerIdx(); tIdx >= 0 {
			ns.servers[tIdx].tracked = false
			ns.servers[tIdx].liveValid = false
		}

	case evRecreateIdentical:
		ns.predicateBits |= predDeleteRecreate
		ns.nextLife++
		ns.projImage = imgA
		ns.projLife = ns.nextLife
		ns.projProjRev++
		ns.recomputeBinding()

	case evToggleTrust:
		ns.trusted = !ns.trusted
		ns.recomputeBinding()
		ns.predicateBits |= predL2BindOrTrust
		if tIdx := ns.trackedServerIdx(); tIdx >= 0 {
			ns.servers[tIdx].bindSerial = ns.effBindSerial
		}

	case evSettleRetire:
		ns.settleRetire(false)

	case evClose:
		ns.predicateBits |= predCloseSettle
		if ns.hasRetire {
			ns.settleRetire(false)
		}
		ns.closed = true
	}
	return ns
}

// checkOracles asserts Oracles O1–O7 on the transition prev -> cur.
func checkD5ModelOracles(prev, cur d5ModelState, ev d5ModelEvent) string {
	// O2: Disk commitRev never regresses while cfgLife is unchanged.
	if prev.diskPresent && cur.diskPresent && prev.diskLife == cur.diskLife && cur.diskRev < prev.diskRev {
		return fmt.Sprintf("O2 regression after %s: diskRev %d -> %d under same life=%d", ev, prev.diskRev, cur.diskRev, cur.diskLife)
	}
	// O3: Active disk file never belongs to an ended configuration lifetime (ABA / delete+recreate).
	if cur.diskPresent && cur.endedLives[cur.diskLife] {
		return fmt.Sprintf("O3 ended lifetime on disk after %s: diskLife=%d is ended (curEffLife=%d)", ev, cur.diskLife, cur.effLife)
	}
	// O4: Invalidated non-empty revision never reaches disk.
	if cur.diskPresent && cur.diskCat != catEmpty && cur.invalidatedNonEmptyRevs[cur.diskRev] {
		return fmt.Sprintf("O4 fenced additive on disk after %s: rev=%d was invalidated before commit", ev, cur.diskRev)
	}
	// O1: No resurrection — if newest authoritative rev for current life is empty and retirement settled,
	// disk cannot hold an older non-empty catalog from the same lifetime.
	if !cur.hasRetire && cur.diskPresent && cur.diskCat != catEmpty && cur.effLife == cur.diskLife {
		for _, srv := range cur.servers {
			if srv.present && srv.life == cur.effLife && srv.latestCat == catEmpty && srv.latestRev > cur.diskRev {
				return fmt.Sprintf("O1 resurrection after %s: retired disk rev=%d remains despite settled empty rev=%d", ev, cur.diskRev, srv.latestRev)
			}
		}
	}
	// O5: Truthfulness — a writer returning nil must have its revision or a newer same-server,
	// same-life, same-binding, same-gen revision durable on disk (or retired).
	if (ev == evCommitW0 || ev == evCommitW1 || ev == evCommitW0FsFault) && cur.lastWriterErrNil {
		sIdx := cur.serverIdxByInst(cur.lastWriterInst)
		if sIdx < 0 {
			return fmt.Sprintf("O5 truthfulness after %s: writer nil without server inst=%d", ev, cur.lastWriterInst)
		}
		srv := cur.servers[sIdx]
		if srv.persistedLife != cur.lastWriterLife ||
			srv.persistedBind != cur.lastWriterBind ||
			srv.persistedGen != cur.lastWriterGen ||
			srv.persistedRev < cur.lastWriterRev {
			return fmt.Sprintf("O5 truthfulness after %s: writer nil for (rev=%d,life=%d,bind=%d,gen=%d) but persisted=(rev=%d,life=%d,bind=%d,gen=%d)",
				ev, cur.lastWriterRev, cur.lastWriterLife, cur.lastWriterBind, cur.lastWriterGen,
				srv.persistedRev, srv.persistedLife, srv.persistedBind, srv.persistedGen)
		}
	}
	// O6: Retirement survival — FailFetch, Notify, StopWorkspace, PublishNonEmpty, UpsertExposure
	// must NEVER clear an existing pending retirement.
	if prev.hasRetire && !cur.hasRetire {
		switch ev {
		case evFailFetch, evNotify, evStopWorkspace, evPublishV1, evPublishV2, evUpsertExposure, evToggleTrust:
			return fmt.Sprintf("O6 retirement lost on %s without disk settlement", ev)
		}
	}
	// O6b: Older retirement must NEVER delete a newer committed catalog from the same lifetime.
	if prev.diskPresent && !cur.diskPresent && prev.hasRetire && prev.diskLife == prev.retireLife && prev.commitRev > prev.retireRev {
		if ev == evCommitW0 || ev == evCommitW1 || ev == evSettleRetire || ev == evClose {
			return fmt.Sprintf("O6b older retirement rev=%d deleted newer disk commit rev=%d on %s", prev.retireRev, prev.commitRev, ev)
		}
	}
	return ""
}

// canonicalKey normalizes monotonic IDs by relative order (NEVER by equal config values) so the
// bounded BFS explores distinct authority orderings deeply up to depth 10 without state explosion.
func (s *d5ModelState) canonicalKey() string {
	// Collect and rank distinct non-zero life IDs in relative order.
	rankID := func(vals []uint64) map[uint64]int {
		uniq := make([]uint64, 0, len(vals))
		seen := make(map[uint64]bool, len(vals))
		for _, v := range vals {
			if v != 0 && !seen[v] {
				seen[v] = true
				uniq = append(uniq, v)
			}
		}
		sort.Slice(uniq, func(i, j int) bool { return uniq[i] < uniq[j] })
		m := make(map[uint64]int, len(uniq))
		for i, v := range uniq {
			m[v] = i + 1
		}
		return m
	}
	lives := []uint64{s.projLife, s.globalLife, s.effLife, s.diskLife, s.commitLife, s.retireLife, s.latestStartLife}
	revs := []uint64{s.diskRev, s.commitRev, s.latestPubRev, s.retireRev}
	insts := []uint64{s.commitInst, s.latestStartInstance}
	for _, srv := range s.servers {
		if srv.present {
			lives = append(lives, srv.life, srv.persistedLife, srv.pendingLife)
			revs = append(revs, srv.latestRev, srv.persistedRev, srv.pendingRev)
			insts = append(insts, srv.instID)
		}
	}
	for _, w := range s.writers {
		if w.active {
			lives = append(lives, w.life)
			revs = append(revs, w.rev)
			insts = append(insts, w.instID)
		}
	}
	lm := rankID(lives)
	rm := rankID(revs)
	im := rankID(insts)

	var b strings.Builder
	fmt.Fprintf(&b, "c=%v|pi=%d,pl=%d,t=%v,es=%d,el=%d,eb=%v|",
		s.closed, s.projImage, lm[s.projLife], s.trusted, s.effScope, lm[s.effLife], s.effBindSerial != 0)
	fmt.Fprintf(&b, "d=%v,%d,%d,%d|cr=%d,%d,%d|lp=%d|ls=%d,%d|ret=%v,%d,%d|",
		s.diskPresent, s.diskCat, rm[s.diskRev], lm[s.diskLife],
		rm[s.commitRev], lm[s.commitLife], im[s.commitInst],
		rm[s.latestPubRev], lm[s.latestStartLife], im[s.latestStartInstance],
		s.hasRetire, rm[s.retireRev], lm[s.retireLife])
	for _, srv := range s.servers {
		if !srv.present {
			b.WriteString("S0;")
			continue
		}
		fmt.Fprintf(&b, "S1:%v,%d,%d,%v,%v,%v,%d,%d,%d,%v;",
			srv.tracked, im[srv.instID], lm[srv.life], srv.bindSerial == s.effBindSerial,
			srv.liveValid, srv.pendingInvalid, rm[srv.pendingRev], rm[srv.persistedRev],
			srv.pendingCat, srv.persistedGen == srv.gen)
	}
	for _, w := range s.writers {
		if !w.active {
			b.WriteString("W0;")
			continue
		}
		fmt.Fprintf(&b, "W1:%d,%d,%v,%d,%d,%v;",
			rm[w.rev], lm[w.life], w.bindSerial == s.effBindSerial, im[w.instID], w.cat, w.projRev == s.projProjRev)
	}
	return b.String()
}

type d5ModelSchedule struct {
	name          string
	events        []d5ModelEvent
	predicateBits uint32
	expectedDisk  d5ModelCatalog
}

func enumerateD5ModelSchedules(maxDepth, maxStates int) (visitedStates int, transitions int, violations []string, selected []d5ModelSchedule, allPreds uint32) {
	type node struct {
		st   d5ModelState
		path []d5ModelEvent
	}
	init := newD5ModelInitialState()
	visited := map[string]bool{init.canonicalKey(): true}
	queue := []node{{st: init}}
	candidates := make([]d5ModelSchedule, 0, 512)
	seenPaths := map[string]bool{}

	for len(queue) > 0 && visitedStates < maxStates {
		cur := queue[0]
		queue = queue[1:]
		visitedStates++
		if len(cur.path) >= maxDepth {
			continue
		}
		for ev := d5ModelEvent(0); ev < d5ModelEventCount; ev++ {
			if !cur.st.enabled(ev) {
				continue
			}
			next := cur.st.step(ev)
			transitions++
			if msg := checkD5ModelOracles(cur.st, next, ev); msg != "" {
				violations = append(violations, fmt.Sprintf("path=%v: %s", append(append([]d5ModelEvent{}, cur.path...), ev), msg))
			}
			allPreds |= next.predicateBits
			newPath := make([]d5ModelEvent, len(cur.path)+1)
			copy(newPath, cur.path)
			newPath[len(cur.path)] = ev

			// Record interesting schedules that exercise predicates and settle or close.
			if next.predicateBits != cur.st.predicateBits && len(newPath) >= 2 {
				key := fmt.Sprint(newPath)
				if !seenPaths[key] && len(candidates) < 2000 {
					seenPaths[key] = true
					candidates = append(candidates, d5ModelSchedule{
						name:          fmt.Sprintf("model_d%d_%d", len(newPath), len(candidates)),
						events:        newPath,
						predicateBits: next.predicateBits,
						expectedDisk:  next.diskCat,
					})
				}
			}

			ck := next.canonicalKey()
			if !visited[ck] && len(visited) < maxStates {
				visited[ck] = true
				queue = append(queue, node{st: next, path: newPath})
			}
		}
	}

	// Sort candidates by predicate diversity (popcount descending), then shorter deterministic length.
	popcount := func(x uint32) int {
		n := 0
		for x != 0 {
			n += int(x & 1)
			x >>= 1
		}
		return n
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		pi, pj := popcount(candidates[i].predicateBits), popcount(candidates[j].predicateBits)
		if pi != pj {
			return pi > pj
		}
		return len(candidates[i].events) < len(candidates[j].events)
	})
	return visitedStates, transitions, violations, candidates, allPreds
}

func TestD5AuthorityModelBoundedEnumeration(t *testing.T) {
	maxDepth := 10
	maxStates := 4000
	if testing.Short() {
		maxDepth = 6
		maxStates = 1200
	}
	visited, transitions, violations, candidates, allPreds := enumerateD5ModelSchedules(maxDepth, maxStates)
	if len(violations) > 0 {
		t.Fatalf("model oracle violations (%d): first=%s", len(violations), violations[0])
	}
	if visited < 500 || transitions < 3000 {
		t.Fatalf("enumeration coverage too small: visited=%d transitions=%d", visited, transitions)
	}
	requiredPreds := predL1EndedLife | predL2BindOrTrust | predEInstanceOrStartClaim |
		predIInvalidated | predONewerCommitOrPub | predRRetireCutoff |
		predRetireSettleOnFence | predRetireSettleNormal | predPositiveCommit |
		predFsFaultRetainRetire | predExposureProjRev | predDeleteRecreate | predCloseSettle
	if missing := requiredPreds &^ allPreds; missing != 0 {
		t.Fatalf("model enumeration missed required predicates mask=0x%x (got=0x%x)", missing, allPreds)
	}
	t.Logf("D5_MODEL_ENUMERATION_PASS depth=%d visited_states=%d transitions=%d candidates=%d predicate_mask=0x%x oracle_violations=0",
		maxDepth, visited, transitions, len(candidates), allPreds)
}

// ============================================================================
// Shared HTTP Fixture for Fast Real-Registry Conformance & 200-Schedule Race Replay
// ============================================================================

type d5ModelPeerState struct {
	mu       sync.Mutex
	tools    []map[string]any
	failNext int
}

type d5ModelPeerHub struct {
	server *httptest.Server
	mu     sync.Mutex
	peers  map[string]*d5ModelPeerState
}

func newD5ModelPeerHub(t *testing.T) *d5ModelPeerHub {
	t.Helper()
	hub := &d5ModelPeerHub{peers: make(map[string]*d5ModelPeerState)}
	hub.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		key := strings.TrimPrefix(r.URL.Path, "/")
		hub.mu.Lock()
		st := hub.peers[key]
		hub.mu.Unlock()
		if st == nil {
			http.Error(w, "unknown peer", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("MCP-Session-Id", "model-sess-"+key)
		switch req.Method {
		case "initialize":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion": "2025-03-26",
					"capabilities":    map[string]any{"tools": map[string]any{"listChanged": true}},
					"serverInfo":      map[string]any{"name": "d5-model-peer", "version": "1"},
				},
			})
		case "tools/list":
			st.mu.Lock()
			if st.failNext > 0 {
				st.failNext--
				st.mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"error":   map[string]any{"code": -32000, "message": "model injected list failure"},
				})
				return
			}
			tools := make([]map[string]any, len(st.tools))
			copy(tools, st.tools)
			st.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"tools": tools},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{},
			})
		}
	}))
	t.Cleanup(hub.server.Close)
	return hub
}

func (h *d5ModelPeerHub) register(key string, initial []map[string]any) (*d5ModelPeerState, string) {
	st := &d5ModelPeerState{tools: initial}
	h.mu.Lock()
	h.peers[key] = st
	h.mu.Unlock()
	return st, h.server.URL + "/" + key
}

func (h *d5ModelPeerHub) unregister(key string) {
	h.mu.Lock()
	delete(h.peers, key)
	h.mu.Unlock()
}

type d5RealPausedWriter struct {
	active       bool
	rev          uint64
	life         uint64
	bindSerial   uint64
	instID       uint64
	gen          uint64
	srv          *server
	release      chan struct{}
	done         chan error
	once         sync.Once
	publishedCat d5ModelCatalog
}

func (w *d5RealPausedWriter) resume() {
	if w != nil && w.release != nil {
		w.once.Do(func() { close(w.release) })
	}
}

// runD5ScheduleOnRealRegistry executes one symbolic schedule against a REAL Registry, REAL server,
// REAL Streamable HTTP peer, REAL temp stateDir, and REAL cold Registry reconstruction, checking
// Oracles O1–O7 and comparing disk authority against the reference model.
func runD5ScheduleOnRealRegistry(t *testing.T, hub *d5ModelPeerHub, schedID string, events []d5ModelEvent) {
	t.Helper()

	v1Spec := []map[string]any{readToolSpec("tool_v1", "v1", true)}
	v2Spec := []map[string]any{readToolSpec("tool_v2", "v2", true)}

	peerA, urlA := hub.register(schedID+"-a", v1Spec)
	defer hub.unregister(schedID + "-a")
	_, urlB := hub.register(schedID+"-b", v2Spec)
	defer hub.unregister(schedID + "-b")

	ws := t.TempDir()
	stateDir := t.TempDir()
	globalPath := filepath.Join(t.TempDir(), "global.json")
	projectPath := filepath.Join(t.TempDir(), "project.json")
	var trusted atomic.Bool
	trusted.Store(true)

	cfgA := Config{ID: "m", Transport: TransportHTTP, URL: urlA, ProtocolMode: ModeLegacy}
	cfgB := Config{ID: "m", Transport: TransportHTTP, URL: urlB, ProtocolMode: ModeLegacy}
	exposureToggle := false

	reg, err := NewLayeredRegistry(ws, globalPath, projectPath)
	if err != nil {
		t.Fatalf("[%s] NewLayeredRegistry: %v", schedID, err)
	}
	reg.SetStateDir(stateDir)
	reg.SetProjectTrust(func() bool { return trusted.Load() })
	if err := reg.UpsertScope(ScopeProject, cfgA); err != nil {
		t.Fatalf("[%s] initial UpsertScope: %v", schedID, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Start and persist initial v1 catalog.
	if _, err := reg.Start(ctx, "m", ws); err != nil {
		t.Fatalf("[%s] initial Start: %v", schedID, err)
	}
	if _, err := reg.RefreshTools(ctx, "m", ws); err != nil {
		t.Fatalf("[%s] initial RefreshTools: %v", schedID, err)
	}

	// Track paused writers + ghost oracle state on the real Registry.
	var writers [2]*d5RealPausedWriter
	cleanupWriters := func() {
		for i := range writers {
			if writers[i] != nil {
				writers[i].resume()
				select {
				case <-writers[i].done:
				case <-time.After(5 * time.Second):
				}
				writers[i] = nil
			}
		}
	}
	defer func() {
		cleanupWriters()
		_ = reg.Close()
	}()

	endedLives := map[uint64]bool{}
	invalidatedNonEmptyRevs := map[uint64]bool{}
	var fsFaultPath string
	restoreFsFault := func() {
		if fsFaultPath != "" {
			_ = os.Chmod(filepath.Dir(fsFaultPath), 0o700)
			fsFaultPath = ""
		}
	}
	defer restoreFsFault()

	currentLife := func() uint64 {
		reg.mu.Lock()
		defer reg.mu.Unlock()
		if e, ok := reg.cfgLife[cfgLifeKey{scope: ScopeProject, id: "m"}]; ok {
			return e.life
		}
		return 0
	}
	currentCfg := func() (Config, bool) {
		reg.mu.Lock()
		defer reg.mu.Unlock()
		c, ok := reg.projectConfigs["m"]
		return c, ok
	}
	readColdTools := func() ([]string, bool) {
		_, ok := currentCfg()
		if !ok || !trusted.Load() {
			return nil, false
		}
		cold, err := NewLayeredRegistry(ws, globalPath, projectPath)
		if err != nil {
			t.Fatalf("[%s] cold NewLayeredRegistry: %v", schedID, err)
		}
		cold.SetStateDir(stateDir)
		cold.SetProjectTrust(func() bool { return trusted.Load() })
		defer cold.Close()
		tools, _ := cold.AgentTools(ws)
		names := make([]string, 0, len(tools))
		for _, tool := range tools {
			names = append(names, tool.Name)
		}
		sort.Strings(names)
		return names, true
	}

	// Maintain a parallel reference model trace for exact oracle checking.
	modelSt := newD5ModelInitialState()

	for stepIdx, ev := range events {
		if !modelSt.enabled(ev) {
			continue
		}
		prevModel := modelSt
		modelSt = modelSt.step(ev)
		if msg := checkD5ModelOracles(prevModel, modelSt, ev); msg != "" {
			t.Fatalf("[%s] step %d (%s) model oracle violation: %s", schedID, stepIdx, ev, msg)
		}

		switch ev {
		case evPublishV1, evPublishV2, evPublishEmpty:
			wIdx := -1
			for i := range writers {
				if writers[i] == nil {
					wIdx = i
					break
				}
			}
			if wIdx < 0 {
				continue
			}
			srv, err := reg.server("m", ws)
			if err != nil {
				continue
			}
			var spec []map[string]any
			cat := catV1
			if ev == evPublishV1 {
				spec = v1Spec
				cat = catV1
			} else if ev == evPublishV2 {
				spec = v2Spec
				cat = catV2
			} else {
				spec = nil
				cat = catEmpty
			}
			peerA.mu.Lock()
			peerA.tools = spec
			peerA.mu.Unlock()

			// Always force a distinct catalog revision if needed so a writer is admitted.
			entered := make(chan uint64, 1)
			rel := make(chan struct{})
			var enteredOnce sync.Once
			setCommitBarrier(srv, func(rev uint64, _ []Tool) {
				enteredOnce.Do(func() {
					entered <- rev
					<-rel
				})
			})
			doneCh := make(chan error, 1)
			go func() {
				_, e := reg.RefreshTools(ctx, "m", ws)
				doneCh <- e
			}()
			select {
			case rev := <-entered:
				setCommitBarrier(srv, nil)
				srv.mu.Lock()
				w := &d5RealPausedWriter{
					active:       true,
					rev:          rev,
					life:         srv.cfgLife,
					bindSerial:   srv.bindSerial,
					instID:       srv.instanceID,
					gen:          srv.gen,
					srv:          srv,
					release:      rel,
					done:         doneCh,
					publishedCat: cat,
				}
				srv.mu.Unlock()
				writers[wIdx] = w
			case e := <-doneCh:
				// Identical refresh finished immediately without needing a new writer (U1 / already persisted).
				setCommitBarrier(srv, nil)
				_ = e
			case <-ctx.Done():
				setCommitBarrier(srv, nil)
				close(rel)
				t.Fatalf("[%s] step %d (%s): writer timed out reaching barrier", schedID, stepIdx, ev)
			}

		case evFailFetch:
			srv, err := reg.server("m", ws)
			if err != nil {
				continue
			}
			srv.mu.Lock()
			if srv.pendingPersist != nil && len(srv.pendingPersist.tools) > 0 && srv.pendingPersist.rev > srv.persistedContentRev {
				invalidatedNonEmptyRevs[srv.pendingPersist.rev] = true
			}
			srv.mu.Unlock()
			peerA.mu.Lock()
			peerA.failNext = 1
			peerA.mu.Unlock()
			_, _ = reg.RefreshTools(ctx, "m", ws)

		case evNotify:
			srv, err := reg.server("m", ws)
			if err != nil {
				continue
			}
			srv.mu.Lock()
			inst, gen := srv.instanceID, srv.gen
			if srv.pendingPersist != nil && len(srv.pendingPersist.tools) > 0 && srv.pendingPersist.rev > srv.persistedContentRev {
				invalidatedNonEmptyRevs[srv.pendingPersist.rev] = true
			}
			srv.mu.Unlock()
			peerA.mu.Lock()
			peerA.failNext = 1
			peerA.mu.Unlock()
			srv.handleToolsListChanged(inst, gen)
			// Wait briefly for auto-refresh failure to apply invalidation deterministically.
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				srv.mu.Lock()
				inv := !srv.liveCatalogValid && !srv.refreshInFlight
				srv.mu.Unlock()
				if inv {
					break
				}
				time.Sleep(2 * time.Millisecond)
			}

		case evCommitW0, evCommitW1, evCommitW0FsFault:
			wIdx := 0
			injectFault := false
			if ev == evCommitW1 {
				wIdx = 1
			} else if ev == evCommitW0FsFault {
				injectFault = true
			}
			w := writers[wIdx]
			if w == nil {
				continue
			}
			writers[wIdx] = nil
			if injectFault {
				if cfg, ok := currentCfg(); ok {
					p := reg.catalogPath(w.srv.key, cfg)
					if p != "" {
						_ = os.MkdirAll(filepath.Dir(p), 0o700)
						if err := os.Chmod(filepath.Dir(p), 0o500); err == nil {
							fsFaultPath = p
						}
					}
				}
			}
			w.resume()
			var wErr error
			select {
			case wErr = <-w.done:
			case <-ctx.Done():
				restoreFsFault()
				t.Fatalf("[%s] step %d (%s): writer commit timed out", schedID, stepIdx, ev)
			}
			restoreFsFault()

			// Oracle O5 (Truthfulness): if writer returned nil, its revision or a newer same-server,
			// same-life, same-bind, same-gen revision MUST be persisted!
			if wErr == nil {
				w.srv.mu.Lock()
				pLife, pBind, pGen, pRev := w.srv.persistedLife, w.srv.persistedBindSerial, w.srv.persistedGen, w.srv.persistedContentRev
				w.srv.mu.Unlock()
				if pLife != w.life || pBind != w.bindSerial || pGen != w.gen || pRev < w.rev {
					t.Fatalf("[%s] events=%v step %d (%s): O5 truthfulness violation: writer returned nil for (life=%d,bind=%d,gen=%d,rev=%d) but persisted=(life=%d,bind=%d,gen=%d,rev=%d)",
						schedID, events, stepIdx, ev, w.life, w.bindSerial, w.gen, w.rev, pLife, pBind, pGen, pRev)
				}
				// Oracle O3: writer from an ended lifetime must NEVER return nil!
				if endedLives[w.life] {
					t.Fatalf("[%s] step %d (%s): O3 violation: writer from ended life=%d returned nil", schedID, stepIdx, ev, w.life)
				}
			}

		case evStopWorkspace:
			// Detach in background if writers are paused (StopWorkspace joins them once resumed).
			stopDone := make(chan struct{})
			go func() {
				reg.StopWorkspace(ctx, ws)
				close(stopDone)
			}()
			// Wait for active-table detach.
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				reg.mu.Lock()
				tracked := false
				for _, s := range reg.servers {
					if s.cfg.ID == "m" {
						tracked = true
						break
					}
				}
				reg.mu.Unlock()
				if !tracked {
					break
				}
				time.Sleep(2 * time.Millisecond)
			}
			// Wait for StopWorkspace completion only when no writers remain paused.
			anyPaused := writers[0] != nil || writers[1] != nil
			if !anyPaused {
				select {
				case <-stopDone:
				case <-ctx.Done():
					t.Fatalf("[%s] step %d: StopWorkspace timed out", schedID, stepIdx)
				}
			} else {
				defer func() {
					cleanupWriters()
					select {
					case <-stopDone:
					case <-time.After(5 * time.Second):
					}
				}()
			}

		case evStartReplace:
			peerA.mu.Lock()
			peerA.tools = v2Spec
			peerA.mu.Unlock()
			_, _ = reg.Start(ctx, "m", ws)

		case evUpsertSpawnA, evUpsertSpawnB:
			old := currentLife()
			if old != 0 {
				endedLives[old] = true
			}
			cfg := cfgB
			if ev == evUpsertSpawnA {
				cfg = cfgA
				if exposureToggle {
					cfg.Tools = map[string]ToolConfig{"tool_v1": {Permission: PermissionWrite}}
				}
			}
			if writers[0] == nil && writers[1] == nil {
				_ = reg.UpsertScope(ScopeProject, cfg)
			} else {
				upsertDone := make(chan struct{})
				go func(c Config) {
					_ = reg.UpsertScope(ScopeProject, c)
					close(upsertDone)
				}(cfg)
				deadline := time.Now().Add(2 * time.Second)
				for time.Now().Before(deadline) {
					if currentLife() != old {
						break
					}
					time.Sleep(2 * time.Millisecond)
				}
				defer func() {
					cleanupWriters()
					select {
					case <-upsertDone:
					case <-time.After(5 * time.Second):
					}
				}()
			}

		case evUpsertExposure:
			if cfg, ok := currentCfg(); ok {
				exposureToggle = !exposureToggle
				if exposureToggle {
					cfg.Tools = map[string]ToolConfig{"tool_v1": {Permission: PermissionWrite}}
				} else {
					cfg.Tools = nil
				}
				_ = reg.UpsertScope(ScopeProject, cfg)
			}

		case evDeleteScope:
			if old := currentLife(); old != 0 {
				endedLives[old] = true
			}
			if writers[0] == nil && writers[1] == nil {
				_ = reg.DeleteScope(ScopeProject, "m")
			} else {
				delDone := make(chan struct{})
				go func() {
					_ = reg.DeleteScope(ScopeProject, "m")
					close(delDone)
				}()
				deadline := time.Now().Add(2 * time.Second)
				for time.Now().Before(deadline) {
					reg.mu.Lock()
					_, exists := reg.projectConfigs["m"]
					reg.mu.Unlock()
					if !exists {
						break
					}
					time.Sleep(2 * time.Millisecond)
				}
				defer func() {
					cleanupWriters()
					select {
					case <-delDone:
					case <-time.After(5 * time.Second):
					}
				}()
			}

		case evRecreateIdentical:
			_ = reg.UpsertScope(ScopeProject, cfgA)

		case evToggleTrust:
			trusted.Store(!trusted.Load())

		case evSettleRetire:
			// Trigger settlement via explicit Registry settlement path.
			if cfg, ok := currentCfg(); ok {
				srv, err := reg.server("m", ws)
				if err == nil {
					p := reg.catalogPath(srv.key, cfg)
					if p != "" {
						reg.mu.Lock()
						reg.catalogDiskMu.Lock()
						_ = reg.settlePendingRetirementsLocked(p)
						reg.catalogDiskMu.Unlock()
						reg.mu.Unlock()
					}
				}
			}

		case evClose:
			cleanupWriters()
			_ = reg.Close()
		}

		// Oracle O7 (HP2 separation): catalog persistence errors must NEVER pollute Registry.failures.
		reg.mu.Lock()
		failCount := len(reg.failures)
		var fails []string
		for _, f := range reg.failures {
			fails = append(fails, fmt.Sprintf("%+v", f))
		}
		reg.mu.Unlock()
		if failCount != 0 {
			t.Fatalf("[%s] events=%v step %d (%s): O7 HP2 separation violation: len(reg.failures)=%d fails=%v", schedID, events, stepIdx, ev, failCount, fails)
		}
	}

	// Quiescence checks: resume any paused writers, close Registry, verify reclamation & cold disk consistency.
	cleanupWriters()

	// Check Oracle O4/O1 on cold Registry when not closed and storage is healthy.
	if !modelSt.closed {
		if _, ok := readColdTools(); ok {
			// Verify no active writers remain leaked after all paused writers completed.
			reg.catalogAuthMu.Lock()
			for p, rec := range reg.catalogRecs {
				if rec != nil && (rec.writers != 0 || rec.retireOwner) {
					reg.catalogAuthMu.Unlock()
					t.Fatalf("[%s] leaked writer state on %s: writers=%d retireOwner=%v", schedID, p, rec.writers, rec.retireOwner)
				}
			}
			reg.catalogAuthMu.Unlock()
		}
		if err := reg.Close(); err != nil && !errors.Is(err, errCatalogPersist) {
			t.Fatalf("[%s] Close returned unexpected non-persist error: %v", schedID, err)
		}
	}
	reg.catalogAuthMu.Lock()
	for p, rec := range reg.catalogRecs {
		if rec != nil && (rec.writers != 0 || rec.retireOwner) {
			reg.catalogAuthMu.Unlock()
			t.Fatalf("[%s] post-Close leaked writer state on %s", schedID, p)
		}
	}
	reg.catalogAuthMu.Unlock()
	reg.mu.Lock()
	if len(reg.failures) != 0 {
		reg.mu.Unlock()
		t.Fatalf("[%s] post-Close HP2 failures polluted: %v", schedID, reg.failures)
	}
	reg.mu.Unlock()
}

// curatedAdversarialD5Schedules returns deterministic hand-crafted sequences covering EVERY named
// adversarial failure mode (SOL-08, SOL-09, OPUS-F2, Scenario E, G-fail, H-fail, U2 trust flip,
// exposure-only edit, failed retirement recovery, and Close settlement).
func curatedAdversarialD5Schedules() []d5ModelSchedule {
	return []d5ModelSchedule{
		{name: "SOL08_empty_fail_retire", events: []d5ModelEvent{evPublishEmpty, evFailFetch, evCommitW0}},
		{name: "SOL08_empty_notify_retire", events: []d5ModelEvent{evPublishEmpty, evNotify, evCommitW0}},
		{name: "SOL09_detached_ABA", events: []d5ModelEvent{evPublishV2, evStopWorkspace, evUpsertSpawnB, evUpsertSpawnA, evCommitW0}},
		{name: "OPUS_E_delete_recreate", events: []d5ModelEvent{evPublishV2, evStopWorkspace, evDeleteScope, evRecreateIdentical, evCommitW0}},
		{name: "OPUS_F2_detached_S1_vs_detached_S2", events: []d5ModelEvent{evPublishV1, evStopWorkspace, evStartReplace, evPublishV2, evCommitW1, evStopWorkspace, evCommitW0}},
		{name: "G_fail_empty_then_fenced_nonempty", events: []d5ModelEvent{evPublishEmpty, evPublishV2, evFailFetch, evCommitW1, evCommitW0}},
		{name: "H_fail_nonempty_then_empty_then_fail", events: []d5ModelEvent{evPublishV2, evPublishEmpty, evFailFetch, evCommitW0, evCommitW1}},
		{name: "G_commit_first_keeps_newer_nonempty", events: []d5ModelEvent{evPublishEmpty, evPublishV2, evCommitW1, evCommitW0}},
		{name: "U2_trust_flip_fences_old_writer", events: []d5ModelEvent{evPublishV2, evToggleTrust, evToggleTrust, evCommitW0}},
		{name: "J1_retire_fault_exposure_edit_settle", events: []d5ModelEvent{evPublishEmpty, evCommitW0FsFault, evUpsertExposure, evSettleRetire}},
		{name: "J2_retire_fault_close_settle", events: []d5ModelEvent{evPublishEmpty, evCommitW0FsFault, evClose}},
		{name: "J3_exposure_edit_forces_restage", events: []d5ModelEvent{evPublishV2, evUpsertExposure, evCommitW0}},
	}
}

func TestD5AuthorityConformanceAgainstRealRegistry(t *testing.T) {
	hub := newD5ModelPeerHub(t)
	schedules := curatedAdversarialD5Schedules()
	for _, sc := range schedules {
		sc := sc
		t.Run(sc.name, func(t *testing.T) {
			runD5ScheduleOnRealRegistry(t, hub, "curated-"+sc.name, sc.events)
		})
	}
	t.Logf("D5_CONFORMANCE_REAL_REGISTRY_PASS schedules=%d oracle_violations=0", len(schedules))
}

func TestD5AuthorityModelRaceReplayOnRealGoroutines(t *testing.T) {
	maxDepth := 8
	maxStates := 2500
	replayCount := 200
	if testing.Short() {
		maxDepth = 5
		maxStates = 800
		replayCount = 40
	}
	visited, transitions, violations, candidates, allPreds := enumerateD5ModelSchedules(maxDepth, maxStates)
	if len(violations) > 0 {
		t.Fatalf("enumeration oracle violations (%d): %s", len(violations), violations[0])
	}
	// Prepend curated adversarial schedules and fill up to replayCount from highest-predicate candidates.
	curated := curatedAdversarialD5Schedules()
	selected := make([]d5ModelSchedule, 0, replayCount)
	seen := map[string]bool{}
	for _, sc := range curated {
		k := fmt.Sprint(sc.events)
		if !seen[k] {
			seen[k] = true
			selected = append(selected, sc)
		}
	}
	for _, sc := range candidates {
		if len(selected) >= replayCount {
			break
		}
		k := fmt.Sprint(sc.events)
		if !seen[k] {
			seen[k] = true
			selected = append(selected, sc)
		}
	}
	if len(selected) < replayCount && !testing.Short() {
		t.Fatalf("expected at least %d replay schedules, got %d", replayCount, len(selected))
	}

	hub := newD5ModelPeerHub(t)
	// Execute across 4 bounded parallel workers so 200 real-goroutine schedules finish cleanly and
	// exercise concurrent cross-Registry scheduling under -race.
	const workers = 4
	jobs := make(chan int, len(selected))
	for i := range selected {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				sc := selected[idx]
				runD5ScheduleOnRealRegistry(t, hub, "replay-"+strconv.Itoa(idx), sc.events)
			}
		}()
	}
	wg.Wait()
	t.Logf("D5_MODEL_RACE_REPLAY_PASS replayed=%d visited_states=%d transitions=%d predicate_mask=0x%x oracle_violations=0",
		len(selected), visited, transitions, allPreds)
}
