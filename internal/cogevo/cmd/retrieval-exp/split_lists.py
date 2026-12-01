#!/usr/bin/env python3
"""EXP-001 post-hoc analysis A1 (docs/cognitive-evolution/experiments/EXP-001-session-log-retrieval.md §7.10).

Compares, at the same 8-item budget, a fused ranking (hybrid-lc+raw, RRF) with two separate lists:
the top 4 threads of lc-recall and the top 4 sessions of raw-exch-code. It reads only perquery.jsonl
or perquery.jsonl.gz (the 1-based rank of each method's first gold hit), so it needs no corpus access.

usage: split_lists.py RESULTS_DIR [RESULTS_DIR ...]
"""
import collections
import gzip
import json
import os
import sys

COLUMNS = ["lc@8", "raw@8", "fused@8", "split4+4", "lc@1", "raw@1", "fused@1", "either@1"]


def analyze(path):
    by_query = collections.defaultdict(dict)
    plain = os.path.join(path, "perquery.jsonl")
    with (open(plain, encoding="utf-8") if os.path.exists(plain) else gzip.open(plain + ".gz", "rt", encoding="utf-8")) as f:
        for line in f:
            r = json.loads(line)
            by_query[(r["world"], r["query"], r["type"])][r["method"]] = r["rank"]
    counts = collections.defaultdict(collections.Counter)
    for (_, _, typ), ranks in by_query.items():
        if typ == "ABSTAIN" or "lc-recall" not in ranks or "raw-exch-code" not in ranks:
            continue
        lc, raw, fused = ranks["lc-recall"], ranks["raw-exch-code"], ranks.get("hybrid-lc+raw", 0)
        c = counts[typ]
        c["n"] += 1
        c["lc@8"] += 1 <= lc <= 8
        c["raw@8"] += 1 <= raw <= 8
        c["fused@8"] += 1 <= fused <= 8
        c["split4+4"] += (1 <= lc <= 4) or (1 <= raw <= 4)
        c["lc@1"] += lc == 1
        c["raw@1"] += raw == 1
        c["fused@1"] += fused == 1
        c["either@1"] += lc == 1 or raw == 1
    print(f"## {path}")
    print("| Type | N | " + " | ".join(COLUMNS) + " |")
    print("|---|---:|" + "---:|" * len(COLUMNS))
    for typ in sorted(counts):
        c = counts[typ]
        cells = " | ".join(f"{c[k] / c['n']:.3f}" for k in COLUMNS)
        print(f"| {typ} | {c['n']} | {cells} |")
    print()


if __name__ == "__main__":
    for p in sys.argv[1:]:
        analyze(p)
