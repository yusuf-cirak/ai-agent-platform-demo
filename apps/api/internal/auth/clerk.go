package auth

import (
	"context"
	"errors"
	"os"
	"sync"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/clerk/clerk-sdk-go/v2/jwt"
)

// ClerkVerifier verifies Clerk session JWTs. It is enabled only when CLERK_SECRET_KEY is set;
// when disabled, Require falls back to the legacy cookie/session path. JWKS keys are cached
// per-kid (the SDK otherwise refetches the JWK set on every verify).
type ClerkVerifier struct {
	enabled bool

	mu   sync.RWMutex
	keys map[string]*clerk.JSONWebKey // kid -> key
}

// NewClerkVerifier reads CLERK_SECRET_KEY and, if present, wires it into the SDK's default
// backend (used for JWKS fetches). Never logs the key.
func NewClerkVerifier() *ClerkVerifier {
	key := os.Getenv("CLERK_SECRET_KEY")
	if key == "" {
		return &ClerkVerifier{enabled: false}
	}
	clerk.SetKey(key)
	return &ClerkVerifier{enabled: true, keys: map[string]*clerk.JSONWebKey{}}
}

func (v *ClerkVerifier) Enabled() bool { return v != nil && v.enabled }

// Verify validates a Clerk session JWT and returns the Clerk user id (sub) and the active
// organization id (empty when the user has no active Clerk org).
func (v *ClerkVerifier) Verify(ctx context.Context, token string) (clerkUserID, clerkOrgID string, err error) {
	if !v.Enabled() {
		return "", "", errors.New("clerk verifier not enabled")
	}
	if token == "" {
		return "", "", errors.New("empty token")
	}
	// Decode (unverified) just to read the kid, so we can pick the right cached JWK.
	dec, err := jwt.Decode(ctx, &jwt.DecodeParams{Token: token})
	if err != nil {
		return "", "", err
	}
	jwk, err := v.jwkFor(ctx, dec.KeyID)
	if err != nil {
		return "", "", err
	}
	claims, err := jwt.Verify(ctx, &jwt.VerifyParams{Token: token, JWK: jwk})
	if err != nil {
		return "", "", err
	}
	return claims.Subject, claims.ActiveOrganizationID, nil
}

// jwkFor returns the JWK for a kid, fetching+caching on a miss (handles key rotation: a new
// kid triggers one fetch, thereafter served from cache).
func (v *ClerkVerifier) jwkFor(ctx context.Context, kid string) (*clerk.JSONWebKey, error) {
	v.mu.RLock()
	k := v.keys[kid]
	v.mu.RUnlock()
	if k != nil {
		return k, nil
	}
	k, err := jwt.GetJSONWebKey(ctx, &jwt.GetJSONWebKeyParams{KeyID: kid})
	if err != nil {
		return nil, err
	}
	v.mu.Lock()
	v.keys[kid] = k
	v.mu.Unlock()
	return k, nil
}
