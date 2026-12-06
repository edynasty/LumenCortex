import sqlite3

def find_by_prefix(conn: sqlite3.Connection, prefix: str) -> list[str]:
    rows = conn.execute('SELECT name FROM docs WHERE name LIKE ? ORDER BY name', (prefix + '%',)).fetchall()
    return [r[0] for r in rows]
