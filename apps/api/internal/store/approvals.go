package store

import "context"

// PendingApproval is a gated tool call in a live session that is waiting for a human
// approve/reject decision (the source for the TopBar notification inbox).
type PendingApproval struct {
	SessionID   string `json:"session_id"`
	AgentName   string `json:"agent_name"`
	AgentColor  string `json:"agent_color"`
	AgentIcon   string `json:"agent_icon"`
	Tool        string `json:"tool"`
	ArgsPreview string `json:"args_preview"`
	RequestID   int    `json:"request_id"`
	TS          string `json:"ts"`
}

// PendingApprovals lists gated tool requests awaiting a decision across the workspace's
// non-terminal sessions. Mirrors the client's isAwaitingApproval: a gated ToolRequested
// (not ask_user, not invalid) with no matching ToolExecuted or resolving HumanIntervention
// for the same request_id.
func (s *Store) PendingApprovals(ctx context.Context, scope string) ([]PendingApproval, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, coalesce(a.name,''), coalesce(a.color,''), coalesce(a.icon,''),
		       e.payload->>'tool',
		       left(coalesce(e.payload->'args'->>'path', e.payload->'args'->>'url',
		                     e.payload->'args'->>'to', e.payload->>'args', ''), 120),
		       coalesce((e.payload->>'request_id')::int, 0),
		       to_char(e.ts, 'YYYY-MM-DD HH24:MI:SS')
		  FROM events e
		  JOIN sessions s ON s.id = e.session_id
		  LEFT JOIN agents a ON a.id = s.agent_id
		 WHERE s.workspace_id = $1
		   AND s.status NOT IN ('completed','failed','cancelled','suspended')
		   AND e.type = 'ToolRequested'
		   AND e.payload->>'gated' = 'true'
		   AND coalesce(e.payload->>'ask_user','') <> 'true'
		   AND coalesce(e.payload->>'invalid','') <> 'true'
		   AND NOT EXISTS (
		         SELECT 1 FROM events r
		          WHERE r.session_id = e.session_id
		            AND r.type IN ('ToolExecuted','HumanIntervention')
		            AND r.payload->>'request_id' = e.payload->>'request_id')
		 ORDER BY e.ts DESC`, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PendingApproval{}
	for rows.Next() {
		var p PendingApproval
		if err := rows.Scan(&p.SessionID, &p.AgentName, &p.AgentColor, &p.AgentIcon,
			&p.Tool, &p.ArgsPreview, &p.RequestID, &p.TS); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
