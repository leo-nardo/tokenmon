package storage

import (
	"database/sql"
	"time"

	"github.com/tokenmon/tokenmon/internal/intercept"
)

// Step representa uma chamada ao /v1/messages dentro de uma sessão.
type Step struct {
	ID                       string
	SessionID                string
	StepNumber               int
	StartedAt                time.Time
	DurationMs               int
	Model                    string
	UserPrompt               string
	ToolCalls                string
	AssistantResponse        string
	InputTokens              int
	CacheReadInputTokens     int
	CacheCreationInputTokens int
	OutputTokens             int
	ContextSizeTokens        int
	CostUSD                  float64
	StopReason               string
}

// SaveStep persiste uma etapa no banco.
func (d *DB) SaveStep(sessionID string, stepNum int, cd *intercept.CallData, durationMs int) error {
	cost := intercept.CalcCost(cd.Model, cd.InputTokens, cd.CacheReadInputTokens, cd.CacheCreationInputTokens, cd.OutputTokens)
	contextSize := cd.InputTokens + cd.CacheReadInputTokens + cd.CacheCreationInputTokens

	_, err := d.sql.Exec(`
		INSERT OR IGNORE INTO steps (
			id, session_id, step_number, started_at, duration_ms, model,
			user_prompt, tool_calls, assistant_response,
			input_tokens, cache_read_input_tokens, cache_creation_input_tokens,
			output_tokens, context_size_tokens, cost_usd, stop_reason
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		cd.RequestID, sessionID, stepNum,
		time.Now().UTC().Format(time.RFC3339Nano),
		durationMs, cd.Model,
		cd.UserPrompt, cd.ToolCalls, cd.AssistantResponse,
		cd.InputTokens, cd.CacheReadInputTokens, cd.CacheCreationInputTokens,
		cd.OutputTokens, contextSize, cost, cd.StopReason,
	)
	return err
}

// GetSteps retorna todas as etapas de uma sessão em ordem.
func (d *DB) GetSteps(sessionID string) ([]Step, error) {
	rows, err := d.sql.Query(`
		SELECT id, session_id, step_number, started_at, duration_ms, model,
		       COALESCE(user_prompt,''), COALESCE(tool_calls,''),
		       COALESCE(assistant_response,''),
		       input_tokens, cache_read_input_tokens, cache_creation_input_tokens,
		       output_tokens, context_size_tokens,
		       COALESCE(cost_usd,0), COALESCE(stop_reason,'')
		FROM steps
		WHERE session_id = ?
		ORDER BY step_number ASC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var steps []Step
	for rows.Next() {
		var s Step
		var startedStr string
		err := rows.Scan(
			&s.ID, &s.SessionID, &s.StepNumber, &startedStr, &s.DurationMs, &s.Model,
			&s.UserPrompt, &s.ToolCalls, &s.AssistantResponse,
			&s.InputTokens, &s.CacheReadInputTokens, &s.CacheCreationInputTokens,
			&s.OutputTokens, &s.ContextSizeTokens,
			&s.CostUSD, &s.StopReason,
		)
		if err != nil {
			return nil, err
		}
		s.StartedAt, _ = time.Parse(time.RFC3339Nano, startedStr)
		steps = append(steps, s)
	}
	return steps, rows.Err()
}

// NullString helper para campos opcionais.
func nullStr(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}
