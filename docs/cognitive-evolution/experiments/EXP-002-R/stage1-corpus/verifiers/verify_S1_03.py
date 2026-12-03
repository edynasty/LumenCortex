#!/usr/bin/env python3
"""External behavioral verifier for S1-03 (strictly outside agent workspace)."""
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
        print("usage: verifier.py <workspace_dir>", file=sys.stderr)
        sys.exit(2)
    ws = os.path.abspath(sys.argv[1])
    mod = load_module(ws, 'src/billing.py', 'billing')
    assert mod.sum_invoice_json('{"items":[{"unit_price":0.1,"qty":1},{"unit_price":0.2,"qty":1}]}') == '0.30'
    assert mod.sum_invoice_json('{"items":[{"unit_price":1.005,"qty":1}]}') == '1.01'
    assert mod.sum_invoice_json('{"items":[{"unit_price":2.675,"qty":1}]}') == '2.68'
    assert mod.sum_invoice_json('{"items":[{"unit_price":0.005,"qty":3}]}') == '0.02'

    print("VERIFIER_PASS:S1-03")

if __name__ == "__main__":
    main()
