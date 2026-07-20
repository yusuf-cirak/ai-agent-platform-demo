package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

// ResolveClerk maps a verified Clerk identity to our internal UUIDs, JIT-upserting rows as
// needed. Clerk org = our tenant/org. An empty clerkOrgID (user has no active Clerk org) maps
// to a stable per-user personal org ("personal:<clerkUserID>") so every user still has a
// tenant. When an org is first materialized here it also gets a default workspace (mirroring
// Signup) so the user's first request lands on a real workspace; the org-level membership is
// 'owner' for that creator, 'member' for anyone joining an already-existing org later.
//
// ponytail: SELECT-then-INSERT under a tx, not an upsert-returning. Concurrent first-requests
// for the same brand-new org race on the org unique index — the loser's tx aborts and its
// request 401s; the client retries and finds the org. Fine at login rates; revisit only if
// that retry becomes visible.
func (s *Store) ResolveClerk(ctx context.Context, clerkUserID, clerkOrgID string) (userID, orgID string, err error) {
	if clerkUserID == "" {
		return "", "", errors.New("empty clerk user id")
	}
	if clerkOrgID == "" {
		clerkOrgID = "personal:" + clerkUserID
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback(ctx)

	// Org: find by clerk_org_id, else create.
	newOrg := false
	if err = tx.QueryRow(ctx, `SELECT id FROM organizations WHERE clerk_org_id=$1`, clerkOrgID).Scan(&orgID); err != nil {
		orgID = uuid.NewString()
		if _, err = tx.Exec(ctx, `INSERT INTO organizations (id, name, clerk_org_id) VALUES ($1,$2,$3)`,
			orgID, clerkOrgID, clerkOrgID); err != nil {
			return "", "", err
		}
		newOrg = true
	}

	// User: find by clerk_user_id, else create. Synthetic unique email keeps the lower(email)
	// unique index from colliding across Clerk users (session JWTs carry no email claim).
	if err = tx.QueryRow(ctx, `SELECT id FROM users WHERE clerk_user_id=$1`, clerkUserID).Scan(&userID); err != nil {
		userID = uuid.NewString()
		if _, err = tx.Exec(ctx, `INSERT INTO users (id, email, clerk_user_id) VALUES ($1,$2,$3)`,
			userID, clerkUserID+"@clerk.local", clerkUserID); err != nil {
			return "", "", err
		}
	}

	// Org-level membership (workspace_id NULL): owner for the org creator, member otherwise.
	role := "member"
	if newOrg {
		role = "owner"
	}
	if _, err = tx.Exec(ctx, `INSERT INTO memberships (id, user_id, org_id, workspace_id, role)
		VALUES ($1,$2,$3,NULL,$4)
		ON CONFLICT (user_id, org_id) WHERE workspace_id IS NULL DO NOTHING`,
		uuid.NewString(), userID, orgID, role); err != nil {
		return "", "", err
	}

	// New org: seed a default workspace + workspace-admin membership so the first request
	// resolves to a real workspace (mirrors Signup).
	if newOrg {
		wsID := uuid.NewString()
		if _, err = tx.Exec(ctx, `INSERT INTO workspaces (id, org_id, name, slug) VALUES ($1,$2,'Default Workspace','default')`,
			wsID, orgID); err != nil {
			return "", "", err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO memberships (id, user_id, org_id, workspace_id, role)
			VALUES ($1,$2,$3,$4,'admin')
			ON CONFLICT (user_id, workspace_id) WHERE workspace_id IS NOT NULL DO NOTHING`,
			uuid.NewString(), userID, orgID, wsID); err != nil {
			return "", "", err
		}
	}

	if err = tx.Commit(ctx); err != nil {
		return "", "", err
	}
	return userID, orgID, nil
}
