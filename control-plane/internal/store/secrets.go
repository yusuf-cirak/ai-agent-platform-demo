package store

import (
	"context"
	"regexp"

	"github.com/google/uuid"
)

// Secret is metadata ONLY — the value is never included in listings/responses.
type Secret struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// CreateSecret stores (or replaces, by org+name) an encrypted secret value.
func (s *Store) CreateSecret(ctx context.Context, orgID, name, kind, value string) (string, error) {
	if kind == "" {
		kind = "generic"
	}
	enc, err := Encrypt(value)
	if err != nil {
		return "", err
	}
	id := uuid.NewString()
	err = s.pool.QueryRow(ctx, `
		INSERT INTO secrets (id, org_id, name, kind, value_enc) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (org_id, name) DO UPDATE SET value_enc=$5, kind=$4, updated_at=now()
		RETURNING id`, id, orgID, name, kind, enc).Scan(&id)
	return id, err
}

func (s *Store) ListSecrets(ctx context.Context, orgID string) ([]Secret, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, name, kind, to_char(created_at,'YYYY-MM-DD HH24:MI'), to_char(updated_at,'YYYY-MM-DD HH24:MI')
		   FROM secrets WHERE org_id=$1 ORDER BY name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Secret{}
	for rows.Next() {
		var x Secret
		if err := rows.Scan(&x.ID, &x.Name, &x.Kind, &x.CreatedAt, &x.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) DeleteSecret(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM secrets WHERE id=$1`, id)
	return err
}

// GetSecretValue decrypts a named secret (server-side ONLY).
func (s *Store) GetSecretValue(ctx context.Context, orgID, name string) (string, bool) {
	var enc string
	if err := s.pool.QueryRow(ctx, `SELECT value_enc FROM secrets WHERE org_id=$1 AND name=$2`, orgID, name).Scan(&enc); err != nil {
		return "", false
	}
	v, err := Decrypt(enc)
	if err != nil {
		return "", false
	}
	return v, true
}

var secretRef = regexp.MustCompile(`\{\{\s*secret:([A-Za-z0-9_.-]+)\s*\}\}`)

// resolveRefs replaces every {{secret:name}} with lookup(name) (empty when unknown). Pure —
// unit-testable without a DB.
func resolveRefs(text string, lookup func(name string) (string, bool)) string {
	if text == "" || !secretRef.MatchString(text) {
		return text
	}
	return secretRef.ReplaceAllStringFunc(text, func(m string) string {
		name := secretRef.FindStringSubmatch(m)[1]
		if v, ok := lookup(name); ok {
			return v
		}
		return ""
	})
}

// ResolveSecrets replaces every {{secret:name}} in text with the org's decrypted value
// (server-side, just before it reaches the worker). Unknown refs -> empty string.
func (s *Store) ResolveSecrets(ctx context.Context, orgID, text string) string {
	return resolveRefs(text, func(name string) (string, bool) {
		return s.GetSecretValue(ctx, orgID, name)
	})
}
