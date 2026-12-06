#!/bin/bash
# EXP-006 test and Part S re-run with the code frozen at 18c878a (EXP-006 §8 R1, R2).
# Sequential: Part S timings need no other harness job (§5).
set -u
BIN=/tmp/retrieval-exp-18c878a
EV=/Users/tangxingpeng/IdeaProjects/me/LumenCortex/bench/evidence
DEV=/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-evolution/docs/cognitive-evolution/experiments/EXP-006/results
OUT=/tmp/exp006-r3
OMP="-omp-root /Users/tangxingpeng/.omp/agent/sessions -omp-limit 40 -omp-before 2026-12-01"
TB2="-dbs /tmp/lc-dbs-real.txt -dbroot $EV"
run() { name=$1; shift; echo "== $name $(date +%T)"; "$BIN" "$@" > "$OUT/$name.log" 2>&1; echo "== $name exit $? $(date +%T)"; }
run abstain-tb2-test -exp006 abstain -corpus tb2 $TB2 -seeds 61,62,63,64,65 -per-type 60 -split test -rule $DEV/abstain-tb2-dev/choice.json -private /tmp/exp006-private/tb2 -out $OUT/abstain-tb2-test
run abstain-omp-test -exp006 abstain -corpus omp $OMP -seeds 61,62,63 -per-type 60 -split test -rule $DEV/abstain-omp-dev/choice.json -private /tmp/exp006-private/omp -out $OUT/abstain-omp-test
run intent-synth -exp006 abstain -corpus synth -seed 3 -out $OUT/intent-synth
run storage-synth -exp006 storage -corpus synth -seed 3 -out $OUT/storage-synth -scratch /tmp/exp006-private/scratch-synth
run storage-tb2 -exp006 storage -corpus tb2 $TB2 -seeds 61,62,63,64,65 -per-type 60 -out $OUT/storage-tb2 -scratch /tmp/exp006-private/scratch-tb2
run storage-omp -exp006 storage -corpus omp $OMP -seeds 61,62,63 -per-type 60 -out $OUT/storage-omp -scratch /tmp/exp006-private/scratch-omp
echo ALL DONE
