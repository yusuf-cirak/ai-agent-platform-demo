package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
)

// OAuthProvider is the standard OAuth2 authorization-code config for a provider. client_id/
// secret come from env (OAUTH_<PROVIDER>_CLIENT_ID / _CLIENT_SECRET).
type OAuthProvider struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Icon     string `json:"icon"`
	AuthURL  string `json:"-"`
	TokenURL string `json:"-"`
	Scope    string `json:"scope"`
}

var OAuthProviders = map[string]OAuthProvider{
	"github": {"github", "GitHub", "🐙", "https://github.com/login/oauth/authorize", "https://github.com/login/oauth/access_token", "repo read:org read:user"},
	"gitlab": {"gitlab", "GitLab", "🦊", "https://gitlab.com/oauth/authorize", "https://gitlab.com/oauth/token", "api"},
	"google": {"google", "Google", "🔗", "https://accounts.google.com/o/oauth2/v2/auth", "https://oauth2.googleapis.com/token", "https://www.googleapis.com/auth/drive.readonly"},
}

func oauthClientID(p string) string     { return os.Getenv("OAUTH_" + strings.ToUpper(p) + "_CLIENT_ID") }
func oauthClientSecret(p string) string { return os.Getenv("OAUTH_" + strings.ToUpper(p) + "_CLIENT_SECRET") }

// OAuthBaseURL is where this control plane is reachable for the callback.
func OAuthBaseURL() string {
	if b := os.Getenv("PUBLIC_BASE_URL"); b != "" {
		return strings.TrimRight(b, "/")
	}
	return "http://localhost:8080"
}

// AuthorizeURL builds the provider's consent URL for a state.
func AuthorizeURL(provider, state string) (string, error) {
	p, ok := OAuthProviders[provider]
	if !ok {
		return "", errors.New("unknown provider")
	}
	if oauthClientID(provider) == "" {
		return "", errors.New("provider not configured (set OAUTH_" + strings.ToUpper(provider) + "_CLIENT_ID/_SECRET)")
	}
	q := url.Values{
		"client_id":     {oauthClientID(provider)},
		"redirect_uri":  {OAuthBaseURL() + "/oauth/" + provider + "/callback"},
		"scope":         {p.Scope},
		"state":         {state},
		"response_type": {"code"},
		"access_type":   {"offline"}, // google: request a refresh token
	}
	return p.AuthURL + "?" + q.Encode(), nil
}

type tokenResp struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
	Error        string `json:"error"`
}

func postToken(ctx context.Context, provider string, form url.Values) (tokenResp, error) {
	p := OAuthProviders[provider]
	form.Set("client_id", oauthClientID(provider))
	form.Set("client_secret", oauthClientSecret(provider))
	req, _ := http.NewRequestWithContext(ctx, "POST", p.TokenURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json") // github returns form-encoded unless asked for json
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return tokenResp{}, err
	}
	defer resp.Body.Close()
	var t tokenResp
	if err := json.NewDecoder(resp.Body).Decode(&t); err != nil {
		return tokenResp{}, err
	}
	if t.Error != "" || t.AccessToken == "" {
		return tokenResp{}, errors.New("token exchange failed: " + t.Error)
	}
	return t, nil
}

// ExchangeAndStore trades an authorization code for tokens and stores them (encrypted).
func (s *Store) ExchangeAndStore(ctx context.Context, orgID, provider, code string) error {
	t, err := postToken(ctx, provider, url.Values{
		"grant_type":   {"authorization_code"},
		"code":         {code},
		"redirect_uri": {OAuthBaseURL() + "/oauth/" + provider + "/callback"},
	})
	if err != nil {
		return err
	}
	return s.saveTokens(ctx, orgID, provider, t)
}

func (s *Store) saveTokens(ctx context.Context, orgID, provider string, t tokenResp) error {
	accEnc, _ := Encrypt(t.AccessToken)
	refEnc, _ := Encrypt(t.RefreshToken)
	var exp any
	if t.ExpiresIn > 0 {
		exp = time.Now().Add(time.Duration(t.ExpiresIn) * time.Second)
	}
	scope := t.Scope
	if scope == "" {
		scope = OAuthProviders[provider].Scope
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO oauth_connections (id, org_id, workspace_id, provider, access_enc, refresh_enc, expires_at, scope)
		VALUES ($1,(SELECT org_id FROM workspaces WHERE id=$2),$2,$3,$4,$5,$6,$7)
		ON CONFLICT (workspace_id, provider) WHERE workspace_id IS NOT NULL DO UPDATE SET access_enc=$4,
			refresh_enc=CASE WHEN $5<>'' THEN $5 ELSE oauth_connections.refresh_enc END,
			expires_at=$6, scope=$7, connected_at=now()`,
		uuid.NewString(), orgID, provider, accEnc, refEnc, exp, scope)
	return err
}

// OAuthAccessToken returns a valid access token for a provider, refreshing if expired.
func (s *Store) OAuthAccessToken(ctx context.Context, orgID, provider string) (string, bool) {
	var accEnc, refEnc string
	var exp *time.Time
	err := s.pool.QueryRow(ctx, `SELECT access_enc, refresh_enc, expires_at FROM oauth_connections WHERE workspace_id=$1 AND provider=$2`,
		orgID, provider).Scan(&accEnc, &refEnc, &exp)
	if err != nil {
		return "", false
	}
	if exp != nil && time.Now().After(exp.Add(-30*time.Second)) { // expired -> refresh
		refresh, _ := Decrypt(refEnc)
		if refresh != "" {
			if t, err := postToken(ctx, provider, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}); err == nil {
				_ = s.saveTokens(ctx, orgID, provider, t)
				return t.AccessToken, true
			}
		}
	}
	acc, err := Decrypt(accEnc)
	if err != nil || acc == "" {
		return "", false
	}
	return acc, true
}

// OAuthConnection is UI metadata (no tokens).
type OAuthConnection struct {
	Provider    string `json:"provider"`
	Scope       string `json:"scope"`
	ConnectedAt string `json:"connected_at"`
	Expires     string `json:"expires_at"`
}

func (s *Store) ListOAuthConnections(ctx context.Context, orgID string) ([]OAuthConnection, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT provider, scope, to_char(connected_at,'YYYY-MM-DD HH24:MI'), coalesce(to_char(expires_at,'YYYY-MM-DD HH24:MI'),'')
		  FROM oauth_connections WHERE workspace_id=$1 ORDER BY provider`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OAuthConnection{}
	for rows.Next() {
		var c OAuthConnection
		if err := rows.Scan(&c.Provider, &c.Scope, &c.ConnectedAt, &c.Expires); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) DeleteOAuthConnection(ctx context.Context, orgID, provider string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM oauth_connections WHERE workspace_id=$1 AND provider=$2`, orgID, provider)
	return err
}
