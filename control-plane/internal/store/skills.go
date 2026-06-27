package store

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
)

// Skill is a packaged capability: a prompt fragment + optional script/resource
// files materialized into the workspace. Bound to agents like MCP/knowledge.
type Skill struct {
	ID       string            `json:"id"`
	OrgID    string            `json:"org_id"`
	Name     string            `json:"name"`
	Prompt   string            `json:"prompt"`
	Scripts  map[string]string `json:"scripts"` // path -> content
	IsSystem bool              `json:"is_system"`
}

// SkillRef is the resolved skill the worker loads (no ids/org).
type SkillRef struct {
	Name    string            `json:"name"`
	Prompt  string            `json:"prompt"`
	Scripts map[string]string `json:"scripts"`
}

func (s *Store) CreateSkill(ctx context.Context, orgID, name, prompt string, scripts map[string]string, isSystem bool) (string, error) {
	if scripts == nil {
		scripts = map[string]string{}
	}
	sc, _ := json.Marshal(scripts)
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx,
		`INSERT INTO skills (id, org_id, name, prompt, scripts, is_system) VALUES ($1,$2,$3,$4,$5,$6)`,
		id, orgID, name, prompt, sc, isSystem)
	return id, err
}

func (s *Store) ListSkills(ctx context.Context, orgID string) ([]Skill, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, org_id, name, prompt, scripts, is_system FROM skills WHERE org_id=$1 ORDER BY is_system DESC, name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Skill{}
	for rows.Next() {
		var sk Skill
		var raw []byte
		if err := rows.Scan(&sk.ID, &sk.OrgID, &sk.Name, &sk.Prompt, &raw, &sk.IsSystem); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &sk.Scripts)
		out = append(out, sk)
	}
	return out, rows.Err()
}

func (s *Store) DeleteSkill(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM skills WHERE id=$1`, id)
	return err
}

func (s *Store) SetAgentSkills(ctx context.Context, agentID string, skillIDs []string) error {
	return s.replaceBindings(ctx, agentID, "agent_skills", "skill_id", skillIDs, true)
}

// agentSkills resolves the skills bound to an agent (called from GetAgent).
func (s *Store) agentSkills(ctx context.Context, agentID string) ([]SkillRef, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT sk.name, sk.prompt, sk.scripts FROM agent_skills a
		   JOIN skills sk ON sk.id = a.skill_id WHERE a.agent_id=$1 ORDER BY sk.name`, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SkillRef{}
	for rows.Next() {
		var r SkillRef
		var raw []byte
		if err := rows.Scan(&r.Name, &r.Prompt, &raw); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &r.Scripts)
		out = append(out, r)
	}
	return out, rows.Err()
}
