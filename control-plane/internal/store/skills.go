package store

import (
	"context"

	"github.com/google/uuid"
)

// Skill is a packaged capability: a prompt fragment bound to agents like MCP/knowledge.
// (Scripts + env were removed — capability now comes from MCP tools + the sandbox terminal.)
type Skill struct {
	ID       string `json:"id"`
	OrgID    string `json:"org_id"`
	Name     string `json:"name"`
	Prompt   string `json:"prompt"`
	IsSystem bool   `json:"is_system"`
}

// SkillRef is the resolved skill the worker loads (no ids/org).
type SkillRef struct {
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
}

func (s *Store) CreateSkill(ctx context.Context, orgID, name, prompt string, isSystem bool) (string, error) {
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx,
		`INSERT INTO skills (id, org_id, workspace_id, name, prompt, is_system) VALUES ($1,(SELECT org_id FROM workspaces WHERE id=$2),$2,$3,$4,$5)`,
		id, orgID, name, prompt, isSystem)
	return id, err
}

func (s *Store) ListSkills(ctx context.Context, orgID string) ([]Skill, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, org_id, name, prompt, is_system FROM skills WHERE workspace_id=$1 ORDER BY is_system DESC, name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Skill{}
	for rows.Next() {
		var sk Skill
		if err := rows.Scan(&sk.ID, &sk.OrgID, &sk.Name, &sk.Prompt, &sk.IsSystem); err != nil {
			return nil, err
		}
		out = append(out, sk)
	}
	return out, rows.Err()
}

// DeleteSkill removes a skill by id, scoped to the caller's workspace. Returns
// (false, nil) if the id doesn't exist or belongs to another workspace.
func (s *Store) DeleteSkill(ctx context.Context, id, workspaceID string) (bool, error) {
	ct, err := s.pool.Exec(ctx, `DELETE FROM skills WHERE id=$1 AND workspace_id=$2`, id, workspaceID)
	return ct.RowsAffected() > 0, err
}

func (s *Store) SetAgentSkills(ctx context.Context, agentID string, skillIDs []string) error {
	return s.replaceBindings(ctx, agentID, "agent_skills", "skill_id", skillIDs, true)
}

// agentSkills resolves the skills bound to an agent (called from GetAgent).
func (s *Store) agentSkills(ctx context.Context, agentID string) ([]SkillRef, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT sk.name, sk.prompt FROM agent_skills a
		   JOIN skills sk ON sk.id = a.skill_id WHERE a.agent_id=$1 ORDER BY sk.name`, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SkillRef{}
	for rows.Next() {
		var r SkillRef
		if err := rows.Scan(&r.Name, &r.Prompt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
