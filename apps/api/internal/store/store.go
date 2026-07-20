// Package store is the durable event-sourced source of truth (Postgres).
package store

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"strconv"
	"strings"

	"aapcp/internal/pb"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schemaSQL string

//go:embed schema_aaop.sql
var schemaAAOPSQL string

// DefaultOrgID is the single-tenant org used until real auth lands. Every row
// carries org_id now so multi-tenancy is a policy change, not a migration.
const DefaultOrgID = "00000000-0000-0000-0000-000000000001"

// DefaultWorkspaceID is the workspace under DefaultOrgID that all pre-multitenancy rows are
// backfilled into, and the fallback scope in AUTH_DISABLED / keyless dev.
const DefaultWorkspaceID = "00000000-0000-0000-0000-0000000000a1"

// DefaultUserID is the AUTH_DISABLED/keyless-dev user. A real UUID (not "dev") + a seeded users
// row so membership inserts (e.g. creating a workspace in dev) don't fail the uuid cast / FK.
const DefaultUserID = "00000000-0000-0000-0000-0000000000d1"

type Store struct{ pool *pgxpool.Pool }

// MemoryHit is a semantic-search result (lower distance = more similar).
type MemoryHit struct {
	SessionID string  `json:"session_id"`
	Content   string  `json:"content"`
	Distance  float64 `json:"distance"`
	Ts        float64 `json:"ts"`
}

func New(ctx context.Context, dsn string) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	if _, err := pool.Exec(ctx, schemaSQL); err != nil {
		pool.Close()
		return nil, fmt.Errorf("schema: %w", err)
	}
	// pgvector memory table. Dim must match the embedder (mock=16, LiteLLM=1536).
	// Set EMBED_DIM before first run; IF NOT EXISTS won't resize an existing table.
	dim := 16
	if v, err := strconv.Atoi(os.Getenv("EMBED_DIM")); err == nil && v > 0 {
		dim = v
	}
	memDDL := fmt.Sprintf(`
		CREATE EXTENSION IF NOT EXISTS vector;
		CREATE TABLE IF NOT EXISTS memory (
			id         BIGSERIAL PRIMARY KEY,
			session_id UUID NOT NULL REFERENCES sessions(id),
			content    TEXT NOT NULL,
			embedding  vector(%d) NOT NULL,
			metadata   JSONB NOT NULL DEFAULT '{}',
			ts         DOUBLE PRECISION NOT NULL
		);
		ALTER TABLE memory ADD COLUMN IF NOT EXISTS agent_id     UUID;
		ALTER TABLE memory ADD COLUMN IF NOT EXISTS org_id       UUID;
		ALTER TABLE memory ADD COLUMN IF NOT EXISTS workspace_id UUID;
		CREATE INDEX IF NOT EXISTS memory_embedding_idx ON memory USING hnsw (embedding vector_cosine_ops);`, dim)
	if _, err := pool.Exec(ctx, memDDL); err != nil {
		pool.Close()
		return nil, fmt.Errorf("memory schema: %w", err)
	}

	// AAOP layer (orgs/agents/knowledge/work).
	if _, err := pool.Exec(ctx, schemaAAOPSQL); err != nil {
		pool.Close()
		return nil, fmt.Errorf("aaop schema: %w", err)
	}
	// knowledge_chunks is dim-aware like memory.
	kbDDL := fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS knowledge_chunks (
			id        BIGSERIAL PRIMARY KEY,
			kb_id     UUID NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
			doc_id    UUID NOT NULL REFERENCES knowledge_docs(id) ON DELETE CASCADE,
			content   TEXT NOT NULL,
				path      TEXT NOT NULL DEFAULT '',
				heading   TEXT NOT NULL DEFAULT '',
			embedding vector(%d) NOT NULL,
			metadata  JSONB NOT NULL DEFAULT '{}',
			ts        DOUBLE PRECISION NOT NULL DEFAULT extract(epoch from now())
		);
		ALTER TABLE knowledge_chunks ADD COLUMN IF NOT EXISTS path    TEXT NOT NULL DEFAULT '';
			ALTER TABLE knowledge_chunks ADD COLUMN IF NOT EXISTS heading TEXT NOT NULL DEFAULT '';
			CREATE INDEX IF NOT EXISTS knowledge_chunks_embedding_idx ON knowledge_chunks USING hnsw (embedding vector_cosine_ops);`, dim)
	if _, err := pool.Exec(ctx, kbDDL); err != nil {
		pool.Close()
		return nil, fmt.Errorf("knowledge schema: %w", err)
	}
	// Seed the default tenant + its default workspace, then backfill workspace_id on every
	// pre-existing row so single-tenant data survives the multi-tenancy switch.
	if _, err := pool.Exec(ctx,
		`INSERT INTO organizations (id, name) VALUES ($1, 'Default Org') ON CONFLICT (id) DO NOTHING`, DefaultOrgID); err != nil {
		pool.Close()
		return nil, fmt.Errorf("seed org: %w", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO workspaces (id, org_id, name, slug) VALUES ($1, $2, 'Default Workspace', 'default') ON CONFLICT (id) DO NOTHING`,
		DefaultWorkspaceID, DefaultOrgID); err != nil {
		pool.Close()
		return nil, fmt.Errorf("seed workspace: %w", err)
	}
	// Seed the dev/keyless user (a real UUID) so AUTH_DISABLED requests that insert memberships
	// (creating a workspace) have a valid users row to reference.
	if _, err := pool.Exec(ctx,
		`INSERT INTO users (id, email, name) VALUES ($1, 'dev@local', 'Dev') ON CONFLICT (id) DO NOTHING`,
		DefaultUserID); err != nil {
		pool.Close()
		return nil, fmt.Errorf("seed dev user: %w", err)
	}
	// Backfill workspace_id on pre-existing single-tenant rows, scoped to the DEFAULT org so a
	// re-run never touches (and collides with) other tenants' rows. org_settings is intentionally
	// EXCLUDED: its workspace_id is an optional workspace-level override — org-level settings
	// legitimately keep workspace_id NULL (GetSettings reads by org_id), and a blanket backfill
	// would force every tenant's org_settings to the default workspace, violating org_settings_ws_uq.
	for _, t := range []string{"agents", "agent_groups", "skills", "tools", "connectors",
		"secrets", "secret_access", "oauth_connections", "knowledge_bases", "loops",
		"permission_rules", "feedback", "eval_cases", "triggers", "sessions", "memory"} {
		if _, err := pool.Exec(ctx,
			fmt.Sprintf(`UPDATE %s SET workspace_id=$1 WHERE workspace_id IS NULL AND org_id=$2`, t), DefaultWorkspaceID, DefaultOrgID); err != nil {
			pool.Close()
			return nil, fmt.Errorf("backfill %s.workspace_id: %w", t, err)
		}
	}
	return &Store{pool: pool}, nil
}

// vecLiteral formats a float slice as a pgvector text literal: [1,2,3].
func vecLiteral(v []float64) string {
	parts := make([]string, len(v))
	for i, f := range v {
		parts[i] = strconv.FormatFloat(f, 'f', -1, 64)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// StoreMemory writes a session's memory vector (from the StoreMemory event).
func (s *Store) StoreMemory(ctx context.Context, sessionID, content string, embedding []float64) error {
	// project agent_id/org_id off the session so a future session can recall this agent's memory.
	_, err := s.pool.Exec(ctx,
		`INSERT INTO memory (session_id, content, embedding, ts, agent_id, org_id)
		 SELECT $1, $2, $3::vector, extract(epoch from now()), s.agent_id, s.org_id
		   FROM sessions s WHERE s.id = $1`,
		sessionID, content, vecLiteral(embedding))
	return err
}

// SearchMemory returns the k nearest session memories by cosine distance, scoped to the
// caller's org (memories are agent+org scoped; unscoped search would leak cross-tenant data).
func (s *Store) SearchMemory(ctx context.Context, orgID string, embedding []float64, k int) ([]MemoryHit, error) {
	if k <= 0 {
		k = 5
	}
	rows, err := s.pool.Query(ctx,
		`SELECT session_id, content, embedding <=> $1::vector AS distance, ts
		   FROM memory WHERE org_id::text = $3 ORDER BY distance LIMIT $2`,
		vecLiteral(embedding), k, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MemoryHit
	for rows.Next() {
		var h MemoryHit
		if err := rows.Scan(&h.SessionID, &h.Content, &h.Distance, &h.Ts); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// RecallMemory returns an agent's k nearest PAST memories (cross-session recall at start),
// scoped to the agent AND (when given) its org so a guessed agent_id can't cross tenants.
func (s *Store) RecallMemory(ctx context.Context, agentID, orgID string, embedding []float64, k int) ([]MemoryHit, error) {
	if k <= 0 {
		k = 5
	}
	rows, err := s.pool.Query(ctx,
		`SELECT session_id, content, embedding <=> $1::vector AS distance, ts
		   FROM memory WHERE agent_id = $2 AND org_id::text = $4
		   ORDER BY distance LIMIT $3`,
		vecLiteral(embedding), agentID, k, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MemoryHit
	for rows.Next() {
		var h MemoryHit
		if err := rows.Scan(&h.SessionID, &h.Content, &h.Distance, &h.Ts); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) Close() { s.pool.Close() }

// CreateSession inserts a pending session and returns its id. agentID may be
// empty (host-mode / agentless demo sessions).
func (s *Store) CreateSession(ctx context.Context, workID, task, agentID string) (string, error) {
	id := uuid.NewString()
	var agent any
	if agentID != "" {
		agent = agentID
	}
	// a session inherits its agent's tenant + workspace (agent-less -> the defaults).
	_, err := s.pool.Exec(ctx,
		`INSERT INTO sessions (id, work_id, task, status, org_id, agent_id, workspace_id)
		 VALUES ($1, $2, $3, 'pending',
		         COALESCE((SELECT org_id FROM agents WHERE id=$5), $4),
		         $5,
		         COALESCE((SELECT workspace_id FROM agents WHERE id=$5), $6))`,
		id, workID, task, DefaultOrgID, agent, DefaultWorkspaceID)
	return id, err
}

// SessionOrg returns a session's owning org id (for budget/settings/permission scoping on
// resume + gRPC — never assume DefaultOrgID for a multi-tenant session).
func (s *Store) SessionOrg(ctx context.Context, id string) (string, error) {
	var org string
	err := s.pool.QueryRow(ctx, `SELECT coalesce(org_id::text,'') FROM sessions WHERE id=$1`, id).Scan(&org)
	return org, err
}

// GetSessionMeta returns a session's launch metadata + status (for resume).
func (s *Store) GetSessionMeta(ctx context.Context, id string) (workID, agentID, task, status string, err error) {
	err = s.pool.QueryRow(ctx,
		`SELECT work_id, coalesce(agent_id::text,''), task, status FROM sessions WHERE id=$1`, id).
		Scan(&workID, &agentID, &task, &status)
	return
}

// SessionWorkspace returns the workspace a session belongs to (for per-workspace budget gates).
func (s *Store) SessionWorkspace(ctx context.Context, id string) (string, error) {
	var ws string
	err := s.pool.QueryRow(ctx, `SELECT coalesce(workspace_id::text,'') FROM sessions WHERE id=$1`, id).Scan(&ws)
	return ws, err
}

// SetSessionTrace records the W3C trace id for a session so the UI can deep-link to it.
func (s *Store) SetSessionTrace(ctx context.Context, sessionID, traceID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE sessions SET trace_id=$2 WHERE id=$1`, sessionID, traceID)
	return err
}

func (s *Store) SetStatus(ctx context.Context, sessionID, status string) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE sessions SET status = $2, ended_at = CASE WHEN $2 IN ('completed','failed','cancelled') THEN now() ELSE ended_at END WHERE id = $1 AND status <> 'cancelled'`,
		sessionID, status)
	return err
}

// SessionStatus returns a session's current status (used by the scheduler to skip late
// terminals for cancelled sessions).
func (s *Store) SessionStatus(ctx context.Context, id string) (string, error) {
	var st string
	err := s.pool.QueryRow(ctx, `SELECT status FROM sessions WHERE id=$1`, id).Scan(&st)
	return st, err
}

// RecordIntervention logs a human command for audit (who paused/injected/approved).
func (s *Store) RecordIntervention(ctx context.Context, sessionID, kind, payload string) error {
	if payload == "" {
		payload = "{}"
	}
	_, err := s.pool.Exec(ctx,
		`INSERT INTO interventions (session_id, kind, payload) VALUES ($1, $2, $3)`,
		sessionID, kind, payload)
	return err
}

// AppendEvent is idempotent on (session_id, seq) — safe under worker resync.
func (s *Store) AppendEvent(ctx context.Context, e *pb.Event) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO events (session_id, seq, type, payload, ts) VALUES ($1, $2, $3, $4, $5)
		 ON CONFLICT (session_id, seq) DO NOTHING`,
		e.SessionId, e.Seq, e.Type, e.Payload, e.Ts)
	return err
}

// ListEvents returns events with seq > afterSeq in order (replay / late-join backfill).
func (s *Store) ListEvents(ctx context.Context, sessionID string, afterSeq int64) ([]*pb.Event, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT session_id, seq, type, payload::text, ts
		   FROM events WHERE session_id = $1 AND seq > $2 ORDER BY seq`,
		sessionID, afterSeq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*pb.Event
	for rows.Next() {
		e := &pb.Event{}
		if err := rows.Scan(&e.SessionId, &e.Seq, &e.Type, &e.Payload, &e.Ts); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
