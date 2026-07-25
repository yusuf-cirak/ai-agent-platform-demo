package provider

import (
	"context"
	"errors"
	"testing"
)

func getter(keys map[string]string) SecretGetter {
	return func(_ context.Context, scope, name string) (string, bool) {
		v, ok := keys[scope+"|"+name]
		return v, ok
	}
}

func TestResolve(t *testing.T) {
	ctx := context.Background()
	keys := map[string]string{"org1|byok:gemini": "gkey", "org1|byok:deepseek": "dkey"}
	g := getter(keys)

	// BYOK provider with a tenant key (keyed off the "provider/" prefix)
	c, err := Resolve(ctx, "gemini/gemini-2.5-flash", "org1", g)
	if err != nil || c.APIKey != "gkey" || c.Model != "gemini/gemini-2.5-flash" {
		t.Fatalf("gemini resolve: %+v err=%v", c, err)
	}
	// a brand-new provider not in any hardcoded map — works purely from the prefix
	c, err = Resolve(ctx, "deepseek/deepseek-chat", "org1", g)
	if err != nil || c.APIKey != "dkey" {
		t.Fatalf("deepseek resolve: %+v err=%v", c, err)
	}
	// provider with no tenant key -> fail closed
	if _, err := Resolve(ctx, "mistral/mistral-small", "org1", g); !errors.Is(err, ErrMissingKey) {
		t.Fatalf("missing key should fail closed, got %v", err)
	}
	// keyless provider keeps api_base, no key
	c, _ = Resolve(ctx, "pollinations", "org1", g)
	if c.APIBase == "" || c.APIKey != "" {
		t.Fatalf("keyless: %+v", c)
	}
	// bare platform alias (no slash) -> no key, no error
	c, err = Resolve(ctx, "auto", "org1", g)
	if err != nil || c.APIKey != "" {
		t.Fatalf("alias: %+v err=%v", c, err)
	}
	// bare alias mapped to a provider the tenant HAS a key for -> soft BYOK (clientside key)
	c, err = Resolve(ctx, "gemini", "org1", g)
	if err != nil || c.APIKey != "gkey" {
		t.Fatalf("bare gemini alias should pick up byok:gemini: %+v err=%v", c, err)
	}
	// bare alias whose provider has NO tenant key -> soft: no key, NO error (LiteLLM env fallback)
	c, err = Resolve(ctx, "claude", "org1", g)
	if err != nil || c.APIKey != "" {
		t.Fatalf("bare claude alias without key should be soft (no key, no error): %+v err=%v", c, err)
	}
	// cross-tenant: org2 has no gemini key -> fail closed (never borrows org1's)
	if _, err := Resolve(ctx, "gemini/x", "org2", g); !errors.Is(err, ErrMissingKey) {
		t.Fatalf("cross-tenant should fail closed, got %v", err)
	}
}

func TestOpsModel(t *testing.T) {
	// empty tenant setting -> env default (auto), no tenant key required
	m, cred := OpsModel("", "auto", func(string) (string, bool) { return "", false })
	if m != "auto" || cred.APIKey != "" {
		t.Fatalf("empty ops_model should default to auto/no-key, got %q %+v", m, cred)
	}
	// tenant ops_model with a key
	m, cred = OpsModel("gemini/gemini-2.5-flash", "auto", func(name string) (string, bool) {
		if name == "byok:gemini" {
			return "gkey", true
		}
		return "", false
	})
	if m != "gemini/gemini-2.5-flash" || cred.APIKey != "gkey" {
		t.Fatalf("tenant ops_model resolve: %q %+v", m, cred)
	}
}
