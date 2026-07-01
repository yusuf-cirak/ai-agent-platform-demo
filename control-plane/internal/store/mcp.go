package store

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
)

type MCPServer struct {
	ID        string `json:"id"`
	OrgID     string `json:"org_id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Transport string `json:"transport"`
	HasAuth   bool   `json:"has_auth"` // whether encrypted credentials are stored (never the secret)
}

// CreateMCPServer stores an MCP server; headers (e.g. Authorization) are encrypted at rest
// into auth_enc and never returned to clients.
func (s *Store) CreateMCPServer(ctx context.Context, orgID, name, url, transport string, headers map[string]string) (string, error) {
	if transport == "" {
		transport = "http"
	}
	authEnc := ""
	if len(headers) > 0 {
		blob, _ := json.Marshal(headers)
		enc, err := Encrypt(string(blob))
		if err != nil {
			return "", err
		}
		authEnc = enc
	}
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx,
		`INSERT INTO mcp_servers (id, org_id, name, url, transport, auth_enc) VALUES ($1,$2,$3,$4,$5,$6)`,
		id, orgID, name, url, transport, authEnc)
	return id, err
}

// MCPAuth decrypts an MCP server's stored headers (server-side ONLY — for the worker channel).
func (s *Store) MCPAuth(ctx context.Context, id string) (map[string]string, error) {
	var enc string
	if err := s.pool.QueryRow(ctx, `SELECT coalesce(auth_enc,'') FROM mcp_servers WHERE id=$1`, id).Scan(&enc); err != nil {
		return nil, err
	}
	if enc == "" {
		return map[string]string{}, nil
	}
	plain, err := Decrypt(enc)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	_ = json.Unmarshal([]byte(plain), &out)
	return out, nil
}

func (s *Store) ListMCPServers(ctx context.Context, orgID string) ([]MCPServer, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, org_id, name, url, transport, coalesce(auth_enc,'') <> '' FROM mcp_servers WHERE org_id=$1 ORDER BY created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MCPServer{}
	for rows.Next() {
		var m MCPServer
		if err := rows.Scan(&m.ID, &m.OrgID, &m.Name, &m.URL, &m.Transport, &m.HasAuth); err != nil {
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
