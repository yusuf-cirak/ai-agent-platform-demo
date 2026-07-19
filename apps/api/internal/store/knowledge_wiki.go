package store

import (
	"context"

	"github.com/google/uuid"
)

// KFile is one markdown file in a knowledge wiki (path + title for the tree).
type KFile struct {
	Path  string `json:"path"`
	Title string `json:"title"`
}

// UpsertDoc replaces the file at (kb, path): drops the old doc (its chunks cascade) and
// inserts the new full-markdown doc. Returns the new doc id for chunking.
func (s *Store) UpsertDoc(ctx context.Context, kbID, path, content string) (string, error) {
	if _, err := s.pool.Exec(ctx, `DELETE FROM knowledge_docs WHERE kb_id=$1 AND path=$2`, kbID, path); err != nil {
		return "", err
	}
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx,
		`INSERT INTO knowledge_docs (id, kb_id, title, source, path, content) VALUES ($1,$2,$3,'wiki',$4,$5)`,
		id, kbID, path, path, content)
	return id, err
}

// AddChunkAt stores a markdown section chunk with its file path + heading (for citation
// and so search hits point back into the wiki).
func (s *Store) AddChunkAt(ctx context.Context, kbID, docID, path, heading, content string, embedding []float64) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO knowledge_chunks (kb_id, doc_id, path, heading, content, embedding)
		 VALUES ($1,$2,$3,$4,$5,$6::vector)`,
		kbID, docID, path, heading, content, vecLiteral(embedding))
	return err
}

// ListFiles returns the file tree (paths) across the given knowledge bases.
func (s *Store) ListFiles(ctx context.Context, kbIDs []string) ([]KFile, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT path, title FROM knowledge_docs WHERE kb_id = ANY($1::uuid[]) AND path <> '' ORDER BY path`, kbIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []KFile{}
	for rows.Next() {
		var f KFile
		if err := rows.Scan(&f.Path, &f.Title); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// KFileContent is a wiki file's path + full markdown (for the link-graph parser).
type KFileContent struct {
	Path    string
	Content string
}

// FileContents returns every wiki file (path + content) in a knowledge base.
func (s *Store) FileContents(ctx context.Context, kbID string) ([]KFileContent, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT path, content FROM knowledge_docs WHERE kb_id=$1 AND path <> '' ORDER BY path`, kbID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []KFileContent{}
	for rows.Next() {
		var f KFileContent
		if err := rows.Scan(&f.Path, &f.Content); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetFile returns the full markdown of a wiki file (for kb_read / kb_index).
func (s *Store) GetFile(ctx context.Context, kbIDs []string, path string) (string, error) {
	var content string
	err := s.pool.QueryRow(ctx,
		`SELECT content FROM knowledge_docs WHERE kb_id = ANY($1::uuid[]) AND path=$2 LIMIT 1`, kbIDs, path).Scan(&content)
	return content, err
}

// DeleteFile removes a wiki file (chunks cascade).
func (s *Store) DeleteFile(ctx context.Context, kbID, path string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM knowledge_docs WHERE kb_id=$1 AND path=$2 AND path <> ''`, kbID, path)
	return err
}
