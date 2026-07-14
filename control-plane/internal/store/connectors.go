package store

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
)

type Connector struct {
	ID        string   `json:"id"`
	OrgID     string   `json:"org_id"`
	Name      string   `json:"name"`
	URL       string   `json:"url"`
	Transport string   `json:"transport"`
	Command   string   `json:"command"` // stdio: executable the worker spawns
	Args      []string `json:"args"`    // stdio: its argv
	HasAuth   bool     `json:"has_auth"` // whether encrypted credentials are stored (never the secret)
}

// connectorAuthBlob is what auth_enc encrypts: headers (http/sse) + env (stdio). Values may hold
// {{secret:name}} / {{oauth:provider}} refs, resolved+audited at GetAgent time.
type connectorAuthBlob struct {
	Headers map[string]string `json:"headers,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// CreateConnector stores an MCP server; headers/env (e.g. Authorization, API tokens) are
// encrypted at rest into auth_enc and never returned to clients.
func (s *Store) CreateConnector(ctx context.Context, orgID, name, url, transport string, headers, env map[string]string, command string, args []string) (string, error) {
	if transport == "" {
		transport = "http"
	}
	authEnc := ""
	if len(headers) > 0 || len(env) > 0 {
		blob, _ := json.Marshal(connectorAuthBlob{Headers: headers, Env: env})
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
		`INSERT INTO connectors (id, org_id, workspace_id, name, url, transport, auth_enc, command, args) VALUES ($1,(SELECT org_id FROM workspaces WHERE id=$2),$2,$3,$4,$5,$6,$7,$8)`,
		id, orgID, name, url, transport, authEnc, command, argsJSON)
	return id, err
}

// ConnectorAuth decrypts an MCP server's stored headers + env (server-side ONLY — for the worker
// channel). Legacy rows encrypted a flat header map; both shapes are handled.
func (s *Store) ConnectorAuth(ctx context.Context, id string) (headers, env map[string]string, err error) {
	headers, env = map[string]string{}, map[string]string{}
	var enc string
	if err = s.pool.QueryRow(ctx, `SELECT coalesce(auth_enc,'') FROM connectors WHERE id=$1`, id).Scan(&enc); err != nil {
		return nil, nil, err
	}
	if enc == "" {
		return headers, env, nil
	}
	plain, err := Decrypt(enc)
	if err != nil {
		return nil, nil, err
	}
	var blob connectorAuthBlob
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

func (s *Store) ListConnectors(ctx context.Context, orgID string) ([]Connector, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, org_id, name, url, transport, coalesce(command,''), coalesce(args,'[]'), coalesce(auth_enc,'') <> '' FROM connectors WHERE workspace_id=$1 ORDER BY created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Connector{}
	for rows.Next() {
		var m Connector
		var argsRaw []byte
		if err := rows.Scan(&m.ID, &m.OrgID, &m.Name, &m.URL, &m.Transport, &m.Command, &argsRaw, &m.HasAuth); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(argsRaw, &m.Args)
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetAgentConnectors replaces the agent's MCP-server bindings.
func (s *Store) SetAgentConnectors(ctx context.Context, agentID string, connectorIDs []string) error {
	return s.replaceBindings(ctx, agentID, "agent_connectors", "connector_id", connectorIDs, true)
}
