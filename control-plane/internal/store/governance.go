package store

import "context"

type Settings struct {
	BudgetUSD float64 `json:"budget_usd"` // 0 = unlimited
	GateAll   bool    `json:"gate_all"`   // require approval for every tool
}

// GetSettings returns the org's governance settings (zero-value if unset).
func (s *Store) GetSettings(ctx context.Context, orgID string) (Settings, error) {
	var st Settings
	err := s.pool.QueryRow(ctx, `SELECT budget_usd, gate_all FROM org_settings WHERE org_id=$1`, orgID).
		Scan(&st.BudgetUSD, &st.GateAll)
	if err != nil {
		return Settings{}, nil // no row -> defaults (unlimited, no gate)
	}
	return st, nil
}

func (s *Store) SetSettings(ctx context.Context, orgID string, budget float64, gateAll bool) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO org_settings (org_id, budget_usd, gate_all, updated_at) VALUES ($1,$2,$3, now())
		ON CONFLICT (org_id) DO UPDATE SET budget_usd=$2, gate_all=$3, updated_at=now()`,
		orgID, budget, gateAll)
	return err
}
