package store

import (
	"context"
	"strings"
)

// SearchHit is one cross-resource global-search result.
type SearchHit struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	Label    string `json:"label"`
	Sublabel string `json:"sublabel"`
}

// Search does a workspace-scoped ILIKE across agents, loops, sessions and KBs.
// $1 is the workspace scope (the isolation grain — matches ListAgents/ListKBs,
// and every one of these tables carries workspace_id, populated on insert).
// Empty/whitespace q short-circuits to no query.
func (s *Store) Search(ctx context.Context, workspaceID, q string) ([]SearchHit, error) {
	if strings.TrimSpace(q) == "" {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		(SELECT 'agent' AS type, id::text AS id, name AS label, coalesce(model,'') AS sublabel
		   FROM agents           WHERE workspace_id=$1 AND kind='user' AND name ILIKE '%'||$2||'%' LIMIT 8)
		UNION ALL
		(SELECT 'loop', id::text, goal, status
		   FROM loops            WHERE workspace_id=$1 AND goal ILIKE '%'||$2||'%' LIMIT 8)
		UNION ALL
		(SELECT 'session', id::text, coalesce(task,''), coalesce(status,'')
		   FROM sessions         WHERE workspace_id=$1 AND task ILIKE '%'||$2||'%' LIMIT 8)
		UNION ALL
		(SELECT 'kb', id::text, name, ''
		   FROM knowledge_bases  WHERE workspace_id=$1 AND name ILIKE '%'||$2||'%' LIMIT 8)`,
		workspaceID, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hits := []SearchHit{}
	for rows.Next() {
		var h SearchHit
		if err := rows.Scan(&h.Type, &h.ID, &h.Label, &h.Sublabel); err != nil {
			return nil, err
		}
		hits = append(hits, h)
	}
	return hits, rows.Err()
}
