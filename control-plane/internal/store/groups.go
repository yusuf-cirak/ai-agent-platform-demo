package store

import (
	"context"

	"github.com/google/uuid"
)

// AgentGroup is a named, colored bucket agents can belong to (e.g. "Product Team").
type AgentGroup struct {
	ID    string `json:"id"`
	OrgID string `json:"org_id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

func (s *Store) CreateGroup(ctx context.Context, orgID, name, color string) (string, error) {
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx,
		`INSERT INTO agent_groups (id, org_id, workspace_id, name, color) VALUES ($1,(SELECT org_id FROM workspaces WHERE id=$2),$2,$3,$4)`,
		id, orgID, name, color)
	return id, err
}

func (s *Store) ListGroups(ctx context.Context, orgID string) ([]AgentGroup, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, org_id, name, color FROM agent_groups WHERE workspace_id=$1 ORDER BY name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentGroup{}
	for rows.Next() {
		var g AgentGroup
		if err := rows.Scan(&g.ID, &g.OrgID, &g.Name, &g.Color); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// DeleteGroup removes a group; its agents fall back to ungrouped (group_id -> NULL via FK).
// DeleteGroup removes a workspace's group by id (scoped — a caller can't delete another
// workspace's group or null its agents). Returns false when the group isn't in this workspace.
func (s *Store) DeleteGroup(ctx context.Context, id, workspaceID string) (bool, error) {
	ct, err := s.pool.Exec(ctx, `DELETE FROM agent_groups WHERE id=$1 AND workspace_id=$2`, id, workspaceID)
	if err != nil {
		return false, err
	}
	if ct.RowsAffected() == 0 {
		return false, nil // not found / not owned — don't touch agents
	}
	_, err = s.pool.Exec(ctx, `UPDATE agents SET group_id=NULL WHERE group_id=$1`, id)
	return true, err
}
