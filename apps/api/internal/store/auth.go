package store

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

var ErrAuth = errors.New("invalid credentials")

type User struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// Membership is one workspace a user can access, with their role there.
type Membership struct {
	OrgID         string `json:"org_id"`
	WorkspaceID   string `json:"workspace_id"`
	WorkspaceName string `json:"workspace_name"`
	Role          string `json:"role"`
}

// Signup creates a new global user AND bootstraps them a tenant + default workspace they own.
func (s *Store) Signup(ctx context.Context, email, password, name string) (userID string, err error) {
	email = strings.TrimSpace(strings.ToLower(email))
	if email == "" || len(password) < 8 {
		return "", errors.New("email required and password must be >= 8 chars")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	uid, orgID, wsID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err = tx.Exec(ctx, `INSERT INTO users (id, email, name, password_hash) VALUES ($1,$2,$3,$4)`,
		uid, email, name, string(hash)); err != nil {
		return "", err // unique(lower(email)) violation surfaces here
	}
	if _, err = tx.Exec(ctx, `INSERT INTO organizations (id, name) VALUES ($1,$2)`, orgID, name+"'s org"); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO workspaces (id, org_id, name, slug) VALUES ($1,$2,'Default Workspace','default')`, wsID, orgID); err != nil {
		return "", err
	}
	// tenant-owner (workspace_id NULL) + workspace-admin memberships
	if _, err = tx.Exec(ctx, `INSERT INTO memberships (id, user_id, org_id, workspace_id, role) VALUES
		($1,$2,$3,NULL,'owner'), ($4,$2,$3,$5,'admin')`,
		uuid.NewString(), uid, orgID, uuid.NewString(), wsID); err != nil {
		return "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", err
	}
	return uid, nil
}

// Login verifies credentials and returns the user id.
func (s *Store) Login(ctx context.Context, email, password string) (string, error) {
	var id, hash string
	err := s.pool.QueryRow(ctx, `SELECT id, password_hash FROM users WHERE lower(email)=lower($1)`,
		strings.TrimSpace(email)).Scan(&id, &hash)
	if err != nil || hash == "" {
		return "", ErrAuth
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return "", ErrAuth
	}
	return id, nil
}

func (s *Store) GetUser(ctx context.Context, id string) (User, error) {
	var u User
	err := s.pool.QueryRow(ctx, `SELECT id, email, coalesce(name,'') FROM users WHERE id=$1`, id).
		Scan(&u.ID, &u.Email, &u.Name)
	return u, err
}

// CreateAuthSession opens a login session (30d) and returns its id (the cookie value).
func (s *Store) CreateAuthSession(ctx context.Context, userID string) (string, error) {
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx, `INSERT INTO auth_sessions (id, user_id, expires_at) VALUES ($1,$2, now()+interval '30 days')`,
		id, userID)
	return id, err
}

// UserForSession returns the user id for a non-expired login session.
func (s *Store) UserForSession(ctx context.Context, sessionID string) (string, bool) {
	var uid string
	err := s.pool.QueryRow(ctx, `SELECT user_id FROM auth_sessions WHERE id=$1 AND expires_at > now()`, sessionID).Scan(&uid)
	if err != nil {
		return "", false
	}
	return uid, true
}

func (s *Store) DeleteAuthSession(ctx context.Context, sessionID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM auth_sessions WHERE id=$1`, sessionID)
	return err
}

// MembershipsForUser lists the workspaces a user can access + their role in each (workspace
// memberships plus every workspace of any tenant where they hold a tenant-level role).
func (s *Store) MembershipsForUser(ctx context.Context, userID string) ([]Membership, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT w.org_id, w.id, w.name,
		       coalesce(mw.role, mt.role) AS role
		  FROM workspaces w
		  LEFT JOIN memberships mw ON mw.workspace_id = w.id  AND mw.user_id = $1
		  LEFT JOIN memberships mt ON mt.org_id = w.org_id AND mt.workspace_id IS NULL AND mt.user_id = $1
		 WHERE mw.user_id IS NOT NULL OR mt.user_id IS NOT NULL
		 ORDER BY w.created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Membership{}
	for rows.Next() {
		var m Membership
		if err := rows.Scan(&m.OrgID, &m.WorkspaceID, &m.WorkspaceName, &m.Role); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// RoleForWorkspace returns the user's effective role in a workspace: the direct workspace
// role, else a tenant-level (owner/admin) role over the workspace's org, else "" (no access).
func (s *Store) RoleForWorkspace(ctx context.Context, userID, workspaceID string) (string, bool) {
	var role string
	err := s.pool.QueryRow(ctx, `
		SELECT coalesce(mw.role, mt.role)
		  FROM workspaces w
		  LEFT JOIN memberships mw ON mw.workspace_id = w.id  AND mw.user_id = $1
		  LEFT JOIN memberships mt ON mt.org_id = w.org_id AND mt.workspace_id IS NULL AND mt.user_id = $1
		 WHERE w.id = $2 AND (mw.user_id IS NOT NULL OR mt.user_id IS NOT NULL)`,
		userID, workspaceID).Scan(&role)
	if err != nil || role == "" {
		return "", false
	}
	return role, true
}

// WorkspaceOrg returns the tenant a workspace belongs to.
func (s *Store) WorkspaceOrg(ctx context.Context, workspaceID string) (string, error) {
	var org string
	err := s.pool.QueryRow(ctx, `SELECT org_id FROM workspaces WHERE id=$1`, workspaceID).Scan(&org)
	return org, err
}

// SeedAdmin idempotently ensures an admin user exists on the default tenant/workspace, so a
// fresh deploy has a first login. No-op if the email already exists.
func (s *Store) SeedAdmin(ctx context.Context, email, password string) error {
	email = strings.TrimSpace(strings.ToLower(email))
	if email == "" || password == "" {
		return nil
	}
	var exists bool
	_ = s.pool.QueryRow(ctx, `SELECT true FROM users WHERE lower(email)=$1`, email).Scan(&exists)
	if exists {
		return nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	uid := uuid.NewString()
	if _, err = s.pool.Exec(ctx, `INSERT INTO users (id, email, name, password_hash) VALUES ($1,$2,'Admin',$3)`,
		uid, email, string(hash)); err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO memberships (id, user_id, org_id, workspace_id, role) VALUES
			($1,$2,$3,NULL,'owner'), ($4,$2,$3,$5,'admin')`,
		uuid.NewString(), uid, DefaultOrgID, uuid.NewString(), DefaultWorkspaceID)
	return err
}
