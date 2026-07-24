package store

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
)

// Skill is a packaged capability: a prompt fragment (+ optional starter files) bound to agents.
// Files are stored in the DB and served to the FE; worker materialization is a follow-up.
type Skill struct {
	ID       string            `json:"id"`
	OrgID    string            `json:"org_id"`
	Name     string            `json:"name"`
	Prompt   string            `json:"prompt"`
	Files    map[string]string `json:"files"`  // path -> content
	Slug     string            `json:"slug"`   // catalog/import provenance ("" for custom)
	Origin   string            `json:"origin"` // custom | catalog | import
	IsSystem bool              `json:"is_system"`
}

// SkillRef is the resolved skill the worker loads (no ids/org).
type SkillRef struct {
	Name   string            `json:"name"`
	Prompt string            `json:"prompt"`
	Files  map[string]string `json:"files"` // path -> content, materialized into the workspace
}

// CreateSkill is the legacy custom-skill insert (no files). Kept for existing callers.
func (s *Store) CreateSkill(ctx context.Context, orgID, name, prompt string, isSystem bool) (string, error) {
	return s.CreateSkillFull(ctx, orgID, name, prompt, nil, "", "custom")
}

// CreateSkillFull is the general insert: prompt + optional files + provenance (slug, origin).
// scope is the caller's workspace id (org_id is backfilled from it).
func (s *Store) CreateSkillFull(ctx context.Context, scope, name, prompt string, files map[string]string, slug, origin string) (string, error) {
	if files == nil {
		files = map[string]string{}
	}
	if origin == "" {
		origin = "custom"
	}
	filesJSON, _ := json.Marshal(files)
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx,
		`INSERT INTO skills (id, org_id, workspace_id, name, prompt, files, slug, origin, is_system)
		 VALUES ($1,(SELECT org_id FROM workspaces WHERE id=$2),$2,$3,$4,$5,$6,$7,false)`,
		id, scope, name, prompt, filesJSON, slug, origin)
	return id, err
}

func (s *Store) ListSkills(ctx context.Context, orgID string) ([]Skill, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, org_id, name, prompt, files, COALESCE(slug,''), origin, is_system
		   FROM skills WHERE workspace_id=$1 ORDER BY is_system DESC, name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Skill{}
	for rows.Next() {
		var sk Skill
		var filesRaw []byte
		if err := rows.Scan(&sk.ID, &sk.OrgID, &sk.Name, &sk.Prompt, &filesRaw, &sk.Slug, &sk.Origin, &sk.IsSystem); err != nil {
			return nil, err
		}
		sk.Files = map[string]string{}
		_ = json.Unmarshal(filesRaw, &sk.Files)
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
		`SELECT sk.name, sk.prompt, sk.files FROM agent_skills a
		   JOIN skills sk ON sk.id = a.skill_id WHERE a.agent_id=$1 ORDER BY sk.name`, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SkillRef{}
	for rows.Next() {
		var r SkillRef
		var filesRaw []byte
		if err := rows.Scan(&r.Name, &r.Prompt, &filesRaw); err != nil {
			return nil, err
		}
		r.Files = map[string]string{}
		_ = json.Unmarshal(filesRaw, &r.Files)
		out = append(out, r)
	}
	return out, rows.Err()
}
