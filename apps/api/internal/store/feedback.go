package store

import "context"

// AddFeedback records a 👍/👎 (+1/-1) + optional comment on a session's answer.
func (s *Store) AddFeedback(ctx context.Context, sessionID string, rating int, comment string) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO feedback (session_id, workspace_id, rating, comment)
		 SELECT $1, s.workspace_id, $2, $3 FROM sessions s WHERE s.id = $1`,
		sessionID, rating, comment)
	return err
}

type AgentFeedback struct {
	Agent string `json:"agent"`
	Up    int    `json:"up"`
	Down  int    `json:"down"`
}

// FeedbackByAgent totals up/down votes per agent (for the dashboard).
func (s *Store) FeedbackByAgent(ctx context.Context, orgID string) ([]AgentFeedback, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT coalesce(a.name,'(agentless)'),
		        count(*) FILTER (WHERE f.rating > 0), count(*) FILTER (WHERE f.rating < 0)
		   FROM feedback f
		   JOIN sessions s ON s.id = f.session_id
		   LEFT JOIN agents a ON a.id = s.agent_id
		  WHERE f.workspace_id = $1 GROUP BY a.name ORDER BY a.name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentFeedback{}
	for rows.Next() {
		var f AgentFeedback
		if err := rows.Scan(&f.Agent, &f.Up, &f.Down); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
