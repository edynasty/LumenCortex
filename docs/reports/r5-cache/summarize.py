"""Render metrics from the frozen redacted capture; never read a raw trace."""
import json
import sys
from collections import Counter
from decimal import Decimal
from pathlib import Path


def metrics(rows):
    total = lambda key: sum(row[key] or 0 for row in rows)
    actual, cached, output = total("input"), total("cached"), total("output")
    missing = sum(r["input"] for r in rows if r["cached"] is None)

    def scenario(tokens, read, missing_input=0):
        miss = tokens - read
        return dict(input=tokens, cached=read, uncached=miss, missing_input=missing_input,
                    known_denominator=tokens-missing_input, mean_input=tokens/len(rows),
                    pct=100*read/tokens, reference_usd=str(
                        (Decimal(miss)*15 + Decimal(read)*Decimal(".3") + Decimal(output)*60)/10**8))

    return dict(n=len(rows), output=output, missing=sum(r["cached"] is None for r in rows),
                actual=scenario(actual, cached, missing),
                reference_before=scenario(total("sim_input"), total("sim_prefix")),
                reference_after=scenario(total("sim_after_input"), total("sim_after_prefix")))


def main(path):
    rows = list(map(json.loads, path.read_text().splitlines()))
    stats = dict(all=metrics(rows), trials={}, groups={})
    for key in sorted({x["trial"] for x in rows}):
        stats["trials"][key] = metrics([x for x in rows if x["trial"] == key])
    for key in ("first", "append", "task_state"):
        stats["groups"][key] = metrics([x for x in rows if x["change"] == key])
    previous = {}
    landed, total = 0, 0
    for x in rows:
        n = x["input"] + x["sim_after_input"] - x["sim_input"]
        if x["step"] == 1:
            c = x["cached"]
        else:
            if x["change"] == "append":
                assert x["cached"] == x["previous_input"] // 128 * 128
            c = min(n, previous[x["trial"]] // 128 * 128)
        previous[x["trial"]] = n
        landed += c or 0
        total += n
    stats["empirical_sensitivity"] = dict(input=total, cached=landed, uncached=total-landed,
                                         conservative_pct=100*landed/total)
    stats["transitions"] = dict(Counter(r["change"] for r in rows))
    print(json.dumps(stats, sort_keys=True, indent=2))


if __name__ == "__main__":
    main(Path(sys.argv[1]))
