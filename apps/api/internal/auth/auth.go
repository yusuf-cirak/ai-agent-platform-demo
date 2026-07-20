// Package auth resolves the logged-in user + active workspace from the request cookie and
// carries them in the request context. Handlers read Scope(ctx) (the workspace id) where they
// used to hardcode store.DefaultOrgID, and Role(ctx) for RBAC.
package auth

import (
	"context"
	"net/http"
	"strings"

	"aapcp/internal/store"
)

const (
	CookieSession = "aap_session"
	CookieWS      = "aap_ws"
)

// Ctx is the authenticated principal for a request.
type Ctx struct {
	UserID      string
	OrgID       string
	WorkspaceID string
	Role        string // effective role in the active workspace
}

type ctxKey struct{}

func With(ctx context.Context, a Ctx) context.Context { return context.WithValue(ctx, ctxKey{}, a) }

func From(ctx context.Context) (Ctx, bool) {
	a, ok := ctx.Value(ctxKey{}).(Ctx)
	return a, ok
}

// Scope is the active workspace id — the value handlers pass to store methods.
func Scope(ctx context.Context) string { a, _ := From(ctx); return a.WorkspaceID }
func Role(ctx context.Context) string  { a, _ := From(ctx); return a.Role }
func UserID(ctx context.Context) string { a, _ := From(ctx); return a.UserID }
func OrgID(ctx context.Context) string  { a, _ := From(ctx); return a.OrgID }

// Resolver is the slice of the store the middleware needs.
type Resolver interface {
	UserForSession(ctx context.Context, sessionID string) (string, bool)
	MembershipsForUser(ctx context.Context, userID string) ([]store.Membership, error)
	RoleForWorkspace(ctx context.Context, userID, workspaceID string) (string, bool)
	WorkspaceOrg(ctx context.Context, workspaceID string) (string, error)
	// ResolveClerk JIT-upserts our user/org rows for a verified Clerk identity and returns
	// our internal UUIDs (Clerk org = our tenant; empty clerkOrgID = a per-user personal org).
	ResolveClerk(ctx context.Context, clerkUserID, clerkOrgID string) (userID, orgID string, err error)
}

// publicPrefixes bypass auth entirely (login, health, provider callback, webhook, worker ingest).
var publicPrefixes = []string{
	"/api/auth/login", "/api/auth/signup", "/healthz", "/login.html", "/hooks/",
}

func isPublic(path string) bool {
	if path == "/login.html" {
		return true
	}
	for _, p := range publicPrefixes {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	// OAuth provider callbacks land without our cookie context guaranteed; state is the CSRF gate.
	return strings.HasPrefix(path, "/oauth/") && strings.HasSuffix(path, "/callback")
}

// isPageRequest is a browser navigation to a static page (redirect to login), vs an API call
// (401 so the frontend handles it). Only actual page paths qualify — dotless API GETs do not.
func isPageRequest(r *http.Request) bool {
	p := r.URL.Path
	return r.Method == http.MethodGet && (p == "/" || strings.HasSuffix(p, ".html") || strings.HasPrefix(p, "/cockpit/"))
}

// bearerToken pulls a Clerk session JWT from the Authorization header, or the ?token= query
// param (the WebSocket /watch handshake can't set headers).
func bearerToken(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(h[len("Bearer "):])
	}
	// ?token= is honored ONLY on the WebSocket upgrade handshake — browsers can't set an
	// Authorization header on new WebSocket(). Restricting it here keeps session JWTs out of
	// URLs/access-logs/referers on every other route.
	if strings.HasSuffix(r.URL.Path, "/watch") && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return r.URL.Query().Get("token")
	}
	return ""
}

// Require builds the auth middleware. When disabled (AUTH_DISABLED or keyless dev) it injects
// a default admin principal on the default workspace so existing flows/tests keep working.
func Require(res Resolver, disabled bool, ck *ClerkVerifier) func(http.Handler) http.Handler {
	def := Ctx{UserID: store.DefaultUserID, OrgID: store.DefaultOrgID, WorkspaceID: store.DefaultWorkspaceID, Role: "owner"}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if disabled {
				next.ServeHTTP(w, r.WithContext(With(r.Context(), def)))
				return
			}
			uid := ""
			if ck.Enabled() {
				// Clerk mode: verify a session JWT (Bearer header, or ?token= for the WS
				// /watch upgrade which can't set headers) → JIT-map to our user/org ids.
				if tok := bearerToken(r); tok != "" {
					if cuid, corg, err := ck.Verify(r.Context(), tok); err == nil {
						uid, _, _ = res.ResolveClerk(r.Context(), cuid, corg)
					}
				}
			} else if c, err := r.Cookie(CookieSession); err == nil {
				uid, _ = res.UserForSession(r.Context(), c.Value)
			}
			if uid == "" { // unauthenticated
				if isPublic(r.URL.Path) {
					next.ServeHTTP(w, r)
					return
				}
				if isPageRequest(r) {
					http.Redirect(w, r, "/login.html", http.StatusFound)
					return
				}
				http.Error(w, "authentication required", http.StatusUnauthorized)
				return
			}
			ac := resolveActive(r, res, uid)
			if ac.WorkspaceID == "" { // authenticated but no workspace access
				if isPublic(r.URL.Path) {
					next.ServeHTTP(w, r)
					return
				}
				http.Error(w, "no workspace access", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r.WithContext(With(r.Context(), ac)))
		})
	}
}

// resolveActive picks the active workspace from the aap_ws cookie (validated against
// membership), falling back to the user's first membership.
func resolveActive(r *http.Request, res Resolver, uid string) Ctx {
	// Active workspace: the X-Workspace-Id header wins (the SPA sends it), then the aap_ws
	// cookie (legacy) — each validated against membership; else the first membership.
	wsID := r.Header.Get("X-Workspace-Id")
	if wsID == "" {
		if c, err := r.Cookie(CookieWS); err == nil {
			wsID = c.Value
		}
	}
	if wsID != "" {
		if role, ok := res.RoleForWorkspace(r.Context(), uid, wsID); ok {
			org, _ := res.WorkspaceOrg(r.Context(), wsID)
			return Ctx{UserID: uid, OrgID: org, WorkspaceID: wsID, Role: role}
		}
	}
	ms, _ := res.MembershipsForUser(r.Context(), uid)
	if len(ms) > 0 {
		return Ctx{UserID: uid, OrgID: ms[0].OrgID, WorkspaceID: ms[0].WorkspaceID, Role: ms[0].Role}
	}
	return Ctx{UserID: uid}
}

// AtLeast reports whether have-role meets the want-role threshold (viewer<member<admin<owner).
func AtLeast(have, want string) bool {
	rank := map[string]int{"viewer": 1, "member": 2, "admin": 3, "owner": 4}
	return rank[have] >= rank[want] && rank[have] > 0
}

// writeExempt: state-changing paths a viewer (read-only) may still call.
func writeExempt(path string) bool {
	switch path {
	case "/api/auth/login", "/api/auth/signup", "/api/auth/logout", "/api/auth/workspace":
		return true
	}
	return false
}

// EnforceWrite blocks mutating requests (POST/PUT/PATCH/DELETE) for viewers — read-only role.
// member+ pass; unauthenticated/public requests already handled upstream by Require.
func EnforceWrite(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !writeExempt(r.URL.Path) {
			if a, ok := From(r.Context()); ok && a.Role == "viewer" {
				http.Error(w, "read-only: your role in this workspace is viewer", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
