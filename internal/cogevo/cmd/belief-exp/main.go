// Command belief-exp runs EXP-005 (docs/cognitive-evolution/experiments/EXP-005-evidence-binding-and-propagation.md).
// -part a checks the propagation arms against the oracle on generated cases. -part bc binds the notes of
// stored LumenCortex TB2 trials to the earlier observations they rest on, finds the later calls that
// would flag them, and draws the pairs a labeller judges, one split at a time. -score scores the labels.
// It calls no model. Committed output holds counts, ids, labels and scores only; transcript text goes to
// the private directory.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"hash/fnv"
	"log"
	"os"
	"runtime"
	"strings"
	"time"
)

type options struct {
	part, score                                           string
	dbList, dbRoot, split, out, private, arm, key, labels string
	seed                                                  uint64
}

func main() {
	var o options
	flag.StringVar(&o.part, "part", "", "a: propagation against the oracle; bc: binding and triggers over the TB2 trials")
	flag.StringVar(&o.score, "score", "", "score mode: bind or trig")
	flag.StringVar(&o.dbList, "dbs", "", "file listing LumenCortex databases, relative to -dbroot")
	flag.StringVar(&o.dbRoot, "dbroot", "", "root the database list is relative to")
	flag.StringVar(&o.split, "split", "", "dev or test (EXP-003 §4)")
	flag.StringVar(&o.out, "out", "", "directory for committed output (counts, ids, scores)")
	flag.StringVar(&o.private, "private", "", "directory for transcript-derived files (outside the repository)")
	flag.StringVar(&o.arm, "arm", "", "the bind-D-K arm chosen on dev: Part C on both splits, the only binder labelled on test")
	flag.StringVar(&o.key, "key", "", "score mode: the key file of a pair draw")
	flag.StringVar(&o.labels, "labels", "", "score mode: the labels, {\"id\": \"Y\"|\"N\"}")
	flag.Uint64Var(&o.seed, "seed", 5, "sampling seed")
	flag.Parse()
	var err error
	switch {
	case o.score != "":
		err = score(o)
	case o.part == "a":
		err = partA(o)
	case o.part == "bc":
		err = partBC(o)
	default:
		err = fmt.Errorf("-part a, -part bc or -score bind|trig is required")
	}
	if err != nil {
		log.Fatal(err)
	}
}

// splitOf assigns a trial to dev or test by its key: EXP-003 §4, unchanged (EXP-005 §4).
func splitOf(key string) string {
	h := fnv.New32a()
	h.Write([]byte("exp003:" + key))
	if h.Sum32()%2 == 0 {
		return "dev"
	}
	return "test"
}

func hash64(s string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(s))
	return h.Sum64()
}

func meta(started time.Time, extra map[string]any) map[string]any {
	m := map[string]any{
		"args": redactHome(os.Args[1:]), "at": time.Now().UTC().Format(time.RFC3339), "seconds": time.Since(started).Seconds(),
		"go": runtime.Version(), "goarch": runtime.GOARCH,
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func redactHome(args []string) []string {
	home, _ := os.UserHomeDir()
	out := make([]string, len(args))
	for i, a := range args {
		if home != "" {
			a = strings.ReplaceAll(a, home, "~")
		}
		out[i] = a
	}
	return out
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}
