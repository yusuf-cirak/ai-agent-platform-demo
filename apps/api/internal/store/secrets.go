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
		INSERT INTO secrets (id, org_id, workspace_id, name, kind, value_enc) VALUES ($1,(SELECT org_id FROM workspaces WHERE id=$2),$2,$3,$4,$5)
		ON CONFLICT (workspace_id, name) WHERE workspace_id IS NOT NULL DO UPDATE SET value_enc=$5, kind=$4, updated_at=now()
		RETURNING id`, id, orgID, name, kind, enc).Scan(&id)
	return id, err
}

// CreateOrgSecret stores (or replaces, by org+name) a TENANT-scoped encrypted secret
// (workspace_id NULL). Used for tenant BYOK provider keys, shared across the org's workspaces.
func (s *Store) CreateOrgSecret(ctx context.Context, orgID, name, kind, value string) (string, error) {
	if kind == "" {
		kind = "generic"
	}
	enc, err := Encrypt(value)
	if err != nil {
		return "", err
	}
	id := uuid.NewString()
	// Target the base UNIQUE(org_id, name) constraint (covers ALL rows), and normalize the row to
	// org scope (workspace_id=NULL). This upserts cleanly even over a leftover WORKSPACE-scoped
	// row of the same (org_id, name) from the old per-workspace BYOK flow, instead of 500ing on
	// the base constraint.
	// A new/updated key is unverified until a live ping confirms it (verified_at reset to NULL).
	err = s.pool.QueryRow(ctx, `
		INSERT INTO secrets (id, org_id, workspace_id, name, kind, value_enc) VALUES ($1,$2,NULL,$3,$4,$5)
		ON CONFLICT (org_id, name) DO UPDATE SET workspace_id=NULL, value_enc=$5, kind=$4, updated_at=now(), verified_at=NULL
		RETURNING id`, id, orgID, name, kind, enc).Scan(&id)
	return id, err
}

// SetOrgSecretVerified stamps (ok=true) or clears (ok=false) the last-validated time on a
// tenant BYOK secret, so the Providers UI can show a persistent "verified" state.
func (s *Store) SetOrgSecretVerified(ctx context.Context, orgID, name string, ok bool) error {
	set := "verified_at=NULL"
	if ok {
		set = "verified_at=now()"
	}
	_, err := s.pool.Exec(ctx, `UPDATE secrets SET `+set+` WHERE org_id=$1 AND workspace_id IS NULL AND name=$2`, orgID, name)
	return err
}

// OrgSecretStatus reports whether a tenant BYOK secret exists and whether it last verified OK.
func (s *Store) OrgSecretStatus(ctx context.Context, orgID, name string) (configured, verified bool) {
	var vAt *string
	err := s.pool.QueryRow(ctx,
		`SELECT to_char(verified_at,'YYYY-MM-DD') FROM secrets WHERE org_id=$1 AND workspace_id IS NULL AND name=$2`,
		orgID, name).Scan(&vAt)
	if err != nil {
		return false, false
	}
	return true, vAt != nil
}

// OrgSecretValue decrypts a tenant-scoped secret (workspace_id NULL). Server-side only.
func (s *Store) OrgSecretValue(ctx context.Context, orgID, name string) (string, bool) {
	var enc string
	if err := s.pool.QueryRow(ctx, `SELECT value_enc FROM secrets WHERE org_id=$1 AND workspace_id IS NULL AND name=$2`, orgID, name).Scan(&enc); err != nil {
		return "", false
	}
	v, err := Decrypt(enc)
	if err != nil {
		return "", false
	}
	return v, true
}

// DeleteOrgSecretByName removes a tenant-scoped secret by name (workspace_id NULL).
func (s *Store) DeleteOrgSecretByName(ctx context.Context, orgID, name string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM secrets WHERE org_id=$1 AND workspace_id IS NULL AND name=$2`, orgID, name)
	return err
}

// "byok:" names are reserved for AI-provider keys (Providers API, org-scoped). The vault
// never lists or deletes them — that also hides workspace-scoped leftovers of the old
// per-workspace BYOK flow.
func (s *Store) ListSecrets(ctx context.Context, orgID string) ([]Secret, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, name, kind, to_char(created_at,'YYYY-MM-DD HH24:MI'), to_char(updated_at,'YYYY-MM-DD HH24:MI')
		   FROM secrets WHERE workspace_id=$1 AND name NOT LIKE 'byok:%' ORDER BY name`, orgID)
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

// DeleteSecret removes a secret by id, scoped to the caller's workspace. Returns
// (false, nil) if the id doesn't exist or belongs to another workspace — handler
// treats that as 404 rather than revealing existence.
func (s *Store) DeleteSecret(ctx context.Context, id, workspaceID string) (bool, error) {
	ct, err := s.pool.Exec(ctx, `DELETE FROM secrets WHERE id=$1 AND workspace_id=$2 AND name NOT LIKE 'byok:%'`, id, workspaceID)
	return ct.RowsAffected() > 0, err
}

// DeleteSecretByName removes a workspace's secret by its name (the existing DeleteSecret
// takes an id). Used by the AI Providers API to remove byok:<provider> keys.
func (s *Store) DeleteSecretByName(ctx context.Context, orgID, name string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM secrets WHERE workspace_id=$1 AND name=$2`, orgID, name)
	return err
}

// GetSecretValue decrypts a named secret (server-side ONLY).
func (s *Store) GetSecretValue(ctx context.Context, orgID, name string) (string, bool) {
	var enc string
	if err := s.pool.QueryRow(ctx, `SELECT value_enc FROM secrets WHERE workspace_id=$1 AND name=$2`, orgID, name).Scan(&enc); err != nil {
		return "", false
	}
	v, err := Decrypt(enc)
	if err != nil {
		return "", false
	}
	return v, true
}

var refRe = regexp.MustCompile(`\{\{\s*(secret|oauth):([A-Za-z0-9_.-]+)\s*\}\}`)

// resolveRefs replaces every {{secret:name}} / {{oauth:provider}} with lookup(kind,name)
// (empty when unknown). Pure — unit-testable without a DB.
func resolveRefs(text string, lookup func(kind, name string) (string, bool)) string {
	if text == "" || !refRe.MatchString(text) {
		return text
	}
	return refRe.ReplaceAllStringFunc(text, func(m string) string {
		g := refRe.FindStringSubmatch(m)
		if v, ok := lookup(g[1], g[2]); ok {
			return v
		}
		return ""
	})
}

func (s *Store) lookupRef(ctx context.Context, orgID, kind, name string) (string, bool) {
	if kind == "oauth" {
		return s.OAuthAccessToken(ctx, orgID, name)
	}
	return s.GetSecretValue(ctx, orgID, name)
}

// ResolveSecrets replaces {{secret:name}} / {{oauth:provider}} refs with their live values
// (server-side, just before it reaches the worker). Unknown refs -> empty string.
func (s *Store) ResolveSecrets(ctx context.Context, orgID, text string) string {
	return resolveRefs(text, func(kind, name string) (string, bool) {
		return s.lookupRef(ctx, orgID, kind, name)
	})
}

// ResolveSecretsAudited is ResolveSecrets that also records a secret_access row for every
// ref it resolves (hit or miss) — the per-use audit trail.
func (s *Store) ResolveSecretsAudited(ctx context.Context, orgID, agentID, sessionID, text string) string {
	return resolveRefs(text, func(kind, name string) (string, bool) {
		v, ok := s.lookupRef(ctx, orgID, kind, name)
		auditName := name
		if kind == "oauth" {
			auditName = "oauth:" + name
		}
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO secret_access (secret_id, org_id, workspace_id, name, agent_id, session_id, found)
			SELECT (SELECT id FROM secrets WHERE workspace_id=$1 AND name=$2), (SELECT org_id FROM workspaces WHERE id=$1), $1, $2, $3, $4, $5`,
			orgID, auditName, nullUUID(agentID), nullUUID(sessionID), ok)
		return v, ok
	})
}

// SecretAccess is one audit-log row for the UI.
type SecretAccess struct {
	Name      string `json:"name"`
	AgentID   string `json:"agent_id"`
	SessionID string `json:"session_id"`
	Found     bool   `json:"found"`
	At        string `json:"at"`
}

// SecretAccessLog returns recent secret accesses (optionally filtered by secret name).
func (s *Store) SecretAccessLog(ctx context.Context, orgID, name string, limit int) ([]SecretAccess, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		SELECT name, coalesce(agent_id::text,''), coalesce(session_id::text,''), found,
		       to_char(at,'YYYY-MM-DD HH24:MI:SS')
		  FROM secret_access
		 WHERE workspace_id=$1 AND ($2='' OR name=$2)
		 ORDER BY at DESC LIMIT $3`, orgID, name, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SecretAccess{}
	for rows.Next() {
		var a SecretAccess
		if err := rows.Scan(&a.Name, &a.AgentID, &a.SessionID, &a.Found, &a.At); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
