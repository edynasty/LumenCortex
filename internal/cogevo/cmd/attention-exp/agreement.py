#!/usr/bin/env python3
"""EXP-008 §6/§9 T2: agreement of two labellers and the precedent clusters of a labelled sample.

Reads committed files only: a label key (attention-exp -labels) and two label files {"id": "Y"|"N"}.
Writes agreement.json: per corpus and stratum, observed agreement and Cohen's kappa; per corpus, how
many distinct precedent units the `design` items show, the largest cluster, whether each labeller's
label is constant within every cluster, and each labeller's share of Y with every precedent weighted
once (the items of one precedent are not independent judgments).

usage: agreement.py <label-key.json> <labels-1.json> <labels-2.json> <out.json> <name-1> <name-2>
"""
import collections
import json
import sys


def kappa(ids, a, b):
    n = len(ids)
    agree = sum(a[i] == b[i] for i in ids)
    pa = sum(a[i] == "Y" for i in ids) / n
    pb = sum(b[i] == "Y" for i in ids) / n
    pe = pa * pb + (1 - pa) * (1 - pb)
    po = agree / n
    k = None if pe == 1 else round((po - pe) / (1 - pe), 3)
    pairs = collections.Counter(f"{a[i]}{b[i]}" for i in ids)
    return {"agree": agree, "n": n, "observed": round(po, 3), "kappa": k, "pairs": dict(sorted(pairs.items()))}


def main():
    key_path, l1_path, l2_path, out_path, n1, n2 = sys.argv[1:7]
    key = json.load(open(key_path))
    l1 = json.load(open(l1_path))
    l2 = json.load(open(l2_path))
    if set(l1) != set(key) or set(l2) != set(key):
        sys.exit("label files and key name different items")
    out = {"labeller1": n1, "labeller2": n2, "agreement": {}, "designClusters": {}}
    for corpus in sorted({v["corpus"] for v in key.values()}):
        ids = sorted(i for i, v in key.items() if v["corpus"] == corpus)
        out["agreement"][f"{corpus}/all"] = kappa(ids, l1, l2)
        for stratum in sorted({s for i in ids for s in key[i]["strata"]}):
            s_ids = [i for i in ids if stratum in key[i]["strata"]]
            out["agreement"][f"{corpus}/{stratum}"] = kappa(s_ids, l1, l2)
        design = [i for i in ids if "design" in key[i]["strata"]]
        clusters = collections.defaultdict(list)
        for i in design:
            clusters[key[i]["precedent"]].append(i)
        row = {"designItems": len(design), "distinctPrecedents": len(clusters),
               "clusterSizes": sorted((len(v) for v in clusters.values()), reverse=True)}
        for name, lab in (("labeller1", l1), ("labeller2", l2)):
            row[name] = {
                "itemShare": round(sum(lab[i] == "Y" for i in design) / len(design), 3),
                "precedentWeightedShare": round(
                    sum(sum(lab[i] == "Y" for i in v) / len(v) for v in clusters.values()) / len(clusters), 3),
                "constantWithinEveryPrecedent": all(len({lab[i] for i in v}) == 1 for v in clusters.values()),
            }
        out["designClusters"][corpus] = row
    with open(out_path, "w") as f:
        json.dump(out, f, indent=1)
        f.write("\n")


if __name__ == "__main__":
    main()
