package storage

import (
	"database/sql"
	"fmt"
	"time"
)

// Session representa uma invocação do tokenmon.
type Session struct {
	ID         string
	StartedAt  time.Time
	EndedAt    *time.Time
	Command    string
	TotalCost  float64
	TotalSteps int
}

// CreateSession insere uma nova sessão no banco.
func (d *DB) CreateSession(id, command string) error {
	_, err := d.sql.Exec(
		`INSERT INTO sessions (id, started_at, command) VALUES (?, ?, ?)`,
		id, time.Now().UTC().Format(time.RFC3339Nano), command,
	)
	return err
}

// EndSession marca a sessão como encerrada e atualiza totais.
func (d *DB) EndSession(id string) error {
	_, err := d.sql.Exec(`
		UPDATE sessions SET
			ended_at   = ?,
			total_cost = (SELECT COALESCE(SUM(cost_usd), 0) FROM steps WHERE session_id = ?),
			total_steps = (SELECT COUNT(*) FROM steps WHERE session_id = ?)
		WHERE id = ?`,
		time.Now().UTC().Format(time.RFC3339Nano),
		id, id, id,
	)
	return err
}

// ListSessions retorna as últimas N sessões, mais recentes primeiro.
func (d *DB) ListSessions(limit int) ([]Session, error) {
	rows, err := d.sql.Query(`
		SELECT id, started_at, ended_at, command, total_cost, total_steps
		FROM sessions
		ORDER BY started_at DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSessions(rows)
}

// GetSession retorna uma sessão pelo ID (ou prefixo).
func (d *DB) GetSession(idPrefix string) (*Session, error) {
	row := d.sql.QueryRow(`
		SELECT id, started_at, ended_at, command, total_cost, total_steps
		FROM sessions
		WHERE id LIKE ?
		ORDER BY started_at DESC
		LIMIT 1`, idPrefix+"%")

	var s Session
	var startedStr string
	var endedStr sql.NullString

	err := row.Scan(&s.ID, &startedStr, &endedStr, &s.Command, &s.TotalCost, &s.TotalSteps)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("sessão %q não encontrada", idPrefix)
	}
	if err != nil {
		return nil, err
	}

	s.StartedAt, _ = time.Parse(time.RFC3339Nano, startedStr)
	if endedStr.Valid {
		t, _ := time.Parse(time.RFC3339Nano, endedStr.String)
		s.EndedAt = &t
	}
	return &s, nil
}

func scanSessions(rows *sql.Rows) ([]Session, error) {
	var sessions []Session
	for rows.Next() {
		var s Session
		var startedStr string
		var endedStr sql.NullString

		if err := rows.Scan(&s.ID, &startedStr, &endedStr, &s.Command, &s.TotalCost, &s.TotalSteps); err != nil {
			return nil, err
		}
		s.StartedAt, _ = time.Parse(time.RFC3339Nano, startedStr)
		if endedStr.Valid {
			t, _ := time.Parse(time.RFC3339Nano, endedStr.String)
			s.EndedAt = &t
		}
		sessions = append(sessions, s)
	}
	return sessions, rows.Err()
}
