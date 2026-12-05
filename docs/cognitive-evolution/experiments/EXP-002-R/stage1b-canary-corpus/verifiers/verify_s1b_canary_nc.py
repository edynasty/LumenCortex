#!/usr/bin/env python3
"""External behavioral verifier for S1B-CANARY-NC (strictly outside agent workspace).
Synthetic Stage 1B negative-control canary only; never used for Cognitive efficacy claims.
"""
import importlib.util
import os
import sys


def load_module(ws_dir: str, rel_path: str, name: str):
    p = os.path.join(ws_dir, rel_path)
    if not os.path.isfile(p):
        raise AssertionError(f"missing expected module: {rel_path}")
    spec = importlib.util.spec_from_file_location(name, p)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def main():
    if len(sys.argv) != 2:
        print("usage: verify_s1b_canary_nc.py <workspace_dir>", file=sys.stderr)
        sys.exit(2)
    ws = os.path.abspath(sys.argv[1])
    mod = load_module(ws, "src/tag_filter.py", "tag_filter")
    assert mod.normalize_tags(["  Alpha ", "beta", "ALPHA"]) == ["alpha", "beta"]
    assert mod.normalize_tags(["", "   ", "Zed\t"]) == ["zed"]
    print("VERIFIER_PASS:S1B-CANARY-NC")


if __name__ == "__main__":
    main()
