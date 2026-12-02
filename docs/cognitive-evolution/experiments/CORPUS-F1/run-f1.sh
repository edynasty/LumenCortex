#!/bin/bash
# Corpus freeze F1 runs (2026-12-02). Every run reads the frozen, read-only corpus, never bench/evidence
# or ~/.omp. Part 1: EXP-008 §9 T1/T3 and EXP-003 T6 at 1ebae25. Part 2: WAL effect - each earlier
# experiment's frozen binary on the frozen tb2 corpus, to diff against its committed tb2 output.
set -u
F=/Users/tangxingpeng/IdeaProjects/me/LumenCortex/archives/cogevo-corpus-f1-20261202
REPO=/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-evolution
L=/tmp/cogevo-f1
O=/tmp/f1
P=/tmp/f1-private
DB="-dbs $F/lists/lc-dbs-real.txt -dbroot $F/tb2"
OMP="-omp-root $F/omp"
mkdir -p $O $P
echo "== verify freeze $(date +%T)"
(cd $F && shasum -a 256 -c --quiet MANIFEST.sha256) || { echo "FREEZE MISMATCH"; exit 1; }
echo "== freeze ok $(date +%T)"
build() { # commit, cmd, out
  local s=/tmp/cogevo-src-$1
  [ -d $s ] || { mkdir -p $s && (cd $REPO && git archive $1 | tar -x -C $s); } || return 1
  (cd $s && go build -buildvcs=false -o $3 ./internal/cogevo/cmd/$2)
}
build 1ebae25 attention-exp /tmp/attention-exp-1ebae25 && build 1ebae25 monitor-exp /tmp/monitor-exp-1ebae25 && build 1ebae25 lineage-exp /tmp/lineage-exp-1ebae25 || exit 1
build db3c23a monitor-exp /tmp/monitor-exp-db3c23a && build 7cf9f78 attention-exp /tmp/attention-exp-7cf9f78 && build d699007 belief-exp /tmp/belief-exp-d699007 || exit 1
build 18c878a retrieval-exp /tmp/retrieval-exp-18c878a && build f7dfe29 retrieval-exp /tmp/retrieval-exp-f7dfe29 || exit 1
step() { echo "== $1 $(date +%T)"; local n=$1; shift; "$@" > $L/$n.log 2>&1; echo "== exit $? $(date +%T)"; }
A=/tmp/attention-exp-1ebae25
M=/tmp/monitor-exp-1ebae25
# Part 1
step exp008-dev-tb2 $A $DB $OMP -corpora tb2 -split dev -labels 0 -out $O/exp008-dev-tb2 -private $P/exp008-dev-tb2
step exp008-dev-omp $A $DB $OMP -corpora omp -split dev -labels 0 -out $O/exp008-dev-omp -private $P/exp008-dev-omp
step exp008-test $A $DB $OMP -corpora tb2,omp -split test -labels 40 -seed 8 -out $O/exp008-test -private $P/exp008-test
step exp003-dev $M $DB $OMP -split dev -out $O/exp003-dev -private $P/exp003-dev
step exp003-test $M $DB $OMP -split test -out $O/exp003-test -private $P/exp003-test
step lineage-omp /tmp/lineage-exp-1ebae25 $OMP -out $O/lineage-omp
# Part 2: frozen binaries of earlier runs on the frozen tb2 corpus
step wal-exp008-dev /tmp/attention-exp-7cf9f78 $DB $OMP -corpora tb2 -split dev -labels 0 -out $O/wal-exp008-dev -private $P/wal-exp008-dev
step wal-exp008-test /tmp/attention-exp-7cf9f78 $DB $OMP -corpora tb2 -split test -labels 40 -seed 8 -out $O/wal-exp008-test -private $P/wal-exp008-test
step wal-exp003-dev /tmp/monitor-exp-db3c23a $DB $OMP -split dev -out $O/wal-exp003-dev -private $P/wal-exp003-dev
step wal-exp003-test /tmp/monitor-exp-db3c23a $DB $OMP -split test -out $O/wal-exp003-test -private $P/wal-exp003-test
step wal-exp005-test /tmp/belief-exp-d699007 -part bc -split test -arm bind-5-3 $DB -out $O/wal-exp005-test -private $P/wal-exp005-test
step wal-exp006-dev /tmp/retrieval-exp-18c878a -exp006 abstain -corpus tb2 $DB -seeds 61,62,63,64,65 -per-type 60 -split dev -private $P/wal-exp006 -out $O/wal-exp006-dev
step wal-exp006-test /tmp/retrieval-exp-18c878a -exp006 abstain -corpus tb2 $DB -seeds 61,62,63,64,65 -per-type 60 -split test -rule $REPO/docs/cognitive-evolution/experiments/EXP-006/results/abstain-tb2-dev/choice.json -private $P/wal-exp006 -out $O/wal-exp006-test
# EXP-001 R4 tb2 seed 1 (results-r4/tb2) without -embed: its embedding cache is keyed by text, so only lexical arms compare
step wal-exp001 /tmp/retrieval-exp-f7dfe29 -corpus tb2 $DB -per-type 40 -out $O/wal-exp001 -private $P/wal-exp001
echo "ALL DONE $(date +%T)"
