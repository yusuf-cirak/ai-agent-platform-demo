package api

import (
	"context"
	"errors"
	"testing"

	"aapcp/internal/provider"
)

func TestResolveModelCredByokMissing(t *testing.T) {
	a := &API{secretGet: func(ctx context.Context, scope, name string) (string, bool) { return "", false }}
	_, err := a.resolveModelCred(context.Background(), "cerebras/llama-3.3-70b", "org1")
	if !errors.Is(err, provider.ErrMissingKey) {
		t.Fatalf("want ErrMissingKey, got %v", err)
	}
}

func TestResolveModelCredByokPresent(t *testing.T) {
	a := &API{secretGet: func(ctx context.Context, scope, name string) (string, bool) {
		if name == "byok:cerebras" {
			return "csk-1", true
		}
		return "", false
	}}
	c, err := a.resolveModelCred(context.Background(), "cerebras/llama-3.3-70b", "org1")
	if err != nil || c.APIKey != "csk-1" || c.Model != "cerebras/llama-3.3-70b" {
		t.Fatalf("byok key not resolved: %+v err=%v", c, err)
	}
}

func TestResolveModelCredPlatformNoKey(t *testing.T) {
	a := &API{secretGet: func(ctx context.Context, scope, name string) (string, bool) { return "", false }}
	c, err := a.resolveModelCred(context.Background(), "auto", "org1")
	if err != nil || c.APIKey != "" {
		t.Fatalf("platform alias must carry no key: %+v err=%v", c, err)
	}
}
