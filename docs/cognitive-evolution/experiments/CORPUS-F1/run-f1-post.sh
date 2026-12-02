#!/bin/bash
# Steps after run-f1.sh (2026-12-02), as run. Inputs: the frozen corpus, the binaries run-f1.sh built,
# the two labellers' files (EXP-008 §9 T2) and committed keys and labels. Outputs are the committed
# files named below; nothing here reads transcript text except lineage-exp, which writes counts and
# locators only.
set -eu
F=/Users/tangxingpeng/IdeaProjects/me/LumenCortex/archives/cogevo-corpus-f1-20261202
REPO=/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/cognitive-evolution
X=$REPO/docs/cognitive-evolution/experiments
(cd $F && shasum -a 256 -c --quiet MANIFEST.sha256)

# EXP-008 F1 test: labels of the two labellers (one fresh OMP task session per labeller and corpus),
# scored against the label key of the F1 test run.
R=$X/EXP-008/results/f1-test
jq -s 'add' /tmp/f1-label/out/labeller1-tb2.json /tmp/f1-label/out/labeller1-omp.json > $R/labels-l1.json
jq -s 'add' /tmp/f1-label/out/labeller2-tb2.json /tmp/f1-label/out/labeller2-omp.json > $R/labels-l2.json
for l in l1 l2; do
  rm -rf /tmp/f1-score-$l && mkdir -p /tmp/f1-score-$l
  /tmp/attention-exp-1ebae25 -score-key $R/label-key.json -score-labels $R/labels-$l.json -out /tmp/f1-score-$l
  cp /tmp/f1-score-$l/precision.json $R/precision-$l.json
  cp /tmp/f1-score-$l/precision.md $R/precision-$l.md
done
python3 $REPO/internal/cogevo/cmd/attention-exp/agreement.py $R/label-key.json $R/labels-l1.json $R/labels-l2.json \
  $R/agreement.json local/combo/deepseek-v4.1-flash:max local/combo/gpt-6.2-sol:high

# Lineage census of the frozen omp corpus with every labelled key (EXP-003 T6, EXP-008 §8).
/tmp/lineage-exp-1ebae25 -omp-root $F/omp \
  -keys "exp003-dev=$X/EXP-003/results/dev/pair-key.json,exp003-test=$X/EXP-003/results/test/pair-key.json,exp008-7cf9f78=$X/EXP-008/results/test/label-key.json,exp008-f1=$R/label-key.json" \
  -out $X/CORPUS-F1/results/lineage-omp

# EXP-003 T6: labelled precision on pairs that sit on no copied call.
for s in dev test; do
  python3 $REPO/internal/cogevo/cmd/lineage-exp/genuine.py $X/EXP-003/results/$s/pair-key.json \
    $X/EXP-003/results/$s/labels.json $X/CORPUS-F1/results/lineage-omp/census.json exp003-$s \
    $X/EXP-003/results/t6-f1-$s/genuine.json
done
