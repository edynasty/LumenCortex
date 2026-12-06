package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
)

// Bars of EXP-005 §2 and the dev choice margin of §6.
const (
	bindBar    = 0.8
	recentBar  = 0.2
	triggerBar = 0.5
	choiceBar  = 0.85
)

func score(o options) error {
	if o.key == "" || o.labels == "" || o.out == "" {
		return fmt.Errorf("-key, -labels and -out are required")
	}
	var labels map[string]string
	if err := readJSON(o.labels, &labels); err != nil {
		return err
	}
	if err := os.MkdirAll(o.out, 0o755); err != nil {
		return err
	}
	switch o.score {
	case "bind":
		var key bindKey
		if err := readJSON(o.key, &key); err != nil {
			return err
		}
		s, err := scoreBind(key, labels, o.seed)
		if err != nil {
			return err
		}
		return writeScores(o, "bind", labels, s, func(w io.Writer) { writeBindScores(w, s) })
	case "trig":
		var key trigKey
		if err := readJSON(o.key, &key); err != nil {
			return err
		}
		s, err := scoreTrig(key, labels)
		if err != nil {
			return err
		}
		return writeScores(o, "trig", labels, s, func(w io.Writer) { writeTrigScores(w, s) })
	}
	return fmt.Errorf("-score must be bind or trig")
}

func writeScores(o options, kind string, labels map[string]string, s any, table func(io.Writer)) error {
	if err := writeJSON(filepath.Join(o.out, kind+"-labels.json"), labels); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(o.out, kind+"-scores.json"), s); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(o.out, kind+"-scores.md"))
	if err != nil {
		return err
	}
	defer f.Close()
	table(f)
	return nil
}

// checkLabels refuses a label set that does not answer every pair of the key with Y or N.
func checkLabels(ids []string, labels map[string]string) error {
	var missing []string
	for _, id := range ids {
		if l := labels[id]; l != "Y" && l != "N" {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("%d pairs without a Y/N label: %s", len(missing), strings.Join(missing, ", "))
	}
	return nil
}

type armScore struct {
	Arm       string  `json:"arm"`
	Precision share   `json:"precision"`
	Coverage  share   `json:"coverage"`
	MeanBound float64 `json:"meanBound"`
	// VsRecent is precision minus recent-3's over the same notes (H-BIND-2), bootstrap over notes.
	VsRecent *diff `json:"precisionMinusRecent3,omitempty"`
	yes      []float64
	bound    []float64
}

type choice struct {
	Arm  string `json:"arm"`
	Rule string `json:"rule"`
}

type bindScores struct {
	Split     string            `json:"split"`
	Notes     int               `json:"notes"`
	Pairs     int               `json:"pairs"`
	Arms      []armScore        `json:"arms"`
	Choice    *choice           `json:"devChoice,omitempty"`
	Decisions map[string]string `json:"decisions,omitempty"`
}

func scoreBind(key bindKey, labels map[string]string, seed uint64) (bindScores, error) {
	ids := make([]string, 0, len(key.Pairs))
	for id := range key.Pairs {
		ids = append(ids, id)
	}
	if err := checkLabels(ids, labels); err != nil {
		return bindScores{}, err
	}
	s := bindScores{Split: key.Split, Notes: len(key.Notes), Pairs: len(key.Pairs)}
	for _, a := range key.Arms {
		as := armScore{Arm: a}
		var yes, bound, covered int
		for _, n := range key.Notes {
			y := 0
			for _, id := range n.Arms[a] {
				if labels[id] == "Y" {
					y++
				}
			}
			yes, bound = yes+y, bound+len(n.Arms[a])
			if y > 0 {
				covered++
			}
			as.yes, as.bound = append(as.yes, float64(y)), append(as.bound, float64(len(n.Arms[a])))
		}
		as.Precision, as.Coverage = wilsonShare(yes, bound), wilsonShare(covered, len(key.Notes))
		as.MeanBound = ratio(float64(bound), float64(len(key.Notes)))
		s.Arms = append(s.Arms, as)
	}
	var recent *armScore
	for i := range s.Arms {
		if s.Arms[i].Arm == recentArm {
			recent = &s.Arms[i]
		}
	}
	if recent != nil {
		for i := range s.Arms {
			if a := &s.Arms[i]; a.Arm != recentArm {
				d := bootDiff(a.yes, a.bound, recent.yes, recent.bound, seed+hash64(a.Arm))
				a.VsRecent = &d
			}
		}
	}
	switch key.Split {
	case "dev":
		c := chooseBinder(s.Arms)
		s.Choice = &c
	case "test":
		for _, a := range s.Arms {
			if a.Arm == recentArm {
				continue
			}
			s.Decisions = map[string]string{"arm": a.Arm}
			s.Decisions["H-BIND-1"] = verdict(a.Coverage.Value >= bindBar && a.Precision.Value >= bindBar,
				fmt.Sprintf("coverage %.3f, precision %.3f, bars %.1f", a.Coverage.Value, a.Precision.Value, bindBar))
			if a.VsRecent != nil {
				s.Decisions["H-BIND-2"] = verdict(a.VsRecent.Value >= recentBar, fmt.Sprintf("difference %.3f, bar %.1f", a.VsRecent.Value, recentBar))
			}
		}
	}
	return s, nil
}

func verdict(ok bool, why string) string {
	if ok {
		return "not falsified (" + why + ")"
	}
	return "FALSIFIED (" + why + ")"
}

// chooseBinder applies EXP-005 §6: among the bind-D-K arms with precision ≥ 0.85, the highest note
// coverage, then higher precision, then smaller K; if none reaches 0.85, the highest precision (ties:
// coverage, then smaller K, an order the protocol leaves open).
func chooseBinder(arms []armScore) choice {
	var pool []armScore
	for _, a := range arms {
		if _, err := belief.ParseBinder(a.Arm); err == nil {
			pool = append(pool, a)
		}
	}
	k := func(a armScore) int { b, _ := belief.ParseBinder(a.Arm); return b.K }
	var qualified []armScore
	for _, a := range pool {
		if a.Precision.Value >= choiceBar {
			qualified = append(qualified, a)
		}
	}
	if len(qualified) > 0 {
		sort.SliceStable(qualified, func(i, j int) bool {
			x, y := qualified[i], qualified[j]
			if x.Coverage.Value != y.Coverage.Value {
				return x.Coverage.Value > y.Coverage.Value
			}
			if x.Precision.Value != y.Precision.Value {
				return x.Precision.Value > y.Precision.Value
			}
			return k(x) < k(y)
		})
		return choice{qualified[0].Arm, fmt.Sprintf("highest coverage among precision >= %.2f", choiceBar)}
	}
	sort.SliceStable(pool, func(i, j int) bool {
		x, y := pool[i], pool[j]
		if x.Precision.Value != y.Precision.Value {
			return x.Precision.Value > y.Precision.Value
		}
		if x.Coverage.Value != y.Coverage.Value {
			return x.Coverage.Value > y.Coverage.Value
		}
		return k(x) < k(y)
	})
	if len(pool) == 0 {
		return choice{}
	}
	return choice{pool[0].Arm, fmt.Sprintf("no arm reached precision %.2f: highest precision", choiceBar)}
}

func writeBindScores(w io.Writer, s bindScores) {
	fmt.Fprintf(w, "# EXP-005 Part B scores, %s split\n\nGenerated by `internal/cogevo/cmd/belief-exp -score bind`. %d note versions, %d labelled pairs. Precision = Y share of bound observations; coverage = share of notes with at least one Y. 95%% Wilson intervals; difference to recent-3 with a bootstrap interval over notes.\n\n", s.Split, s.Notes, s.Pairs)
	fmt.Fprintln(w, "| Arm | Precision | Note coverage | Mean bound | Precision − recent-3 |\n|---|---|---|---|---|")
	for _, a := range s.Arms {
		d := "—"
		if a.VsRecent != nil {
			d = fmt.Sprintf("%.3f [%.3f, %.3f]", a.VsRecent.Value, a.VsRecent.CI[0], a.VsRecent.CI[1])
		}
		fmt.Fprintf(w, "| %s | %s | %s | %.2f | %s |\n", a.Arm, pct(a.Precision), pct(a.Coverage), a.MeanBound, d)
	}
	if s.Choice != nil {
		fmt.Fprintf(w, "\nDev choice (§6): **%s** (%s).\n", s.Choice.Arm, s.Choice.Rule)
	}
	for _, h := range []string{"H-BIND-1", "H-BIND-2"} {
		if v, ok := s.Decisions[h]; ok {
			fmt.Fprintf(w, "\n%s (%s): %s.\n", h, s.Decisions["arm"], v)
		}
	}
}

type trigKey struct {
	Split string                  `json:"split"`
	Arm   string                  `json:"arm"`
	Pairs map[string]trigKeyEntry `json:"pairs"`
}

type trigScores struct {
	Split     string           `json:"split"`
	Arm       string           `json:"arm"`
	Precision share            `json:"precision"`
	ByKind    map[string]share `json:"byKind"`
	ByChannel map[string]share `json:"byChannel"`
	Decision  string           `json:"hBR3,omitempty"`
}

func scoreTrig(key trigKey, labels map[string]string) (trigScores, error) {
	ids := make([]string, 0, len(key.Pairs))
	for id := range key.Pairs {
		ids = append(ids, id)
	}
	if err := checkLabels(ids, labels); err != nil {
		return trigScores{}, err
	}
	s := trigScores{Split: key.Split, Arm: key.Arm, ByKind: map[string]share{}, ByChannel: map[string]share{}}
	yes, kindY, kindN, chY, chN := 0, map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	for _, id := range ids {
		e := key.Pairs[id]
		kindN[e.Kind]++
		chN[e.Channel]++
		if labels[id] == "Y" {
			yes++
			kindY[e.Kind]++
			chY[e.Channel]++
		}
	}
	s.Precision = wilsonShare(yes, len(ids))
	for k, n := range kindN {
		s.ByKind[k] = wilsonShare(kindY[k], n)
	}
	for k, n := range chN {
		s.ByChannel[k] = wilsonShare(chY[k], n)
	}
	if key.Split == "test" {
		s.Decision = verdict(s.Precision.Value >= triggerBar, fmt.Sprintf("precision %.3f, bar %.1f", s.Precision.Value, triggerBar))
	}
	return s, nil
}

func writeTrigScores(w io.Writer, s trigScores) {
	fmt.Fprintf(w, "# EXP-005 Part C scores, %s split\n\nGenerated by `internal/cogevo/cmd/belief-exp -score trig`. Basis from `%s`. Precision = share of first triggers labelled as making the note outdated; 95%% Wilson intervals.\n\n", s.Split, s.Arm)
	fmt.Fprintf(w, "| Pairs | Precision |\n|---|---|\n| all | %s |\n", pct(s.Precision))
	for _, group := range []map[string]share{s.ByKind, s.ByChannel} {
		keys := make([]string, 0, len(group))
		for k := range group {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(w, "| %s | %s |\n", k, pct(group[k]))
		}
	}
	if s.Decision != "" {
		fmt.Fprintf(w, "\nH-BR-3: %s.\n", s.Decision)
	}
}
