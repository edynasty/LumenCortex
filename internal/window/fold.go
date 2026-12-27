package window

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/protocol"
)

// Fold is an authorized, frozen replacement for whole assistant/tool groups.
// Revision zero represents withdrawal, never permission to send anchor text.
type Fold struct {
	From, Through, Revision int64
	Anchor                  string
}

// Entry projects the fold without copying any field from the assistant or its results.
func (f Fold) Entry() Entry {
	return Entry{
		Seq: f.From, Through: f.Through, FoldRevision: f.Revision,
		Msg: protocol.Message{Role: "user", Origin: protocol.OriginContextView, Content: f.Anchor},
	}
}

func (f Fold) valid() bool {
	return f.From >= 0 && f.Through > f.From && f.Revision >= 0 &&
		(f.Revision == 0) == (f.Anchor == WithheldContent) &&
		len(f.Anchor) <= 1024 && strings.TrimSpace(f.Anchor) != "" && utf8.ValidString(f.Anchor)
}

func (e Entry) validAnchor() bool {
	m := e.Msg
	return m.Role == "user" && m.Origin == protocol.OriginContextView &&
		m.Name == "" && m.ToolCallID == "" && len(m.ToolCalls) == 0 && len(m.Images) == 0 &&
		e.EchoTokens == 0 && !e.shaken && (Fold{e.Seq, e.Through, e.FoldRevision, m.Content}).valid()
}

// ApplyFolds projects sorted, disjoint intervals. An interval may be entirely
// outside this retained suffix, but may not cover a partial group or replace
// another anchor. Eligibility that depends on run state (unread rows, repair,
// receipts, savings and source fences) is decided before activation.
func ApplyFolds(rows []Entry, folds []Fold) ([]Entry, error) {
	groups, err := Groups(rows)
	if err != nil {
		return nil, err
	}
	var out []Entry
	copied, pos := 0, 0
	for i, f := range folds {
		if !f.valid() || i > 0 && folds[i-1].Through >= f.From {
			return nil, fmt.Errorf("window: invalid or overlapping fold at seq %d", f.From)
		}
		if len(rows) == 0 || f.Through < rows[0].Seq || f.From > rows[len(rows)-1].Last() {
			continue
		}
		for len(groups) > 0 && groups[0][0].Seq < f.From {
			pos += len(groups[0])
			groups = groups[1:]
		}
		if len(groups) == 0 || groups[0][0].Seq != f.From {
			return nil, fmt.Errorf("window: partial fold start at seq %d", f.From)
		}
		start := pos
		for len(groups) > 0 && groups[0][0].Seq <= f.Through {
			g := groups[0]
			if g[0].Msg.Role != "assistant" || len(g) < 2 {
				return nil, fmt.Errorf("window: fold crosses protected group at seq %d", g[0].Seq)
			}
			for _, e := range g {
				if e.Msg.Origin != "" || len(e.Msg.Images) != 0 || f.Revision != 0 && e.Msg.Content == WithheldContent {
					return nil, fmt.Errorf("window: fold crosses protected row at seq %d", e.Seq)
				}
			}
			pos += len(g)
			groups = groups[1:]
		}
		if rows[pos-1].Last() != f.Through {
			return nil, fmt.Errorf("window: partial fold end at seq %d", f.Through)
		}
		if out == nil {
			out = make([]Entry, 0, len(rows)-(pos-start)+1)
		}
		out = append(out, rows[copied:start]...)
		out = append(out, f.Entry())
		copied = pos
	}
	if out == nil {
		return rows, nil
	}
	return append(out, rows[copied:]...), nil
}
