package store

import (
	"context"

	"github.com/google/uuid"
)

type Settings struct {
	BudgetUSD      float64 `json:"budget_usd"`      // 0 = unlimited
	GateAll        bool    `json:"gate_all"`        // legacy: require approval for every tool
	PermissionMode string  `json:"permission_mode"` // auto | ask | readonly | plan
}

type PermRule struct {
	ID      string `json:"id"`
	Effect  string `json:"effect"`  // allow | deny | ask
	Pattern string `json:"pattern"` // glob on tool name
}

// GetSettings returns the org's governance settings (zero-value if unset).
func (s *Store) GetSettings(ctx context.Context, orgID string) (Settings, error) {
	var st Settings
	err := s.pool.QueryRow(ctx, `SELECT budget_usd, gate_all, permission_mode FROM org_settings WHERE org_id=$1`, orgID).
		Scan(&st.BudgetUSD, &st.GateAll, &st.PermissionMode)
	if err != nil {
		return Settings{PermissionMode: "auto"}, nil // no row -> defaults
	}
	return st, nil
}

func (s *Store) SetSettings(ctx context.Context, orgID string, budget float64, gateAll bool, mode string) error {
	if mode == "" {
		mode = "auto"
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO org_settings (org_id, budget_usd, gate_all, permission_mode, updated_at) VALUES ($1,$2,$3,$4, now())
		ON CONFLICT (org_id) DO UPDATE SET budget_usd=$2, gate_all=$3, permission_mode=$4, updated_at=now()`,
		orgID, budget, gateAll, mode)
	return err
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

func (s *Store) DeleteRule(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM permission_rules WHERE id=$1`, id)
	return err
}
