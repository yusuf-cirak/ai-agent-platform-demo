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
