#!/usr/bin/env python3
"""Deterministically partition Core packages and runtime sub-shards across CI shards.

Reads newline-separated Go package import paths on stdin and writes to stdout:
  Line 1: runtime_slice <r> <R>
          R > 0 means this shard runs runtime slice r of R (0 <= r < R).
          R == 0 means this shard does not run github.com/edynasty/LumenCortex/runtime.
  Lines 2+: sorted Go package import paths assigned to shard <index>/<total>.

With --summary <total>, prints every shard's assignment and verifies that the
shards form an exact disjoint union over all non-runtime packages and runtime slices.
"""

import math
import sys

RUNTIME_PKG = "github.com/edynasty/LumenCortex/runtime"
# Measured CPU-second weights from clean full-suite profiling (darwin/arm64, after
# migration-template, catalog-bootstrap, and fixture optimizations). Any package not
# listed here (including brand-new packages) receives DEFAULT_WEIGHT and is always
# assigned to exactly one shard.
RUNTIME_WEIGHT = 1365
HEAVY_WEIGHTS = {
    "github.com/edynasty/LumenCortex/internal/daemon": 320,
    "github.com/edynasty/LumenCortex/internal/migrate": 267,
    "github.com/edynasty/LumenCortex/cmd/lcx": 215,
    "github.com/edynasty/LumenCortex/evalruntime": 173,
    "github.com/edynasty/LumenCortex/host": 156,
    "github.com/edynasty/LumenCortex/internal/toolset": 147,
    "github.com/edynasty/LumenCortex/internal/session": 142,
    "github.com/edynasty/LumenCortex/internal/repository": 98,
    "github.com/edynasty/LumenCortex/internal/mcp": 89,
    "github.com/edynasty/LumenCortex/internal/evaluator": 65,
    "github.com/edynasty/LumenCortex/internal/jobs": 63,
    "github.com/edynasty/LumenCortex/internal/acp": 62,
    "github.com/edynasty/LumenCortex/internal/agent": 43,
}
# Approximate 4-core CPU-equivalent cost of linking one CGO-enabled test binary.
LINK_PENALTY = 20
DEFAULT_WEIGHT = 2


def partition(raw_pkgs, total, no_runtime=False):
    pkgs = sorted({p.strip() for p in raw_pkgs if p.strip()})
    if no_runtime:
        pkgs = [p for p in pkgs if p != RUNTIME_PKG]

    bins_w = [0.0] * total
    bins_pkgs = [[] for _ in range(total)]
    runtime_slot = [(-1, 0)] * total

    if not pkgs:
        return bins_pkgs, runtime_slot, bins_w

    has_runtime = RUNTIME_PKG in pkgs
    others = [p for p in pkgs if p != RUNTIME_PKG]

    if total == 1:
        bins_pkgs[0] = list(pkgs)
        if has_runtime:
            runtime_slot[0] = (0, 1)
            bins_w[0] += RUNTIME_WEIGHT + LINK_PENALTY
        for p in others:
            bins_w[0] += (HEAVY_WEIGHTS[p] + LINK_PENALTY) if p in HEAVY_WEIGHTS else DEFAULT_WEIGHT
        return bins_pkgs, runtime_slot, bins_w

    if not has_runtime:
        rt_shards = 0
    elif not others:
        rt_shards = total
    else:
        others_w = sum(
            (HEAVY_WEIGHTS[p] + LINK_PENALTY) if p in HEAVY_WEIGHTS else DEFAULT_WEIGHT
            for p in others
        )
        total_w = RUNTIME_WEIGHT + LINK_PENALTY + others_w
        # Smallest number of runtime binaries so runtime/R never exceeds the per-shard mean.
        rt_shards = max(1, min(total, math.ceil(total * RUNTIME_WEIGHT / total_w)))

    for r in range(rt_shards):
        runtime_slot[r] = (r, rt_shards)
        bins_w[r] += (RUNTIME_WEIGHT / rt_shards) + LINK_PENALTY
        bins_pkgs[r].append(RUNTIME_PKG)

    heavy_others = sorted(
        (p for p in others if p in HEAVY_WEIGHTS),
        key=lambda p: (-HEAVY_WEIGHTS[p], p),
    )
    ordinary_others = [p for p in others if p not in HEAVY_WEIGHTS]

    for p in heavy_others:
        s = min(range(total), key=lambda i: (bins_w[i], i))
        bins_w[s] += HEAVY_WEIGHTS[p] + LINK_PENALTY
        bins_pkgs[s].append(p)

    for p in ordinary_others:
        s = min(range(total), key=lambda i: (bins_w[i], i))
        bins_w[s] += DEFAULT_WEIGHT
        bins_pkgs[s].append(p)

    for i in range(total):
        bins_pkgs[i].sort()

    # Mechanical self-check: disjoint union over non-runtime packages and runtime slices.
    seen_others = []
    seen_rt = []
    for i in range(total):
        r, R = runtime_slot[i]
        if R > 0:
            seen_rt.append((r, R))
        for p in bins_pkgs[i]:
            if p != RUNTIME_PKG:
                seen_others.append(p)
    assert len(seen_others) == len(others) and set(seen_others) == set(others), (
        f"non-runtime partition mismatch: got {len(seen_others)}, want {len(others)}"
    )
    if has_runtime:
        assert seen_rt == [(r, rt_shards) for r in range(rt_shards)], f"runtime slice mismatch: {seen_rt}"
    else:
        assert not seen_rt, f"unexpected runtime slices: {seen_rt}"

    return bins_pkgs, runtime_slot, bins_w


def main(argv):
    no_runtime = False
    summary = False
    args = []
    for a in argv:
        if a == "--no-runtime":
            no_runtime = True
        elif a == "--summary":
            summary = True
        else:
            args.append(a)

    raw_pkgs = sys.stdin.read().splitlines()

    if summary:
        if len(args) != 1:
            sys.stderr.write("usage: test-shard.py [--no-runtime] --summary <total>\n")
            return 2
        total = int(args[0])
        if total < 1:
            sys.stderr.write("total must be >= 1\n")
            return 2
        bins_pkgs, runtime_slot, bins_w = partition(raw_pkgs, total, no_runtime=no_runtime)
        for i in range(total):
            r, R = runtime_slot[i]
            rt_tag = f"runtime[{r + 1}/{R}]" if R > 0 else "no-runtime"
            heavy = [p.removeprefix("github.com/edynasty/LumenCortex/") for p in bins_pkgs[i] if p in HEAVY_WEIGHTS]
            ord_n = sum(1 for p in bins_pkgs[i] if p != RUNTIME_PKG and p not in HEAVY_WEIGHTS)
            print(f"shard {i + 1}/{total}: weight={bins_w[i]:6.1f} {rt_tag:<12} heavy={len(heavy)} ord={ord_n:2d} pkgs={heavy}")
        return 0

    if len(args) != 2:
        sys.stderr.write("usage: test-shard.py [--no-runtime] <index> <total>\n")
        return 2
    index, total = int(args[0]), int(args[1])
    if total < 1 or index < 1 or index > total:
        sys.stderr.write(f"invalid shard {index}/{total}\n")
        return 2

    bins_pkgs, runtime_slot, _ = partition(raw_pkgs, total, no_runtime=no_runtime)
    r, R = runtime_slot[index - 1]
    print(f"runtime_slice {r} {R}")
    for p in bins_pkgs[index - 1]:
        print(p)
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
