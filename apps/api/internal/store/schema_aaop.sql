-- AAOP layer: orgs, agents + bindings, tools, connectors, knowledge, work DAG.
-- Multi-tenant by design: org_id on every table now; auth/RBAC enforced later.
-- Idempotent. knowledge_chunks (vector) is created dim-aware in store.New().

CREATE TABLE IF NOT EXISTS organizations (
    id         UUID PRIMARY KEY,
    name       TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS users (
    id         UUID PRIMARY KEY,
    org_id     UUID NOT NULL REFERENCES organizations(id),
    email      TEXT NOT NULL,
    role       TEXT NOT NULL DEFAULT 'owner',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- users become GLOBAL identities (login). org_id/role kept nullable for back-compat.
ALTER TABLE users ALTER COLUMN org_id DROP NOT NULL;
ALTER TABLE users ADD COLUMN IF NOT EXISTS password_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS name          TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS users_email_uq ON users (lower(email));

-- Clerk identity linkage (two-level tenancy: Clerk org = our tenant/org, workspace stays ours).
ALTER TABLE users ADD COLUMN IF NOT EXISTS clerk_user_id TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS users_clerk_uid_idx ON users(clerk_user_id) WHERE clerk_user_id IS NOT NULL AND clerk_user_id <> '';
ALTER TABLE organizations ADD COLUMN IF NOT EXISTS clerk_org_id TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS orgs_clerk_oid_idx ON organizations(clerk_org_id) WHERE clerk_org_id IS NOT NULL AND clerk_org_id <> '';

-- A tenant (organization) contains workspaces; workspaces are the isolation unit.
CREATE TABLE IF NOT EXISTS workspaces (
    id         UUID PRIMARY KEY,
    org_id     UUID NOT NULL REFERENCES organizations(id),
    name       TEXT NOT NULL,
    slug       TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (org_id, slug)
);

-- The RBAC edge. workspace_id NULL = tenant-level role (owner/admin over the whole org);
-- workspace_id set = per-workspace role (admin|member|viewer).
CREATE TABLE IF NOT EXISTS memberships (
    id           UUID PRIMARY KEY,
    user_id      UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    org_id       UUID NOT NULL REFERENCES organizations(id),
    workspace_id UUID REFERENCES workspaces(id) ON DELETE CASCADE,
    role         TEXT NOT NULL DEFAULT 'member',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- one membership row per (user, workspace); tenant-level rows (NULL ws) unique per (user, org)
CREATE UNIQUE INDEX IF NOT EXISTS memberships_user_ws_uq  ON memberships (user_id, workspace_id) WHERE workspace_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS memberships_user_org_uq ON memberships (user_id, org_id)       WHERE workspace_id IS NULL;

-- Server-side login sessions (the cookie holds the id; revocable).
CREATE TABLE IF NOT EXISTS auth_sessions (
    id         UUID PRIMARY KEY,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS agents (
    id            UUID PRIMARY KEY,
    org_id        UUID NOT NULL REFERENCES organizations(id),
    name          TEXT NOT NULL,
    system_prompt TEXT NOT NULL DEFAULT '',
    model         TEXT NOT NULL DEFAULT 'claude',
    config        JSONB NOT NULL DEFAULT '{}',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- agent character: groups (own color) + per-agent color/icon/soul + group membership.
CREATE TABLE IF NOT EXISTS agent_groups (
    id         UUID PRIMARY KEY,
    org_id     UUID NOT NULL REFERENCES organizations(id),
    name       TEXT NOT NULL,
    color      TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE agents ADD COLUMN IF NOT EXISTS color    TEXT NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS icon     TEXT NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS soul     TEXT NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS group_id UUID REFERENCES agent_groups(id);
ALTER TABLE agents ADD COLUMN IF NOT EXISTS kind     TEXT NOT NULL DEFAULT 'user';  -- 'user' | 'chat' (hidden per-chat ephemeral agent)

-- agent bindings
CREATE TABLE IF NOT EXISTS agent_tools (
    agent_id UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    tool_key TEXT NOT NULL,
    config   JSONB NOT NULL DEFAULT '{}',
    PRIMARY KEY (agent_id, tool_key)
);
CREATE TABLE IF NOT EXISTS agent_knowledge (
    agent_id UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    kb_id    UUID NOT NULL,
    PRIMARY KEY (agent_id, kb_id)
);
-- Connectors were formerly "mcp_servers" (the integration layer now covers declarative app
-- connectors too, not only MCP-protocol servers). Rename in place on existing DBs; idempotent.
ALTER TABLE IF EXISTS mcp_servers RENAME TO connectors;
ALTER TABLE IF EXISTS agent_mcp_servers RENAME TO agent_connectors;
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM information_schema.columns
               WHERE table_name='agent_connectors' AND column_name='mcp_id') THEN
        ALTER TABLE agent_connectors RENAME COLUMN mcp_id TO connector_id;
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS agent_connectors (
    agent_id     UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    connector_id UUID NOT NULL,
    PRIMARY KEY (agent_id, connector_id)
);

-- skills: prompt + script bundle (user-authored + system), bound to agents
CREATE TABLE IF NOT EXISTS skills (
    id         UUID PRIMARY KEY,
    org_id     UUID NOT NULL REFERENCES organizations(id),
    name       TEXT NOT NULL,
    prompt     TEXT NOT NULL DEFAULT '',
    scripts    JSONB NOT NULL DEFAULT '{}',   -- path -> content, materialized in workspace
    is_system  BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE skills ADD COLUMN IF NOT EXISTS env JSONB NOT NULL DEFAULT '{}'; -- env vars (values may be {{secret:name}})
-- catalog revival: prompt-only skills carry optional starter files + provenance. (scripts/env above are dead.)
ALTER TABLE skills ADD COLUMN IF NOT EXISTS files  JSONB NOT NULL DEFAULT '{}';       -- path -> content (served to FE; worker materialization is a follow-up)
ALTER TABLE skills ADD COLUMN IF NOT EXISTS slug   TEXT;                                -- catalog/import provenance slug (nullable)
ALTER TABLE skills ADD COLUMN IF NOT EXISTS origin TEXT NOT NULL DEFAULT 'custom';      -- custom | catalog | import
CREATE TABLE IF NOT EXISTS agent_skills (
    agent_id UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    skill_id UUID NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
    PRIMARY KEY (agent_id, skill_id)
);

CREATE TABLE IF NOT EXISTS tools (
    id         UUID PRIMARY KEY,
    org_id     UUID NOT NULL REFERENCES organizations(id),
    key        TEXT NOT NULL,
    kind       TEXT NOT NULL DEFAULT 'builtin',   -- builtin | mcp | http
    schema     JSONB NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS connectors (
    id         UUID PRIMARY KEY,
    org_id     UUID NOT NULL REFERENCES organizations(id),
    name       TEXT NOT NULL,
    url        TEXT NOT NULL,
    transport  TEXT NOT NULL DEFAULT 'http',      -- http | stdio | sse
    auth       JSONB NOT NULL DEFAULT '{}',        -- legacy/unused (plaintext); use auth_enc
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE connectors ADD COLUMN IF NOT EXISTS auth_enc TEXT NOT NULL DEFAULT ''; -- AES-GCM({headers,env} JSON)
-- stdio transport: the worker spawns `command args...` and speaks JSON-RPC over stdin/stdout.
ALTER TABLE connectors ADD COLUMN IF NOT EXISTS command TEXT NOT NULL DEFAULT '';
ALTER TABLE connectors ADD COLUMN IF NOT EXISTS args JSONB NOT NULL DEFAULT '[]';

-- secrets vault (C2): named, encrypted values referenced as {{secret:name}} + resolved server-side.
CREATE TABLE IF NOT EXISTS secrets (
    id         UUID PRIMARY KEY,
    org_id     UUID NOT NULL REFERENCES organizations(id),
    name       TEXT NOT NULL,
    kind       TEXT NOT NULL DEFAULT 'generic',
    value_enc  TEXT NOT NULL DEFAULT '',           -- AES-GCM(value); never returned to clients
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (org_id, name)
);

-- per-use audit: every {{secret:name}} resolution (hit or miss), who + when.
CREATE TABLE IF NOT EXISTS secret_access (
    id         BIGSERIAL PRIMARY KEY,
    secret_id  UUID,
    org_id     UUID,
    name       TEXT NOT NULL,
    agent_id   UUID,
    session_id UUID,
    found      BOOLEAN NOT NULL DEFAULT true,
    at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS secret_access_name_idx ON secret_access (org_id, name, at DESC);

-- OAuth connections: a provider authorized once; tokens encrypted, access minted/refreshed
-- on use and referenced as {{oauth:provider}}.
CREATE TABLE IF NOT EXISTS oauth_connections (
    id           UUID PRIMARY KEY,
    org_id       UUID NOT NULL REFERENCES organizations(id),
    provider     TEXT NOT NULL,
    access_enc   TEXT NOT NULL DEFAULT '',
    refresh_enc  TEXT NOT NULL DEFAULT '',
    expires_at   TIMESTAMPTZ,
    scope        TEXT NOT NULL DEFAULT '',
    connected_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (org_id, provider)
);

-- knowledge
CREATE TABLE IF NOT EXISTS knowledge_bases (
    id         UUID PRIMARY KEY,
    org_id     UUID NOT NULL REFERENCES organizations(id),
    name       TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS knowledge_docs (
    id         UUID PRIMARY KEY,
    kb_id      UUID NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
    title      TEXT NOT NULL,
    source     TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- markdown wiki: docs are files with a path (e.g. guides/setup.md) + full content
ALTER TABLE knowledge_docs ADD COLUMN IF NOT EXISTS path    TEXT NOT NULL DEFAULT '';
ALTER TABLE knowledge_docs ADD COLUMN IF NOT EXISTS content TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS knowledge_docs_kb_path ON knowledge_docs(kb_id, path) WHERE path <> '';

-- loop DAG (renamed from work)
ALTER TABLE IF EXISTS works RENAME TO loops;
ALTER TABLE IF EXISTS work_tasks RENAME TO loop_tasks;
CREATE TABLE IF NOT EXISTS loops (
    id         UUID PRIMARY KEY,
    org_id     UUID NOT NULL REFERENCES organizations(id),
    goal       TEXT NOT NULL,
    status     TEXT NOT NULL DEFAULT 'pending',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS loop_tasks (
    id         UUID PRIMARY KEY,
    work_id    UUID NOT NULL REFERENCES loops(id) ON DELETE CASCADE,
    agent_id   UUID REFERENCES agents(id),
    title      TEXT NOT NULL DEFAULT '',
    depends_on UUID[] NOT NULL DEFAULT '{}',
    status     TEXT NOT NULL DEFAULT 'pending',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- agents can record an outcome on their task (update_task tool)
ALTER TABLE loop_tasks ADD COLUMN IF NOT EXISTS result TEXT NOT NULL DEFAULT '';

-- per-pod worker auth tokens. Issued at launch, carry {loop_id}-{pod_id}, validated
-- on every worker request, soft-deleted (revoked_at) when the session ends.
CREATE TABLE IF NOT EXISTS worker_tokens (
    token      TEXT PRIMARY KEY,
    loop_id    TEXT NOT NULL,
    pod_id     TEXT NOT NULL,
    session_id TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    revoked_at TIMESTAMPTZ,
    expires_at TIMESTAMPTZ
);
ALTER TABLE worker_tokens ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS worker_tokens_session ON worker_tokens(session_id);

-- governance settings (one row per org)
CREATE TABLE IF NOT EXISTS org_settings (
    org_id      UUID PRIMARY KEY REFERENCES organizations(id),
    budget_usd  DOUBLE PRECISION NOT NULL DEFAULT 0,   -- 0 = unlimited
    gate_all    BOOLEAN NOT NULL DEFAULT false,         -- require human approval for every tool
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- permission mode + rules (Claude-Code-style tool gating)
ALTER TABLE org_settings ADD COLUMN IF NOT EXISTS permission_mode TEXT NOT NULL DEFAULT 'auto';
ALTER TABLE org_settings ADD COLUMN IF NOT EXISTS loop_prompt TEXT NOT NULL DEFAULT '';
ALTER TABLE org_settings ADD COLUMN IF NOT EXISTS max_workers INT NOT NULL DEFAULT 0; -- per-org concurrent sessions (0=unlimited)
ALTER TABLE org_settings ADD COLUMN IF NOT EXISTS max_loops   INT NOT NULL DEFAULT 0; -- per-org concurrent loops (0=unlimited)

-- system-wide concurrency caps (single row, all orgs). DB-configured, enforced at launch.
CREATE TABLE IF NOT EXISTS system_limits (
    id          INT PRIMARY KEY DEFAULT 1,
    max_workers INT NOT NULL DEFAULT 0,
    max_loops   INT NOT NULL DEFAULT 0
);
-- per-workspace LLM budget (enforced alongside the org budget; 0 = unlimited)
CREATE TABLE IF NOT EXISTS workspace_settings (
  workspace_id UUID PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
  budget_usd   DOUBLE PRECISION NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS permission_rules (
    id         UUID PRIMARY KEY,
    org_id     UUID NOT NULL REFERENCES organizations(id),
    effect     TEXT NOT NULL,   -- allow | deny | ask
    pattern    TEXT NOT NULL,   -- glob on tool name, e.g. conn_*, calc, *
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- link existing runtime tables into the AAOP hierarchy (nullable for back-compat)
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS org_id       UUID;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS agent_id     UUID;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS work_task_id UUID;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS trace_id     TEXT NOT NULL DEFAULT '';

-- feedback + evals (F): human signal on answers + golden-task LLM-judge scoring.
CREATE TABLE IF NOT EXISTS feedback (
    id         BIGSERIAL PRIMARY KEY,
    session_id UUID NOT NULL REFERENCES sessions(id),
    org_id     UUID,
    rating     INT NOT NULL,            -- +1 up / -1 down
    comment    TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS eval_cases (
    id         UUID PRIMARY KEY,
    org_id     UUID NOT NULL REFERENCES organizations(id),
    agent_id   UUID REFERENCES agents(id),
    task       TEXT NOT NULL,
    rubric     TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS eval_runs (
    id         UUID PRIMARY KEY,
    case_id    UUID NOT NULL REFERENCES eval_cases(id),
    session_id UUID NOT NULL REFERENCES sessions(id),
    score      INT,                     -- NULL until judged
    verdict    TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- triggers (T): autonomous launch sources — cron schedule or inbound webhook.
CREATE TABLE IF NOT EXISTS triggers (
    id            UUID PRIMARY KEY,
    org_id        UUID NOT NULL REFERENCES organizations(id),
    agent_id      UUID REFERENCES agents(id),
    name          TEXT NOT NULL,
    kind          TEXT NOT NULL,         -- 'cron' | 'webhook'
    spec          TEXT NOT NULL DEFAULT '', -- cron expr (cron); unused (webhook)
    task_template TEXT NOT NULL DEFAULT '', -- the task to run; {{body}} filled for webhooks
    secret        TEXT NOT NULL DEFAULT '', -- webhook path token
    enabled       BOOLEAN NOT NULL DEFAULT true,
    last_run      TIMESTAMPTZ,
    next_run      TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS triggers_due_idx ON triggers (next_run) WHERE kind='cron' AND enabled;

-- ── Workspace scoping ────────────────────────────────────────────────────────────────────
-- Every org-scoped resource gains a workspace_id (the isolation grain). org_id stays as the
-- denormalized tenant parent for rollups. Backfilled to the default workspace in store.New().
ALTER TABLE agents             ADD COLUMN IF NOT EXISTS workspace_id UUID REFERENCES workspaces(id);
ALTER TABLE agent_groups       ADD COLUMN IF NOT EXISTS workspace_id UUID REFERENCES workspaces(id);
ALTER TABLE skills             ADD COLUMN IF NOT EXISTS workspace_id UUID REFERENCES workspaces(id);
ALTER TABLE tools              ADD COLUMN IF NOT EXISTS workspace_id UUID REFERENCES workspaces(id);
ALTER TABLE connectors        ADD COLUMN IF NOT EXISTS workspace_id UUID REFERENCES workspaces(id);
ALTER TABLE secrets            ADD COLUMN IF NOT EXISTS workspace_id UUID REFERENCES workspaces(id);
ALTER TABLE secrets            ADD COLUMN IF NOT EXISTS verified_at TIMESTAMPTZ;  -- BYOK key last validated OK via a live ping
ALTER TABLE secret_access      ADD COLUMN IF NOT EXISTS workspace_id UUID;
ALTER TABLE oauth_connections  ADD COLUMN IF NOT EXISTS workspace_id UUID REFERENCES workspaces(id);
ALTER TABLE knowledge_bases    ADD COLUMN IF NOT EXISTS workspace_id UUID REFERENCES workspaces(id);
ALTER TABLE knowledge_bases    ADD COLUMN IF NOT EXISTS managed_by TEXT NOT NULL DEFAULT 'user'; -- 'user' | 'ai'
ALTER TABLE loops              ADD COLUMN IF NOT EXISTS workspace_id UUID REFERENCES workspaces(id);
ALTER TABLE org_settings       ADD COLUMN IF NOT EXISTS workspace_id UUID REFERENCES workspaces(id);
ALTER TABLE org_settings       ADD COLUMN IF NOT EXISTS ops_model    TEXT NOT NULL DEFAULT ''; -- tenant default model for planner/grader/eval ('' = platform default)
-- Tenant BYOK keys reuse the base secrets UNIQUE(org_id, name) (one key per org+name across all
-- rows); CreateOrgSecret upserts against it with workspace_id NULL. No extra index needed.
ALTER TABLE permission_rules   ADD COLUMN IF NOT EXISTS workspace_id UUID REFERENCES workspaces(id);
ALTER TABLE feedback           ADD COLUMN IF NOT EXISTS workspace_id UUID;
ALTER TABLE eval_cases         ADD COLUMN IF NOT EXISTS workspace_id UUID REFERENCES workspaces(id);
ALTER TABLE triggers           ADD COLUMN IF NOT EXISTS workspace_id UUID REFERENCES workspaces(id);
ALTER TABLE triggers           ADD COLUMN IF NOT EXISTS cursor       TEXT DEFAULT ''; -- connector poll-trigger dedupe cursor
ALTER TABLE sessions           ADD COLUMN IF NOT EXISTS workspace_id UUID;
-- org_settings was PK'd on org_id; per-workspace settings now key on workspace_id.
CREATE UNIQUE INDEX IF NOT EXISTS org_settings_ws_uq  ON org_settings (workspace_id) WHERE workspace_id IS NOT NULL;
-- workspace-keyed uniqueness (replaces the old org-keyed constraints for isolation)
CREATE UNIQUE INDEX IF NOT EXISTS secrets_ws_name_uq  ON secrets (workspace_id, name)      WHERE workspace_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS oauth_ws_prov_uq    ON oauth_connections (workspace_id, provider) WHERE workspace_id IS NOT NULL;

-- Per-agent reasoning effort ('' = provider default).
ALTER TABLE agents ADD COLUMN IF NOT EXISTS reasoning_effort TEXT NOT NULL DEFAULT '';

-- Subagents (delegate tool): a child session points at its parent; depth bounds recursion.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS parent_session_id UUID REFERENCES sessions(id);
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS depth INT NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS sessions_parent_idx ON sessions (parent_session_id) WHERE parent_session_id IS NOT NULL;
-- Delegate idempotency: a parent that re-runs the same delegate call (crash + resume) must get
-- the child it already started, never a second one.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS delegate_key TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS sessions_delegate_key_uq ON sessions (parent_session_id, delegate_key) WHERE delegate_key <> '';
