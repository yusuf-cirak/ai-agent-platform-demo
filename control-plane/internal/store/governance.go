package store

import (
	"context"

	"github.com/google/uuid"
)

type Settings struct {
	BudgetUSD      float64 `json:"budget_usd"`      // 0 = unlimited
	GateAll        bool    `json:"gate_all"`        // legacy: require approval for every tool
	PermissionMode string  `json:"permission_mode"` // auto | ask | readonly | plan
	LoopPrompt     string  `json:"loop_prompt"`     // base loop system prompt (injected per container)
	MaxWorkers     int     `json:"max_workers"`     // max concurrent running sessions for this org (0 = unlimited)
	MaxLoops       int     `json:"max_loops"`       // max concurrent running loops for this org (0 = unlimited)
	OpsModel       string  `json:"ops_model"`       // tenant default model for planner/grader/eval ("" = platform default)
}

// DefaultLoopPrompt (Ralph-loop style) is the system-wide base loop prompt used
// when the org hasn't customized it.
const DefaultLoopPrompt = "You are running as part of an autonomous loop. Work " +
	"persistently toward the goal: break it down, use your tools step by step, verify " +
	"your work, and call update_task when the task is done (or report a blocker). Do not " +
	"stop until the task is complete or you are genuinely blocked. If you have a shell, the " +
	"`aap` platform CLI is available (aap kb search \"q\", aap task update --status, aap context)."

func (st Settings) EffectiveLoopPrompt() string {
	if st.LoopPrompt == "" {
		return DefaultLoopPrompt
	}
	return st.LoopPrompt
}

type PermRule struct {
	ID      string `json:"id"`
	Effect  string `json:"effect"`  // allow | deny | ask
	Pattern string `json:"pattern"` // glob on tool name
}

// GetSettings returns the org's governance settings (zero-value if unset).
func (s *Store) GetSettings(ctx context.Context, orgID string) (Settings, error) {
	var st Settings
	err := s.pool.QueryRow(ctx, `SELECT budget_usd, gate_all, permission_mode, loop_prompt,
		coalesce(max_workers,0), coalesce(max_loops,0), coalesce(ops_model,'') FROM org_settings WHERE org_id=$1`, orgID).
		Scan(&st.BudgetUSD, &st.GateAll, &st.PermissionMode, &st.LoopPrompt, &st.MaxWorkers, &st.MaxLoops, &st.OpsModel)
	if err != nil {
		return Settings{PermissionMode: "auto"}, nil // no row -> defaults
	}
	return st, nil
}

func (s *Store) SetSettings(ctx context.Context, orgID string, budget float64, gateAll bool, mode, loopPrompt string, maxWorkers, maxLoops int, opsModel string) error {
	if mode == "" {
		mode = "auto"
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO org_settings (org_id, budget_usd, gate_all, permission_mode, loop_prompt, max_workers, max_loops, ops_model, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8, now())
		ON CONFLICT (org_id) DO UPDATE SET budget_usd=$2, gate_all=$3, permission_mode=$4, loop_prompt=$5,
			max_workers=$6, max_loops=$7, ops_model=$8, updated_at=now()`,
		orgID, budget, gateAll, mode, loopPrompt, maxWorkers, maxLoops, opsModel)
	return err
}

// --- concurrency limits (per-org + system-wide), DB-configured, enforced at launch ---

// SystemLimits caps concurrency across ALL orgs (0 = unlimited). Single row, id=1.
type SystemLimits struct {
	MaxWorkers int `json:"max_workers"`
	MaxLoops   int `json:"max_loops"`
}

func (s *Store) GetSystemLimits(ctx context.Context) (SystemLimits, error) {
	var l SystemLimits
	err := s.pool.QueryRow(ctx, `SELECT coalesce(max_workers,0), coalesce(max_loops,0) FROM system_limits WHERE id=1`).
		Scan(&l.MaxWorkers, &l.MaxLoops)
	if err != nil {
		return SystemLimits{}, nil // no row -> unlimited
	}
	return l, nil
}

func (s *Store) SetSystemLimits(ctx context.Context, maxWorkers, maxLoops int) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO system_limits (id, max_workers, max_loops) VALUES (1,$1,$2)
		ON CONFLICT (id) DO UPDATE SET max_workers=$1, max_loops=$2`, maxWorkers, maxLoops)
	return err
}

// OrgActiveSessions / ActiveSessions count sessions that occupy a worker (pending|running).
func (s *Store) OrgActiveSessions(ctx context.Context, orgID string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE org_id=$1 AND status IN ('pending','running')`, orgID).Scan(&n)
	return n, err
}

func (s *Store) ActiveSessions(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE status IN ('pending','running')`).Scan(&n)
	return n, err
}

// OrgActiveLoops / ActiveLoops count loops currently running.
func (s *Store) OrgActiveLoops(ctx context.Context, orgID string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM loops WHERE org_id=$1 AND status='running'`, orgID).Scan(&n)
	return n, err
}

func (s *Store) ActiveLoops(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM loops WHERE status='running'`).Scan(&n)
	return n, err
}

// EffectiveMode bridges the legacy gate_all toggle to a mode.
func (st Settings) EffectiveMode() string {
	if st.PermissionMode == "auto" && st.GateAll {
		return "ask"
	}
	if st.PermissionMode == "" {
		return "auto"
	}
	return st.PermissionMode
}

func (s *Store) ListRules(ctx context.Context, orgID string) ([]PermRule, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, effect, pattern FROM permission_rules WHERE org_id=$1 ORDER BY created_at`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PermRule{}
	for rows.Next() {
		var r PermRule
		if err := rows.Scan(&r.ID, &r.Effect, &r.Pattern); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) CreateRule(ctx context.Context, orgID, effect, pattern string) (string, error) {
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx, `INSERT INTO permission_rules (id, org_id, effect, pattern) VALUES ($1,$2,$3,$4)`,
		id, orgID, effect, pattern)
	return id, err
}

// DeleteRule removes a permission rule by id, scoped to the caller's org. Returns
// (false, nil) if the id doesn't exist or belongs to another org.
func (s *Store) DeleteRule(ctx context.Context, id, orgID string) (bool, error) {
	ct, err := s.pool.Exec(ctx, `DELETE FROM permission_rules WHERE id=$1 AND org_id=$2`, id, orgID)
	return ct.RowsAffected() > 0, err
}
