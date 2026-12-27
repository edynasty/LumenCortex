package runtime

import (
	"cmp"
	"context"
	"fmt"
	"io/fs"
	"iter"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/validity"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// Light is a request-local index of historical pointers, never a revalidation
// or promotion. Bound work before sampling files, not just the final splice.
const (
	maxLightCues  = 16 // at most one additional provenance ref per bridge
	maxLightFiles = 16
	lightHeader   = "[Light] Evicted pointers only; recheck."
)

func (s agentStore) LightFocus(ctx context.Context, id string, from, through int64) ([]session.LightTarget, error) {
	return s.store.LightFocus(ctx, id, from, through)
}

func (e *Engine) moveLight(ctx context.Context, id string, in agent.LightInput) (validity.Observation, error) {
	if in.Limit <= 0 || in.FirstSeq <= 0 && len(in.FoldRevisions) == 0 && len(in.Shaken) == 0 ||
		len(in.Paths)+len(in.Targets)+len(in.Symbols) == 0 {
		return validity.Observation{}, nil
	}
	ctx, _ = withWP8Read(ctx) // read only the bounded workspace binding, not the session body
	root, err := e.agentWorkspace(ctx, id)
	if err != nil {
		return validity.Observation{}, err
	}
	var reader knowledge.Reader
	if cognitionReadAllowed(ctx) {
		reader = e.boundCognitiveReader(root, id, in.RunID)
	}
	w := session.LightWindow{FirstSeq: in.FirstSeq, FoldRevisions: in.FoldRevisions, Shaken: in.Shaken, Withheld: in.Withheld}
	facts, fence, err := e.store.LightFacts(ctx, id, w, reader)
	if err != nil || len(facts) == 0 {
		return validity.Observation{}, err
	}
	cues, paths := lightNeighborhood(in, facts)
	if len(cues) == 0 {
		return validity.Observation{}, nil
	}
	var files repository.FilesSnapshot
	if len(paths) != 0 {
		guard := runtimeDiffPairGuard{workspace: root, protected: e.protected}
		guard.protected.WP8 = true
		for _, p := range paths {
			if err := guard.CheckPath(p); err != nil {
				return validity.Observation{}, err
			}
		}
		repo, err := repository.New(root)
		if err != nil {
			return validity.Observation{}, err
		}
		files, err = lightFileCut(ctx, repo, paths)
		if err != nil {
			return validity.Observation{}, err
		}
	}
	out := renderLight(cues, files, in.Limit)
	if out.Text == "" {
		return out, ctx.Err()
	}
	// Only equality evidence is needed here, never the State JSON or a row
	// body. A revocation after this check is caught again at admission.
	if now, err := e.agentWorkspace(ctx, id); err != nil {
		return validity.Observation{}, err
	} else if now != root {
		return validity.Observation{}, ErrContextObservationDrift
	}
	if state, _, err := e.store.LatestTaskStateBounded(ctx, id, 0); err != nil {
		return validity.Observation{}, err
	} else if state.Version != in.StateVersion {
		return validity.Observation{}, ErrContextObservationDrift
	}
	if last, err := e.store.NewestMessageSeq(ctx, id); err != nil {
		return validity.Observation{}, err
	} else if last != in.LastSeq {
		return validity.Observation{}, ErrContextObservationDrift
	}
	if now, err := e.store.FenceCursor(ctx); err != nil {
		return validity.Observation{}, err
	} else if now != fence {
		return validity.Observation{}, ErrContextObservationDrift
	}
	out.Fence = fence
	return out, ctx.Err()
}

type lightCue struct {
	fact, via *session.LightFact
}

// Only exact file identities and the store's typed support links are edges.
// A tool match can break a tie, never connect otherwise unrelated actions.
func lightKeys(f *session.LightFact) iter.Seq[string] {
	return func(yield func(string) bool) {
		for _, file := range f.Files {
			if !yield("file:" + file.Path) {
				return
			}
		}
		for _, key := range f.Links {
			if !yield(key) {
				return
			}
		}
	}
}

// lightNeighborhood consumes the bounded, evicted-only ledger slice. Rank
// folds first, then tool affinity, newest through-seq and finally stable ref.
// The first direct hit for a key is also its best supporting bridge.
func lightNeighborhood(in agent.LightInput, facts []session.LightFact) ([]lightCue, []string) {
	facts = slices.DeleteFunc(facts, func(f session.LightFact) bool {
		if slices.Contains(in.StateRefs, f.Ref) || len(f.Files) > maxLightFiles {
			return true
		}
		for _, key := range f.Links {
			if slices.Contains(in.StateRefs, key) {
				return true
			}
		}
		for _, file := range f.Files {
			p := file.Path
			if p == "." || !fs.ValidPath(p) || strings.ContainsRune(p, '\\') || strings.IndexFunc(p, unicode.IsControl) >= 0 || diag.MaskSecrets(p) != p {
				return true
			}
		}
		return false
	})
	rank := func(f session.LightFact) int {
		r := 0
		if f.Kind != "fold" {
			r += 2
		}
		if !slices.Contains(in.Tools, f.Tool) {
			r++
		}
		return r
	}
	slices.SortFunc(facts, func(a, b session.LightFact) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(b.Through, a.Through), strings.Compare(a.Ref, b.Ref))
	})
	// Freeze the first frontier before the second pass. Seed keys are -1;
	// all other entries point to a direct hit, never a second-hop neighbor.
	frontier := make(map[string]int)
	for _, path := range in.Paths {
		frontier["file:"+path] = -1
	}
	for _, symbol := range in.Symbols {
		frontier["symbol:"+symbol] = -1
	}
	for _, key := range in.Targets {
		frontier[key] = -1
	}
	for i := range facts {
		for key := range lightKeys(&facts[i]) {
			if frontier[key] != -1 {
				continue
			}
			for next := range lightKeys(&facts[i]) {
				if _, ok := frontier[next]; !ok {
					frontier[next] = i
				}
			}
			break
		}
	}
	var cues []lightCue
	var paths []string
	for i := range facts {
		best := len(facts)
		for key := range lightKeys(&facts[i]) {
			if via, ok := frontier[key]; ok {
				best = min(best, via)
			}
		}
		if best == len(facts) {
			continue
		}
		c := lightCue{fact: &facts[i]}
		if best >= 0 {
			c.via = &facts[best]
		}
		start := len(paths)
		for _, f := range []*session.LightFact{c.fact, c.via} {
			if f != nil {
				for _, file := range f.Files {
					if !slices.Contains(paths, file.Path) {
						paths = append(paths, file.Path)
					}
				}
			}
		}
		if len(paths) > maxLightFiles {
			paths = paths[:start] // never label a partially sampled cue as unchanged
			continue
		}
		cues = append(cues, c)
		if len(cues) == maxLightCues {
			break
		}
	}
	return cues, paths
}

// Bracket the named blobs with HEAD and the working-tree digest. Check the
// blobs twice too: git status alone cannot see ignored or same-stat edits.
func lightFileCut(ctx context.Context, repo *repository.Service, paths []string) (repository.FilesSnapshot, error) {
	before := repo.SnapshotWorkspace(ctx)
	files, err := repo.SnapshotFiles(ctx, paths)
	if err != nil {
		return repository.FilesSnapshot{}, err
	}
	again, err := repo.SnapshotFiles(ctx, paths)
	if err != nil {
		return repository.FilesSnapshot{}, err
	}
	after := repo.SnapshotWorkspace(ctx)
	if before.Ref() != after.Ref() || !slices.Equal(files.Files, again.Files) {
		return repository.FilesSnapshot{}, ErrContextObservationDrift
	}
	files.Complete = files.Complete && before.OK && before.Complete
	return files, ctx.Err()
}

var lightCheckID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func renderLight(cues []lightCue, files repository.FilesSnapshot, limit int) validity.Observation {
	var out validity.Observation
	text := lightHeader
	for _, cue := range cues {
		f := cue.fact
		var b strings.Builder
		fmt.Fprintf(&b, "\n%s [%d..%d]", f.Kind, f.From, f.Through)
		if f.Kind == "fold" && (f.Outcome == "confirmed" || f.Outcome == "refuted" || f.Outcome == "abandoned") {
			fmt.Fprintf(&b, " outcome=%s", f.Outcome)
		}
		if f.Kind == "check" && lightCheckID.MatchString(f.Target) && diag.MaskSecrets(f.Target) == f.Target {
			fmt.Fprintf(&b, " check:%s", f.Target)
		}
		if cue.via != nil {
			fmt.Fprintf(&b, " via [%d..%d]", cue.via.From, cue.via.Through)
		}
		for _, file := range f.Files {
			fmt.Fprintf(&b, " %q", file.Path)
			now, _ := files.Blob(file.Path)
			switch {
			case now == "" || file.Blob == "":
				b.WriteString(" [unknown: blob]")
			case now != file.Blob:
				fmt.Fprintf(&b, " [stale: changed since seq %d]", f.Through)
			case !files.Complete:
				b.WriteString(" [unknown: partial cut]")
			}
		}
		if len(f.Files) == 0 {
			b.WriteString(" [unknown: no file version]")
		}
		next := text + b.String()
		if window.Estimate(protocol.Message{Role: "user", Origin: protocol.OriginContextView, Content: next}) > limit {
			continue // keep complete pointers, labels and their provenance together
		}
		text = next
		for _, source := range []*session.LightFact{f, cue.via} {
			if source != nil && !slices.Contains(out.Refs, source.Ref) {
				out.Refs = append(out.Refs, source.Ref)
			}
		}
	}
	if len(out.Refs) != 0 {
		out.Text = text
	}
	return out
}
