package corpus

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/ompsession"
	"github.com/edynasty/LumenCortex/internal/threadctx"
)

// ompErrorMarker is the line Core's OMP importer puts before an error tool result
// (internal/ompsession/convert.go).
const ompErrorMarker = "[error]\n"

// LoadOMP reads the newest limit top-level OMP sessions of one project directory (and their subagent
// transcripts when children is true) through Core's own importer, as LumenCortex would import them.
// Sessions last written at or after before are left out, so an experiment never reads its own
// transcript. Imported sessions carry no Task State: recall sees their goal and final answer only,
// the final answer being the last assistant text, as a run's final answer is.
func LoadOMP(root, project string, limit int, before time.Time, children bool) ([]*Session, error) {
	var out []*Session
	_, err := EachOMP(root, project, limit, before, children, func(tree []*Session) error {
		out = append(out, tree...)
		return nil
	})
	return out, err
}

// EachOMP is LoadOMP one top-level session at a time: fn receives the session followed by its subagent
// sessions, so a caller that does not keep them holds one transcript tree in memory. limit ≤ 0 reads
// every session. It returns how many session files could not be read and were left out.
func EachOMP(root, project string, limit int, before time.Time, children bool, fn func([]*Session) error) (skipped int, err error) {
	sums, err := ompsession.List(root)
	if err != nil {
		return 0, err
	}
	taken := 0
	for _, sum := range sums {
		if filepath.Base(filepath.Dir(sum.Path)) != project || !sum.ModTime.Before(before) {
			continue
		}
		if limit > 0 && taken == limit {
			break
		}
		s, _, err := ompsession.Read(sum.Path, children)
		if err != nil {
			skipped++
			continue
		}
		taken++
		var tree []*Session
		var walk func(s *ompsession.Session, parent string)
		walk = func(s *ompsession.Session, parent string) {
			conv, err := ompsession.Convert(s)
			if err != nil || len(conv.Messages) == 0 {
				return
			}
			id := sum.ID
			if s.Key != "" {
				id += "/" + s.Key
			}
			ss := &Session{ID: id, Source: sum.Path, Harness: HarnessOMP, Created: conv.CreatedAt, Calls: map[string]CallOutcome{}}
			ss.Thread.ID, ss.Thread.ParentID = id, parent
			ss.Thread.Goal = conv.Goal
			ss.Thread.Status = "completed"
			ss.Thread.UpdatedAt = conv.UpdatedAt
			for i := len(conv.Messages) - 1; i >= 0; i-- {
				if m := conv.Messages[i]; m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
					ss.Thread.Final = FirstChars(m.Content, threadctx.MaxFinalBytes)
					break
				}
			}
			ss.Msgs = conv.Messages
			ss.Seqs = make([]int64, len(conv.Messages))
			for i, m := range conv.Messages {
				ss.Seqs[i] = int64(i)
				if m.Role == "tool" && m.ToolCallID != "" {
					ss.Calls[m.ToolCallID] = CallOutcome{Known: true, OK: !strings.HasPrefix(m.Content, ompErrorMarker)}
				}
			}
			ss.Finish()
			tree = append(tree, ss)
			for _, c := range s.Children {
				walk(c, id)
			}
		}
		walk(s, "")
		if len(tree) > 0 {
			if err := fn(tree); err != nil {
				return skipped, err
			}
		}
	}
	if taken == 0 {
		return skipped, fmt.Errorf("no OMP sessions of %s under %s before %s", project, root, before.Format(time.DateOnly))
	}
	return skipped, nil
}
