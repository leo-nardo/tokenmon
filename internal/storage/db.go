// Package storage gerencia o banco SQLite local do tokenmon.
package storage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS sessions (
	id          TEXT PRIMARY KEY,
	started_at  TEXT NOT NULL,
	ended_at    TEXT,
	command     TEXT NOT NULL,
	total_cost  REAL DEFAULT 0,
	total_steps INTEGER DEFAULT 0
);

CREATE TABLE IF NOT EXISTS steps (
	id                           TEXT PRIMARY KEY,
	session_id                   TEXT NOT NULL REFERENCES sessions(id),
	step_number                  INTEGER NOT NULL,
	started_at                   TEXT NOT NULL,
	duration_ms                  INTEGER,
	model                        TEXT NOT NULL,

	user_prompt                  TEXT,
	tool_calls                   TEXT,
	assistant_response           TEXT,

	input_tokens                 INTEGER DEFAULT 0,
	cache_read_input_tokens      INTEGER DEFAULT 0,
	cache_creation_input_tokens  INTEGER DEFAULT 0,
	output_tokens                INTEGER DEFAULT 0,
	context_size_tokens          INTEGER DEFAULT 0,

	cost_usd                     REAL,
	stop_reason                  TEXT
);

CREATE INDEX IF NOT EXISTS idx_steps_session ON steps(session_id);
CREATE INDEX IF NOT EXISTS idx_steps_started ON steps(started_at);
CREATE INDEX IF NOT EXISTS idx_sessions_started ON sessions(started_at);
`

// DB é o banco de dados do tokenmon.
type DB struct {
	sql *sql.DB
}

// Open abre ou cria o banco de dados em ~/.tokenmon/tokenmon.db.
func Open() (*DB, error) {
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, ".tokenmon")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("criar dir: %w", err)
	}

	path := filepath.Join(dir, "tokenmon.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("abrir db: %w", err)
	}

	db.SetMaxOpenConns(1) // SQLite é single-writer

	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("criar schema: %w", err)
	}

	return &DB{sql: db}, nil
}

// Close fecha o banco.
func (d *DB) Close() error {
	return d.sql.Close()
}

// SQL expõe o *sql.DB para as sub-queries dos outros pacotes.
func (d *DB) SQL() *sql.DB {
	return d.sql
}
