package store

import "context"

// priceUSDper1M is {input, output} USD per 1M tokens. Illustrative; keep in sync with
// api/dashboard.go. Used to enforce the org credit limit (= budget_usd) mid-flight.
var priceUSDper1M = map[string][2]float64{
	"gpt-4o-mini": {0.15, 0.60},
	"gemini":      {0.075, 0.30},
	"claude":      {3.0, 15.0},
	"groq-llama":  {0.59, 0.79},
}

func tokenCostUSD(model string, prompt, completion int) float64 {
	p, ok := priceUSDper1M[model]
	if !ok {
		p = [2]float64{1.0, 3.0}
	}
	return float64(prompt)/1e6*p[0] + float64(completion)/1e6*p[1]
}

// OrgSpendUSD totals the org's LLM cost from the event store (the credit meter).
func (s *Store) OrgSpendUSD(ctx context.Context, orgID string) (float64, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT coalesce((SELECT payload->>'model' FROM events WHERE session_id = s.id AND type = 'PlanCreated' LIMIT 1), ''),
		       coalesce(sum((e.payload->'usage'->>'prompt_tokens')::int) FILTER (WHERE e.type = 'StepCompleted'), 0),
		       coalesce(sum((e.payload->'usage'->>'completion_tokens')::int) FILTER (WHERE e.type = 'StepCompleted'), 0)
		  FROM sessions s
		  LEFT JOIN events e ON e.session_id = s.id
		 WHERE s.org_id = $1
		 GROUP BY s.id`, orgID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var total float64
	for rows.Next() {
		var model string
		var prompt, completion int
		if err := rows.Scan(&model, &prompt, &completion); err != nil {
			return 0, err
		}
		total += tokenCostUSD(model, prompt, completion)
	}
	return total, rows.Err()
}

// GetWorkspaceBudget returns a workspace's USD budget (0 = unlimited / no row).
func (s *Store) GetWorkspaceBudget(ctx context.Context, workspaceID string) (float64, error) {
	var b float64
	err := s.pool.QueryRow(ctx, `SELECT budget_usd FROM workspace_settings WHERE workspace_id=$1`, workspaceID).Scan(&b)
	if err != nil {
		return 0, nil // no row -> unlimited
	}
	return b, nil
}

// SetWorkspaceBudget upserts a workspace's USD budget.
func (s *Store) SetWorkspaceBudget(ctx context.Context, workspaceID string, usd float64) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO workspace_settings (workspace_id, budget_usd) VALUES ($1,$2)
		ON CONFLICT (workspace_id) DO UPDATE SET budget_usd=$2`, workspaceID, usd)
	return err
}

// WorkspaceSpendUSD totals this workspace's LLM cost from the event store (same math as
// OrgSpendUSD, filtered by workspace instead of org).
func (s *Store) WorkspaceSpendUSD(ctx context.Context, workspaceID string) (float64, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT coalesce((SELECT payload->>'model' FROM events WHERE session_id = s.id AND type = 'PlanCreated' LIMIT 1), ''),
		       coalesce(sum((e.payload->'usage'->>'prompt_tokens')::int) FILTER (WHERE e.type = 'StepCompleted'), 0),
		       coalesce(sum((e.payload->'usage'->>'completion_tokens')::int) FILTER (WHERE e.type = 'StepCompleted'), 0)
		  FROM sessions s
		  LEFT JOIN events e ON e.session_id = s.id
		 WHERE s.workspace_id = $1
		 GROUP BY s.id`, workspaceID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var total float64
	for rows.Next() {
		var model string
		var prompt, completion int
		if err := rows.Scan(&model, &prompt, &completion); err != nil {
			return 0, err
		}
		total += tokenCostUSD(model, prompt, completion)
	}
	return total, rows.Err()
}

// SuspendedSessions returns the org's resumable (suspended) session ids.
func (s *Store) SuspendedSessions(ctx context.Context, orgID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM sessions WHERE org_id=$1 AND status='suspended'`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
