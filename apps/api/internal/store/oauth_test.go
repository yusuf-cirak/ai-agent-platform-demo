package store

import (
	"strings"
	"testing"
)

func TestAuthorizeURL(t *testing.T) {
	t.Setenv("OAUTH_GITHUB_CLIENT_ID", "cid123")
	t.Setenv("OAUTH_GITHUB_CLIENT_SECRET", "sec")
	u, err := AuthorizeURL("github", "state8")
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	for _, want := range []string{
		"github.com/login/oauth/authorize", "client_id=cid123", "state=state8",
		"response_type=code", "redirect_uri=", "%2Foauth%2Fgithub%2Fcallback",
	} {
		if !strings.Contains(u, want) {
			t.Fatalf("authorize url %q missing %q", u, want)
		}
	}
	// an unconfigured provider (no client id) is rejected
	if _, err := AuthorizeURL("gitlab", "s"); err == nil {
		t.Fatal("expected error for unconfigured provider")
	}
	if _, err := AuthorizeURL("nope", "s"); err == nil {
		t.Fatal("expected error for unknown provider")
	}
}
