package store

import (
	"context"

	"github.com/google/uuid"
)

type KB struct {
	ID        string `json:"id"`
	OrgID     string `json:"org_id"`
	Name      string `json:"name"`
	Chunks    int    `json:"chunks"`
	ManagedBy string `json:"managed_by"` // "user" | "ai"
}

// KHit is a retrieved knowledge chunk (lower distance = more similar).
type KHit struct {
	KBID     string  `json:"kb_id"`
	DocID    string  `json:"doc_id"`
	Path     string  `json:"path"`
	Heading  string  `json:"heading"`
	Content  string  `json:"content"`
	Distance float64 `json:"distance"`
}

func (s *Store) CreateKB(ctx context.Context, orgID, name string) (string, error) {
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx, `INSERT INTO knowledge_bases (id, org_id, workspace_id, name) VALUES ($1,(SELECT org_id FROM workspaces WHERE id=$2),$2,$3)`, id, orgID, name)
	return id, err
}

// CreateManagedKB creates an AI-owned knowledge base (managed_by='ai'). Same as CreateKB
// but the KB is flagged so the UI badges it and manual edits are guarded.
func (s *Store) CreateManagedKB(ctx context.Context, scope, name string) (string, error) {
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx,
		`INSERT INTO knowledge_bases (id, org_id, workspace_id, name, managed_by)
		 VALUES ($1,(SELECT org_id FROM workspaces WHERE id=$2),$2,$3,'ai')`, id, scope, name)
	return id, err
}

// BindAgentKB additively binds a knowledge base to an agent (does NOT replace existing
// bindings, unlike SetAgentKnowledge). Idempotent.
func (s *Store) BindAgentKB(ctx context.Context, agentID, kbID string) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO agent_knowledge (agent_id, kb_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`,
		agentID, kbID)
	return err
}

// GetOrCreateAgentKB returns the id of the agent's own AI-managed knowledge base, creating
// and binding one (scoped to the given workspace) if none exists yet. This is the write
// target for the agent's kb_write tool — a per-agent notes KB it owns across sessions.
func (s *Store) GetOrCreateAgentKB(ctx context.Context, agentID, scope, name string) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx,
		`SELECT kb.id FROM knowledge_bases kb
		   JOIN agent_knowledge ak ON ak.kb_id = kb.id
		  WHERE ak.agent_id=$1 AND kb.managed_by='ai' AND kb.workspace_id=$2
		  ORDER BY kb.created_at LIMIT 1`, agentID, scope).Scan(&id)
	if err == nil {
		return id, nil
	}
	// no managed KB bound yet -> create + bind one
	id, err = s.CreateManagedKB(ctx, scope, name)
	if err != nil {
		return "", err
	}
	return id, s.BindAgentKB(ctx, agentID, id)
}

func (s *Store) ListKBs(ctx context.Context, orgID string) ([]KB, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT kb.id, kb.org_id, kb.name, kb.managed_by, count(c.id)
		   FROM knowledge_bases kb LEFT JOIN knowledge_chunks c ON c.kb_id = kb.id
		  WHERE kb.workspace_id=$1 GROUP BY kb.id ORDER BY kb.created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []KB{}
	for rows.Next() {
		var k KB
		if err := rows.Scan(&k.ID, &k.OrgID, &k.Name, &k.ManagedBy, &k.Chunks); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// KBWorkspace returns the workspace a knowledge base belongs to (for by-id ownership checks).
func (s *Store) KBWorkspace(ctx context.Context, id string) (string, error) {
	var ws string
	err := s.pool.QueryRow(ctx, `SELECT workspace_id FROM knowledge_bases WHERE id=$1`, id).Scan(&ws)
	return ws, err
}

// DeleteKB removes a knowledge base and cascades its docs/chunks/wiki files
// (both knowledge_docs and knowledge_chunks FK knowledge_bases ON DELETE CASCADE).
// Workspace-guarded: the WHERE also scopes by workspace as defense-in-depth.
func (s *Store) DeleteKB(ctx context.Context, id, workspaceScope string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM knowledge_bases WHERE id=$1 AND workspace_id=$2`, id, workspaceScope)
	return err
}

func (s *Store) CreateDoc(ctx context.Context, kbID, title, source string) (string, error) {
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx, `INSERT INTO knowledge_docs (id, kb_id, title, source) VALUES ($1,$2,$3,$4)`,
		id, kbID, title, source)
	return id, err
}

func (s *Store) AddChunk(ctx context.Context, kbID, docID, content string, embedding []float64) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO knowledge_chunks (kb_id, doc_id, content, embedding) VALUES ($1,$2,$3,$4::vector)`,
		kbID, docID, content, vecLiteral(embedding))
	return err
}

// SearchKnowledge returns the k nearest chunks across the given knowledge bases.
func (s *Store) SearchKnowledge(ctx context.Context, kbIDs []string, embedding []float64, k int) ([]KHit, error) {
	if k <= 0 {
		k = 5
	}
	if len(kbIDs) == 0 {
		return []KHit{}, nil
	}
	rows, err := s.pool.Query(ctx,
		`SELECT kb_id, doc_id, coalesce(path,''), coalesce(heading,''), content, embedding <=> $1::vector AS distance
		   FROM knowledge_chunks WHERE kb_id = ANY($2::uuid[])
		  ORDER BY distance LIMIT $3`,
		vecLiteral(embedding), kbIDs, k)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []KHit{}
	for rows.Next() {
		var h KHit
		if err := rows.Scan(&h.KBID, &h.DocID, &h.Path, &h.Heading, &h.Content, &h.Distance); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
