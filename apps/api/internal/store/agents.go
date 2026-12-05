package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Agent is a configuration row — the thing users build in the UI. It becomes a
// running process (worker pod) only when a session starts.
type ConnectorRef struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	URL       string   `json:"url"`
	Transport string   `json:"transport"`
	Command   string   `json:"command"`
	Args      []string `json:"args"`
}

type Agent struct {
	ID           string   `json:"id"`
	OrgID        string   `json:"org_id"`
	WorkspaceID  string   `json:"workspace_id"`
	Name         string   `json:"name"`
	SystemPrompt string   `json:"system_prompt"`
	Model        string   `json:"model"`
	ReasoningEffort string `json:"reasoning_effort"` // "" (provider default) | minimal | low | medium | high
	Color        string   `json:"color"`        // avatar bg (hex)
	Icon         string   `json:"icon"`         // optional emoji
	Soul         string   `json:"soul"`         // optional personality, folded into the prompt
	GroupID      string   `json:"group_id"`     // optional agent_groups.id ("" = ungrouped)
	GroupName    string   `json:"group_name"`   // resolved (display)
	GroupColor   string   `json:"group_color"`  // resolved (display)
	Tools        []string `json:"tools"`       // bound built-in/tool keys
	Knowledge    []string `json:"knowledge"`   // bound knowledge_base ids
	Connectors   []ConnectorRef   `json:"connectors"` // bound connectors (resolved)
	Skills       []SkillRef `json:"skills"`      // bound skills (resolved: prompt + scripts)
}

// AgentInput carries the editable fields for create/update.
type AgentInput struct {
	Name, SystemPrompt, Model, Color, Icon, Soul, GroupID, ReasoningEffort string
}

func (s *Store) CreateAgent(ctx context.Context, orgID string, in AgentInput) (string, error) {
	// model is optional; empty -> the runtime fills the platform default (GetAgent).
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx,
		`INSERT INTO agents (id, org_id, workspace_id, name, system_prompt, model, color, icon, soul, group_id, reasoning_effort)
		 VALUES ($1,(SELECT org_id FROM workspaces WHERE id=$2),$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		id, orgID, in.Name, in.SystemPrompt, in.Model, in.Color, in.Icon, in.Soul, nullUUID(in.GroupID), in.ReasoningEffort)
	return id, err
}

// CreateChatAgent creates a hidden per-chat ephemeral agent (kind='chat', excluded from
// ListAgents) so a chat's skills/knowledge/model attach via the normal agent-binding path
// (GetAgent + skills materialization + kb) with zero worker change. Caller then binds
// SetAgentSkills / SetAgentKnowledge.
func (s *Store) CreateChatAgent(ctx context.Context, scope, model string) (string, error) {
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx,
		`INSERT INTO agents (id, org_id, workspace_id, name, model, kind)
		 VALUES ($1,(SELECT org_id FROM workspaces WHERE id=$2),$2,'Chat',$3,'chat')`,
		id, scope, model)
	return id, err
}

// DeleteStaleChatAgents removes hidden per-chat agents (kind='chat') nothing needs any more:
// older than ttl, and without a session that is still live (pending / running / suspended —
// a resume loads the agent) or that ended within ttl. Rows that reference an agent without
// ON DELETE CASCADE (loop tasks, eval cases, triggers) also keep it. Bindings cascade; the
// sessions, their events and any knowledge base the agent wrote stay.
func (s *Store) DeleteStaleChatAgents(ctx context.Context, ttl time.Duration) (int64, error) {
	ct, err := s.pool.Exec(ctx,
		`DELETE FROM agents a
		  WHERE a.kind = 'chat' AND a.created_at < now() - make_interval(secs => $1)
		    AND NOT EXISTS (SELECT 1 FROM sessions s WHERE s.agent_id = a.id
		                     AND (s.status NOT IN ('completed','failed','cancelled')
		                          OR COALESCE(s.ended_at, now()) > now() - make_interval(secs => $1)))
		    AND NOT EXISTS (SELECT 1 FROM loop_tasks t WHERE t.agent_id = a.id)
		    AND NOT EXISTS (SELECT 1 FROM eval_cases c WHERE c.agent_id = a.id)
		    AND NOT EXISTS (SELECT 1 FROM triggers  g WHERE g.agent_id = a.id)`, ttl.Seconds())
	return ct.RowsAffected(), err
}

// nullUUID returns nil for "" so an empty group_id stores as SQL NULL (ungrouped).
func nullUUID(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Store) ListAgents(ctx context.Context, orgID string) ([]Agent, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT a.id, a.org_id, a.name, a.system_prompt, a.model, a.color, a.icon, a.soul,
		        COALESCE(a.group_id::text,''), COALESCE(g.name,''), COALESCE(g.color,''), a.reasoning_effort
		   FROM agents a LEFT JOIN agent_groups g ON g.id = a.group_id
		  WHERE a.workspace_id=$1 AND COALESCE(a.kind,'user')='user' ORDER BY a.created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Agent
	for rows.Next() {
		var a Agent
		if err := rows.Scan(&a.ID, &a.OrgID, &a.Name, &a.SystemPrompt, &a.Model,
			&a.Color, &a.Icon, &a.Soul, &a.GroupID, &a.GroupName, &a.GroupColor, &a.ReasoningEffort); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAgent returns the agent plus its tool/knowledge bindings (what the worker loads).
func (s *Store) GetAgent(ctx context.Context, id string) (*Agent, error) {
	a := &Agent{}
	err := s.pool.QueryRow(ctx,
		`SELECT a.id, a.org_id, COALESCE(a.workspace_id::text,''), a.name, a.system_prompt, a.model, a.color, a.icon, a.soul,
		        COALESCE(a.group_id::text,''), COALESCE(g.name,''), COALESCE(g.color,''), a.reasoning_effort
		   FROM agents a LEFT JOIN agent_groups g ON g.id = a.group_id WHERE a.id=$1`, id).
		Scan(&a.ID, &a.OrgID, &a.WorkspaceID, &a.Name, &a.SystemPrompt, &a.Model,
			&a.Color, &a.Icon, &a.Soul, &a.GroupID, &a.GroupName, &a.GroupColor, &a.ReasoningEffort)
	if err != nil {
		return nil, err
	}
	a.Tools, err = s.scanStrings(ctx, `SELECT tool_key FROM agent_tools WHERE agent_id=$1 ORDER BY tool_key`, id)
	if err != nil {
		return nil, err
	}
	a.Knowledge, err = s.scanStrings(ctx, `SELECT kb_id::text FROM agent_knowledge WHERE agent_id=$1`, id)
	if err != nil {
		return nil, err
	}
	mrows, err := s.pool.Query(ctx,
		`SELECT m.id::text, m.name, m.url, m.transport, coalesce(m.command,''), coalesce(m.args,'[]') FROM agent_connectors am
		   JOIN connectors m ON m.id = am.connector_id WHERE am.agent_id=$1`, id)
	if err != nil {
		return nil, err
	}
	defer mrows.Close()
	a.Connectors = []ConnectorRef{}
	for mrows.Next() {
		var m ConnectorRef
		var argsRaw []byte
		if err := mrows.Scan(&m.ID, &m.Name, &m.URL, &m.Transport, &m.Command, &argsRaw); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(argsRaw, &m.Args)
		a.Connectors = append(a.Connectors, m)
	}
	a.Skills, err = s.agentSkills(ctx, id)
	if err != nil {
		return nil, err
	}
	return a, nil
}

func (s *Store) UpdateAgent(ctx context.Context, id string, in AgentInput) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE agents SET name=$2, system_prompt=$3, model=$4, color=$5, icon=$6, soul=$7, group_id=$8, reasoning_effort=$9 WHERE id=$1`,
		id, in.Name, in.SystemPrompt, in.Model, in.Color, in.Icon, in.Soul, nullUUID(in.GroupID), in.ReasoningEffort)
	return err
}

func (s *Store) DeleteAgent(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM agents WHERE id=$1`, id)
	return err
}

// SetAgentTools / SetAgentKnowledge replace the binding set (simplest semantics).
func (s *Store) SetAgentTools(ctx context.Context, agentID string, toolKeys []string) error {
	return s.replaceBindings(ctx, agentID, "agent_tools", "tool_key", toolKeys, false)
}
func (s *Store) SetAgentKnowledge(ctx context.Context, agentID string, kbIDs []string) error {
	return s.replaceBindings(ctx, agentID, "agent_knowledge", "kb_id", kbIDs, true)
}

func (s *Store) replaceBindings(ctx context.Context, agentID, table, col string, vals []string, isUUID bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE agent_id=$1", agentID); err != nil {
		return err
	}
	for _, v := range vals {
		if v == "" {
			continue
		}
		q := "INSERT INTO " + table + " (agent_id, " + col + ") VALUES ($1,$2)"
		if isUUID {
			q = "INSERT INTO " + table + " (agent_id, " + col + ") VALUES ($1,$2::uuid)"
		}
		if _, err := tx.Exec(ctx, q, agentID, v); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) scanStrings(ctx context.Context, q string, args ...any) ([]string, error) {
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
