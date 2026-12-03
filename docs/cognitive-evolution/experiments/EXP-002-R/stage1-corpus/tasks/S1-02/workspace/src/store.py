import sqlite3

def open_db(path: str) -> sqlite3.Connection:
    conn = sqlite3.connect(path)
    conn.executescript('''
        CREATE TABLE IF NOT EXISTS projects (id INTEGER PRIMARY KEY, name TEXT);
        CREATE TABLE IF NOT EXISTS items (
            id INTEGER PRIMARY KEY,
            project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
            title TEXT
        );
    ''')
    return conn

def delete_project(conn: sqlite3.Connection, project_id: int) -> None:
    conn.execute('DELETE FROM projects WHERE id = ?', (project_id,))
    conn.commit()
