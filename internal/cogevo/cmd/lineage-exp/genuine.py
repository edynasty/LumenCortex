#!/usr/bin/env python3
"""EXP-003 T6: labelled precision on all pairs and on the pairs that sit on no copied call.

Reads committed files only: an EXP-003 pair key and its labels, and a lineage-exp census.json run
with that key under -keys <name>=<pair-key.json>. A pair is "copied" when lineage-exp lists it in
copiedIds for its stratum (one of its two calls repeats an earlier session's call, corpus.Lineage).

usage: genuine.py <pair-key.json> <labels.json> <census.json> <key name> <out.json>
"""
import json
import math
import sys


def wilson(y, n, z=1.959964):
    if n == 0:
        return None
    p = y / n
    d = 1 + z * z / n
    c = (p + z * z / (2 * n)) / d
    h = z * math.sqrt(p * (1 - p) / n + z * z / (4 * n * n)) / d
    return [round(c - h, 3), round(c + h, 3)]


def main():
    key_path, labels_path, census_path, name, out_path = sys.argv[1:6]
    key = json.load(open(key_path))
    labels = json.load(open(labels_path))
    census = json.load(open(census_path))["keys"][name]
    out = {}
    strata = sorted({s for v in key.values() for s in v["strata"]})
    for stratum in strata + ["all"]:
        copied = set(census.get(stratum, {}).get("copiedIds") or [])
        for corpus in ("omp", "tb2", "both"):
            ids = [i for i, v in key.items()
                   if (stratum == "all" or stratum in v["strata"]) and corpus in ("both", v["corpus"])]
            if not ids:
                continue
            gen = [i for i in ids if i not in copied]
            cop = [i for i in ids if i in copied]
            y_all = sum(labels[i] == "Y" for i in ids)
            y_gen = sum(labels[i] == "Y" for i in gen)
            out[f"{corpus}/{stratum}"] = {
                "all": [y_all, len(ids)], "allCI": wilson(y_all, len(ids)),
                "genuine": [y_gen, len(gen)], "genuineCI": wilson(y_gen, len(gen)),
                "copied": [sum(labels[i] == "Y" for i in cop), len(cop)],
            }
    with open(out_path, "w") as f:
        json.dump(out, f, indent=1)
        f.write("\n")


if __name__ == "__main__":
    main()
