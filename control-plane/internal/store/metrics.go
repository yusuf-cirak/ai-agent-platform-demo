package store

import "context"

// SessionRow is a session summary enriched with token usage — a read-model over
// sessions + events. Cost is computed by the caller (api) from tokens + model.
type SessionRow struct {
	ID               string `json:"id"`
	AgentName        string `json:"agent_name"`
	Task             string `json:"task"`
	Status           string `json:"status"`
	CreatedAt        string `json:"created_at"`
	Model            string `json:"model"`
	PromptTokens     int    `json:"prompt_tokens"`
	CompletionTokens int    `json:"completion_tokens"`
	ToolCalls        int    `json:"tool_calls"`
	TraceID          string `json:"trace_id"`
	AgentColor       string `json:"agent_color"`
	AgentIcon        string `json:"agent_icon"`
	AgentGroup       string `json:"agent_group"`
	AgentGroupColor  string `json:"agent_group_color"`
}

// ListSessionsEnriched returns recent sessions with token/tool aggregates in one
// query. Everything derives from the event store — no separate metrics table.
func (s *Store) ListSessionsEnriched(ctx context.Context, orgID string, limit int) ([]SessionRow, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, coalesce(a.name, ''), s.task, s.status,
		       to_char(s.created_at, 'YYYY-MM-DD HH24:MI'),
		       coalesce((SELECT payload->>'model' FROM events WHERE session_id = s.id AND type = 'PlanCreated' LIMIT 1), ''),
		       coalesce(sum((e.payload->'usage'->>'prompt_tokens')::int) FILTER (WHERE e.type = 'StepCompleted'), 0),
		       coalesce(sum((e.payload->'usage'->>'completion_tokens')::int) FILTER (WHERE e.type = 'StepCompleted'), 0),
		       count(*) FILTER (WHERE e.type = 'ToolExecuted'),
		       coalesce(s.trace_id, ''),
		       coalesce(a.color, ''), coalesce(a.icon, ''), coalesce(g.name, ''), coalesce(g.color, '')
		  FROM sessions s
		  LEFT JOIN agents a ON a.id = s.agent_id
		  LEFT JOIN agent_groups g ON g.id = a.group_id
		  LEFT JOIN events e ON e.session_id = s.id
		 WHERE s.org_id = $1
		 GROUP BY s.id, a.name, a.color, a.icon, g.name, g.color
		 ORDER BY s.created_at DESC
		 LIMIT $2`, orgID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SessionRow{}
	for rows.Next() {
		var r SessionRow
		if err := rows.Scan(&r.ID, &r.AgentName, &r.Task, &r.Status, &r.CreatedAt,
			&r.Model, &r.PromptTokens, &r.CompletionTokens, &r.ToolCalls, &r.TraceID,
			&r.AgentColor, &r.AgentIcon, &r.AgentGroup, &r.AgentGroupColor); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
