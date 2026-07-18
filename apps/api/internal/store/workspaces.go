package store

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
)

// ErrLastAdmin blocks removing the only admin/owner of a workspace (would orphan it).
var ErrLastAdmin = errors.New("cannot remove the last admin of a workspace")

type Workspace struct {
	ID    string `json:"id"`
	OrgID string `json:"org_id"`
	Name  string `json:"name"`
	Slug  string `json:"slug"`
}

// CreateWorkspace adds a workspace to a tenant and makes creator an admin of it.
func (s *Store) CreateWorkspace(ctx context.Context, orgID, name, creatorUserID string) (string, error) {
	id := uuid.NewString()
	slug := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(name), " ", "-"))
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO workspaces (id, org_id, name, slug) VALUES ($1,$2,$3,$4)`,
		id, orgID, name, slug); err != nil {
		return "", err
	}
	if creatorUserID != "" {
		if _, err = tx.Exec(ctx, `INSERT INTO memberships (id, user_id, org_id, workspace_id, role) VALUES ($1,$2,$3,$4,'admin')`,
			uuid.NewString(), creatorUserID, orgID, id); err != nil {
			return "", err
		}
	}
	return id, tx.Commit(ctx)
}

// ListWorkspaces returns all workspaces in a tenant.
func (s *Store) ListWorkspaces(ctx context.Context, orgID string) ([]Workspace, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, org_id, name, coalesce(slug,'') FROM workspaces WHERE org_id=$1 ORDER BY created_at`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Workspace{}
	for rows.Next() {
		var w Workspace
		if err := rows.Scan(&w.ID, &w.OrgID, &w.Name, &w.Slug); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// WorkspaceMember is a user's membership row for the members UI.
type WorkspaceMember struct {
	UserID string `json:"user_id"`
	Email  string `json:"email"`
	Name   string `json:"name"`
	Role   string `json:"role"`
}

func (s *Store) ListWorkspaceMembers(ctx context.Context, workspaceID string) ([]WorkspaceMember, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT u.id, u.email, coalesce(u.name,''), m.role
		  FROM memberships m JOIN users u ON u.id = m.user_id
		 WHERE m.workspace_id = $1 ORDER BY u.email`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkspaceMember{}
	for rows.Next() {
		var m WorkspaceMember
		if err := rows.Scan(&m.UserID, &m.Email, &m.Name, &m.Role); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// AddMember adds (or re-roles) a user to a workspace by email. Returns error if no such user.
func (s *Store) AddMember(ctx context.Context, orgID, workspaceID, email, role string) error {
	var uid string
	if err := s.pool.QueryRow(ctx, `SELECT id FROM users WHERE lower(email)=lower($1)`, strings.TrimSpace(email)).Scan(&uid); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO memberships (id, user_id, org_id, workspace_id, role) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (user_id, workspace_id) WHERE workspace_id IS NOT NULL DO UPDATE SET role=$5`,
		uuid.NewString(), uid, orgID, workspaceID, role)
	return err
}

func (s *Store) RemoveMember(ctx context.Context, workspaceID, userID string) error {
	// Don't orphan a workspace: if the target is an admin/owner and the last one, refuse.
	var role string
	_ = s.pool.QueryRow(ctx, `SELECT coalesce(role,'') FROM memberships WHERE workspace_id=$1 AND user_id=$2`,
		workspaceID, userID).Scan(&role)
	if role == "admin" || role == "owner" {
		var n int
		if err := s.pool.QueryRow(ctx,
			`SELECT count(*) FROM memberships WHERE workspace_id=$1 AND role IN ('admin','owner')`,
			workspaceID).Scan(&n); err == nil && n <= 1 {
			return ErrLastAdmin
		}
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM memberships WHERE workspace_id=$1 AND user_id=$2`, workspaceID, userID)
	return err
}
