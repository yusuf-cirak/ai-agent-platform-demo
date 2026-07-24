package store

import (
	"context"
	"strings"
)

// priceUSDper1M is {input, output} USD per 1M tokens — the SINGLE source of truth for both
// the budget meter (OrgSpendUSD/WorkspaceSpendUSD) and the display (api costUSD delegates
// here), so enforced spend always matches shown spend. BYOK/free models are 0: they run on
// the workspace's own free provider key, so they cost the platform nothing and shouldn't
// count against a USD budget.
var priceUSDper1M = map[string][2]float64{
	"gpt-4o-mini": {0.15, 0.60},
	"gpt-4o":      {2.5, 10.0},
	"gemini":      {0.075, 0.30},
	"claude":      {3.0, 15.0},
	"groq-llama":  {0.59, 0.79},
	"local":       {0, 0},
	// BYOK free providers (user's own key -> no platform cost):
	"groq-byok": {0, 0}, "gemini-byok": {0, 0}, "cerebras": {0, 0},
	"mistral": {0, 0}, "openrouter": {0, 0}, "pollinations": {0, 0},
	// Tier ALIASES (infra/litellm/config.yaml model_group_alias) — an agent can set model to one
	// of these, and it is what the budget meter prices by, so it MUST carry its target's price or
	// spend is undercounted and the budget cap never fires. Priced conservatively (>= the resolved
	// model) so enforcement is fail-safe.  ponytail: keep in sync with config.yaml model_group_alias;
	// the durable fix (record the real served model) removes this table's dependence on the alias.
	"smart": {3.0, 15.0},  // -> claude
	"cheap": {0.59, 0.79}, // -> groq-llama
	"fast":  {0.59, 0.79}, // -> groq-llama
	"auto":  {0.59, 0.79}, // cost-routed group {gemini,groq-llama,gpt-4o-mini}; price at the dearest as a ceiling
}

// TokenCostUSD prices a turn. Exact match first, then LONGEST-prefix match (so
// "claude-haiku-4-5" -> "claude", "gemini-byok" -> the byok entry not "gemini"), else a
// conservative default. Exported so the API's display path uses identical math.
func TokenCostUSD(model string, prompt, completion int) float64 {
	p, ok := priceUSDper1M[model]
	if !ok {
		best := ""
		for k := range priceUSDper1M {
			if strings.HasPrefix(model, k) && len(k) > len(best) {
				best = k
			}
		}
		if best != "" {
			p, ok = priceUSDper1M[best], true
		}
	}
	if !ok {
		p = [2]float64{1.0, 3.0}
	}
	return float64(prompt)/1e6*p[0] + float64(completion)/1e6*p[1]
}

// usageCostUSD prefers LiteLLM's real response_cost (accurate for ANY model, incl. ones not in
// the price table); it falls back to the token price table only when response_cost is absent (0).
func usageCostUSD(model string, prompt, completion int, responseCost float64) float64 {
	if responseCost > 0 {
		return responseCost
	}
	return TokenCostUSD(model, prompt, completion)
}

// OrgSpendUSD totals the org's LLM cost from the event store (the credit meter).
func (s *Store) OrgSpendUSD(ctx context.Context, orgID string) (float64, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT coalesce(
		           (SELECT payload->'usage'->>'served_model' FROM events WHERE session_id = s.id AND type = 'StepCompleted' AND coalesce(payload->'usage'->>'served_model','') <> '' LIMIT 1),
		           (SELECT payload->>'model' FROM events WHERE session_id = s.id AND type = 'PlanCreated' LIMIT 1), ''),
		       coalesce(sum((e.payload->'usage'->>'prompt_tokens')::int) FILTER (WHERE e.type = 'StepCompleted'), 0),
		       coalesce(sum((e.payload->'usage'->>'completion_tokens')::int) FILTER (WHERE e.type = 'StepCompleted'), 0),
		       coalesce(sum((e.payload->'usage'->>'response_cost')::float8) FILTER (WHERE e.type = 'StepCompleted'), 0)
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
		var respCost float64
		if err := rows.Scan(&model, &prompt, &completion, &respCost); err != nil {
			return 0, err
		}
		total += usageCostUSD(model, prompt, completion, respCost)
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
		SELECT coalesce(
		           (SELECT payload->'usage'->>'served_model' FROM events WHERE session_id = s.id AND type = 'StepCompleted' AND coalesce(payload->'usage'->>'served_model','') <> '' LIMIT 1),
		           (SELECT payload->>'model' FROM events WHERE session_id = s.id AND type = 'PlanCreated' LIMIT 1), ''),
		       coalesce(sum((e.payload->'usage'->>'prompt_tokens')::int) FILTER (WHERE e.type = 'StepCompleted'), 0),
		       coalesce(sum((e.payload->'usage'->>'completion_tokens')::int) FILTER (WHERE e.type = 'StepCompleted'), 0),
		       coalesce(sum((e.payload->'usage'->>'response_cost')::float8) FILTER (WHERE e.type = 'StepCompleted'), 0)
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
		var respCost float64
		if err := rows.Scan(&model, &prompt, &completion, &respCost); err != nil {
			return 0, err
		}
		total += usageCostUSD(model, prompt, completion, respCost)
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
