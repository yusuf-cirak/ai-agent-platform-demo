package provider

import (
	"context"
	"errors"
	"testing"
)

func fakeGetter(have map[string]string) SecretGetter {
	return func(ctx context.Context, scope, name string) (string, bool) {
		v, ok := have[name]
		return v, ok
	}
}

func TestResolvePlatformModelNoKey(t *testing.T) {
	c, err := Resolve(context.Background(), "gemini", "ws1", fakeGetter(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Model != "gemini" || c.APIKey != "" || c.APIBase != "" {
		t.Fatalf("platform model should carry no key: %+v", c)
	}
}

func TestResolvePollinationsKeyless(t *testing.T) {
	c, err := Resolve(context.Background(), "pollinations", "ws1", fakeGetter(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.APIKey != "" || c.APIBase == "" {
		t.Fatalf("pollinations should be keyless with an api_base: %+v", c)
	}
}

func TestResolveByokPresent(t *testing.T) {
	c, err := Resolve(context.Background(), "cerebras", "ws1",
		fakeGetter(map[string]string{"byok:cerebras": "csk-123"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Model != "cerebras" || c.APIKey != "csk-123" {
		t.Fatalf("byok key not threaded: %+v", c)
	}
}

func TestResolveByokMissingFailsClosed(t *testing.T) {
	_, err := Resolve(context.Background(), "cerebras", "ws1", fakeGetter(nil))
	if !errors.Is(err, ErrMissingKey) {
		t.Fatalf("want ErrMissingKey, got %v", err)
	}
}

func TestResolveUnknownModelIsPlatform(t *testing.T) {
	c, err := Resolve(context.Background(), "", "ws1", fakeGetter(nil))
	if err != nil || c.APIKey != "" {
		t.Fatalf("empty model should be platform, no key: %+v err=%v", c, err)
	}
}
