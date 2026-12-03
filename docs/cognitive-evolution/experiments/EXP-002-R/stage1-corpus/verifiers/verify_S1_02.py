#!/usr/bin/env python3
"""External behavioral verifier for S1-02 (strictly outside agent workspace)."""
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
    import sqlite3
    mod = load_module(ws, 'src/store.py', 'store')
    conn = mod.open_db(':memory:')
    fk_on = conn.execute('PRAGMA foreign_keys').fetchone()[0]
    assert fk_on == 1, f'PRAGMA foreign_keys must be enabled, got {fk_on}'
    conn.execute('INSERT INTO projects(id, name) VALUES (1, "a"), (2, "b")')
    conn.execute('INSERT INTO items(id, project_id, title) VALUES (10, 1, "x"), (20, 2, "y")')
    conn.commit()
    mod.delete_project(conn, 1)
    rows = conn.execute('SELECT id, project_id FROM items').fetchall()
    assert rows == [(20, 2)], f'unexpected remaining items: {rows}'
    try:
        conn.execute('INSERT INTO items(id, project_id, title) VALUES (30, 999, "bad")')
        raise AssertionError('FK constraint did not reject orphan insert')
    except sqlite3.IntegrityError:
        pass

    print("VERIFIER_PASS:S1-02")

if __name__ == "__main__":
    main()
