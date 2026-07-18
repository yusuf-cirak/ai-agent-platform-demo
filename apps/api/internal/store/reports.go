package store

import (
	"context"
	"sort"
)

// sessionFact is one session's enriched usage row; agent + loop reports roll these up in Go
// so cost is computed per session (model known) and mixed-model totals price correctly.
type sessionFact struct {
	WorkID, AgentID, Agent, Model, Status, Day string
	Prompt, Completion, Tools                  int
}

func (s *Store) sessionFacts(ctx context.Context, orgID string) ([]sessionFact, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT coalesce(s.work_id,''), coalesce(s.agent_id::text,''), coalesce(a.name,'(agentless)'),
		       coalesce((SELECT payload->>'model' FROM events WHERE session_id=s.id AND type='PlanCreated' LIMIT 1),''),
		       s.status, to_char(s.created_at,'YYYY-MM-DD'),
		       coalesce(sum((e.payload->'usage'->>'prompt_tokens')::int) FILTER (WHERE e.type='StepCompleted'),0),
		       coalesce(sum((e.payload->'usage'->>'completion_tokens')::int) FILTER (WHERE e.type='StepCompleted'),0),
		       count(*) FILTER (WHERE e.type='ToolExecuted')
		  FROM sessions s
		  LEFT JOIN agents a ON a.id = s.agent_id
		  LEFT JOIN events e ON e.session_id = s.id
		 WHERE s.org_id = $1
		 GROUP BY s.id, a.name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []sessionFact{}
	for rows.Next() {
		var f sessionFact
		if err := rows.Scan(&f.WorkID, &f.AgentID, &f.Agent, &f.Model, &f.Status, &f.Day,
			&f.Prompt, &f.Completion, &f.Tools); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// --- per-agent report ---

type AgentReport struct {
	AgentID          string  `json:"agent_id"`
	Agent            string  `json:"agent"`
	Sessions         int     `json:"sessions"`
	Completed        int     `json:"completed"`
	Failed           int     `json:"failed"`
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	TotalTokens      int     `json:"total_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	ToolCalls        int     `json:"tool_calls"`
	AvgTokens        int     `json:"avg_tokens"`
	SuccessRate      float64 `json:"success_rate"`
}

func (s *Store) AgentReports(ctx context.Context, orgID string) ([]AgentReport, error) {
	facts, err := s.sessionFacts(ctx, orgID)
	if err != nil {
		return nil, err
	}
	by := map[string]*AgentReport{}
	order := []string{}
	for _, f := range facts {
		r := by[f.AgentID]
		if r == nil {
			r = &AgentReport{AgentID: f.AgentID, Agent: f.Agent}
			by[f.AgentID] = r
			order = append(order, f.AgentID)
		}
		r.Sessions++
		r.PromptTokens += f.Prompt
		r.CompletionTokens += f.Completion
		r.ToolCalls += f.Tools
		r.CostUSD += TokenCostUSD(f.Model, f.Prompt, f.Completion)
		switch f.Status {
		case "completed":
			r.Completed++
		case "failed":
			r.Failed++
		}
	}
	out := make([]AgentReport, 0, len(order))
	for _, id := range order {
		r := by[id]
		r.TotalTokens = r.PromptTokens + r.CompletionTokens
		if r.Sessions > 0 {
			r.AvgTokens = r.TotalTokens / r.Sessions
		}
		if done := r.Completed + r.Failed; done > 0 {
			r.SuccessRate = float64(r.Completed) / float64(done)
		}
		out = append(out, *r)
	}
	return out, nil
}

// --- per-loop report ---

type LoopReport struct {
	WorkID           string  `json:"work_id"`
	Goal             string  `json:"goal"`
	Status           string  `json:"status"`
	TasksTotal       int     `json:"tasks_total"`
	TasksDone        int     `json:"tasks_done"`
	Sessions         int     `json:"sessions"`
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	TotalTokens      int     `json:"total_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	Live             bool    `json:"live"`
}

func (s *Store) LoopReports(ctx context.Context, orgID string) ([]LoopReport, error) {
	// token sums per loop (sessions tie to a loop by work_id = loop id)
	facts, err := s.sessionFacts(ctx, orgID)
	if err != nil {
		return nil, err
	}
	tok := map[string]*LoopReport{}
	for _, f := range facts {
		if f.WorkID == "" {
			continue
		}
		r := tok[f.WorkID]
		if r == nil {
			r = &LoopReport{}
			tok[f.WorkID] = r
		}
		r.Sessions++
		r.PromptTokens += f.Prompt
		r.CompletionTokens += f.Completion
		r.CostUSD += TokenCostUSD(f.Model, f.Prompt, f.Completion)
		if f.Status == "running" || f.Status == "pending" {
			r.Live = true
		}
	}
	// loop metadata + task counts
	rows, err := s.pool.Query(ctx, `
		SELECT l.id, l.goal, l.status,
		       count(t.id), count(t.id) FILTER (WHERE t.status='done')
		  FROM loops l LEFT JOIN loop_tasks t ON t.work_id = l.id
		 WHERE l.org_id = $1
		 GROUP BY l.id ORDER BY l.created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LoopReport{}
	for rows.Next() {
		var r LoopReport
		if err := rows.Scan(&r.WorkID, &r.Goal, &r.Status, &r.TasksTotal, &r.TasksDone); err != nil {
			return nil, err
		}
		if t := tok[r.WorkID]; t != nil {
			r.Sessions, r.PromptTokens, r.CompletionTokens, r.CostUSD = t.Sessions, t.PromptTokens, t.CompletionTokens, t.CostUSD
			r.Live = t.Live
		}
		r.TotalTokens = r.PromptTokens + r.CompletionTokens
		if r.Status == "running" {
			r.Live = true
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LoopTask is a per-task usage row for the loop drill-down.
type LoopTask struct {
	Task             string  `json:"task"`
	Agent            string  `json:"agent"`
	Status           string  `json:"status"`
	SessionID        string  `json:"session_id"`
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	CostUSD          float64 `json:"cost_usd"`
}

func (s *Store) LoopDetail(ctx context.Context, workID string) ([]LoopTask, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t.title, coalesce(a.name,''), t.status, coalesce(se.id::text,''),
		       coalesce((SELECT payload->>'model' FROM events WHERE session_id=se.id AND type='PlanCreated' LIMIT 1),''),
		       coalesce(sum((e.payload->'usage'->>'prompt_tokens')::int) FILTER (WHERE e.type='StepCompleted'),0),
		       coalesce(sum((e.payload->'usage'->>'completion_tokens')::int) FILTER (WHERE e.type='StepCompleted'),0)
		  FROM loop_tasks t
		  LEFT JOIN agents a ON a.id = t.agent_id
		  LEFT JOIN sessions se ON se.work_task_id = t.id
		  LEFT JOIN events e ON e.session_id = se.id
		 WHERE t.work_id = $1
		 GROUP BY t.id, a.name, se.id ORDER BY t.created_at`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LoopTask{}
	for rows.Next() {
		var t LoopTask
		var model string
		if err := rows.Scan(&t.Task, &t.Agent, &t.Status, &t.SessionID, &model, &t.PromptTokens, &t.CompletionTokens); err != nil {
			return nil, err
		}
		t.CostUSD = TokenCostUSD(model, t.PromptTokens, t.CompletionTokens)
		out = append(out, t)
	}
	return out, rows.Err()
}

// --- token/cost timeseries ---

type DayPoint struct {
	Date        string  `json:"date"`
	Sessions    int     `json:"sessions"`
	TotalTokens int     `json:"total_tokens"`
	CostUSD     float64 `json:"cost_usd"`
}

func (s *Store) TokenTimeseries(ctx context.Context, orgID string, days int) ([]DayPoint, error) {
	if days <= 0 {
		days = 14
	}
	facts, err := s.sessionFacts(ctx, orgID)
	if err != nil {
		return nil, err
	}
	by := map[string]*DayPoint{}
	for _, f := range facts {
		p := by[f.Day]
		if p == nil {
			p = &DayPoint{Date: f.Day}
			by[f.Day] = p
		}
		p.Sessions++
		p.TotalTokens += f.Prompt + f.Completion
		p.CostUSD += TokenCostUSD(f.Model, f.Prompt, f.Completion)
	}
	// last `days` dates present, ascending
	dates := make([]string, 0, len(by))
	for d := range by {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	if len(dates) > days {
		dates = dates[len(dates)-days:]
	}
	out := make([]DayPoint, 0, len(dates))
	for _, d := range dates {
		out = append(out, *by[d])
	}
	return out, nil
}
