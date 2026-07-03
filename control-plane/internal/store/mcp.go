package store

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
)

type MCPServer struct {
	ID        string   `json:"id"`
	OrgID     string   `json:"org_id"`
	Name      string   `json:"name"`
	URL       string   `json:"url"`
	Transport string   `json:"transport"`
	Command   string   `json:"command"` // stdio: executable the worker spawns
	Args      []string `json:"args"`    // stdio: its argv
	HasAuth   bool     `json:"has_auth"` // whether encrypted credentials are stored (never the secret)
}

// mcpAuthBlob is what auth_enc encrypts: headers (http/sse) + env (stdio). Values may hold
// {{secret:name}} / {{oauth:provider}} refs, resolved+audited at GetAgent time.
type mcpAuthBlob struct {
	Headers map[string]string `json:"headers,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// CreateMCPServer stores an MCP server; headers/env (e.g. Authorization, API tokens) are
// encrypted at rest into auth_enc and never returned to clients.
func (s *Store) CreateMCPServer(ctx context.Context, orgID, name, url, transport string, headers, env map[string]string, command string, args []string) (string, error) {
	if transport == "" {
		transport = "http"
	}
	authEnc := ""
	if len(headers) > 0 || len(env) > 0 {
		blob, _ := json.Marshal(mcpAuthBlob{Headers: headers, Env: env})
		enc, err := Encrypt(string(blob))
		if err != nil {
			return "", err
		}
		authEnc = enc
	}
	if args == nil {
		args = []string{}
	}
	argsJSON, _ := json.Marshal(args)
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx,
		`INSERT INTO mcp_servers (id, org_id, workspace_id, name, url, transport, auth_enc, command, args) VALUES ($1,(SELECT org_id FROM workspaces WHERE id=$2),$2,$3,$4,$5,$6,$7,$8)`,
		id, orgID, name, url, transport, authEnc, command, argsJSON)
	return id, err
}

// MCPAuth decrypts an MCP server's stored headers + env (server-side ONLY — for the worker
// channel). Legacy rows encrypted a flat header map; both shapes are handled.
func (s *Store) MCPAuth(ctx context.Context, id string) (headers, env map[string]string, err error) {
	headers, env = map[string]string{}, map[string]string{}
	var enc string
	if err = s.pool.QueryRow(ctx, `SELECT coalesce(auth_enc,'') FROM mcp_servers WHERE id=$1`, id).Scan(&enc); err != nil {
		return nil, nil, err
	}
	if enc == "" {
		return headers, env, nil
	}
	plain, err := Decrypt(enc)
	if err != nil {
		return nil, nil, err
	}
	var blob mcpAuthBlob
	if json.Unmarshal([]byte(plain), &blob) == nil && (blob.Headers != nil || blob.Env != nil) {
		if blob.Headers != nil {
			headers = blob.Headers
		}
		if blob.Env != nil {
			env = blob.Env
		}
		return headers, env, nil
	}
	_ = json.Unmarshal([]byte(plain), &headers) // legacy: flat header map
	return headers, env, nil
}

func (s *Store) ListMCPServers(ctx context.Context, orgID string) ([]MCPServer, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, org_id, name, url, transport, coalesce(command,''), coalesce(args,'[]'), coalesce(auth_enc,'') <> '' FROM mcp_servers WHERE workspace_id=$1 ORDER BY created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MCPServer{}
	for rows.Next() {
		var m MCPServer
		var argsRaw []byte
		if err := rows.Scan(&m.ID, &m.OrgID, &m.Name, &m.URL, &m.Transport, &m.Command, &argsRaw, &m.HasAuth); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(argsRaw, &m.Args)
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetAgentMCP replaces the agent's MCP-server bindings.
func (s *Store) SetAgentMCP(ctx context.Context, agentID string, mcpIDs []string) error {
	return s.replaceBindings(ctx, agentID, "agent_mcp_servers", "mcp_id", mcpIDs, true)
}
