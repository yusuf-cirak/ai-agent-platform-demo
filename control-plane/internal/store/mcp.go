package store

import (
	"context"

	"github.com/google/uuid"
)

type MCPServer struct {
	ID        string `json:"id"`
	OrgID     string `json:"org_id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Transport string `json:"transport"`
}

func (s *Store) CreateMCPServer(ctx context.Context, orgID, name, url, transport string) (string, error) {
	if transport == "" {
		transport = "http"
	}
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx,
		`INSERT INTO mcp_servers (id, org_id, name, url, transport) VALUES ($1,$2,$3,$4,$5)`,
		id, orgID, name, url, transport)
	return id, err
}

func (s *Store) ListMCPServers(ctx context.Context, orgID string) ([]MCPServer, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, org_id, name, url, transport FROM mcp_servers WHERE org_id=$1 ORDER BY created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MCPServer{}
	for rows.Next() {
		var m MCPServer
		if err := rows.Scan(&m.ID, &m.OrgID, &m.Name, &m.URL, &m.Transport); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetAgentMCP replaces the agent's MCP-server bindings.
func (s *Store) SetAgentMCP(ctx context.Context, agentID string, mcpIDs []string) error {
	return s.replaceBindings(ctx, agentID, "agent_mcp_servers", "mcp_id", mcpIDs, true)
}
