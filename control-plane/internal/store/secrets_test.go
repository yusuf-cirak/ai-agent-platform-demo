package store

import "testing"

func TestResolveRefs(t *testing.T) {
	vault := map[string]string{"github_token": "ghp_secret", "base": "https://x"}
	look := func(n string) (string, bool) { v, ok := vault[n]; return v, ok }

	cases := map[string]string{
		"":                                   "",
		"no refs here":                       "no refs here",
		"Bearer {{secret:github_token}}":     "Bearer ghp_secret",
		"{{ secret:github_token }}":          "ghp_secret", // whitespace tolerated
		"{{secret:base}}/api":                "https://x/api",
		"{{secret:missing}}":                 "", // unknown -> empty
		"a {{secret:github_token}} b {{secret:base}}": "a ghp_secret b https://x",
	}
	for in, want := range cases {
		if got := resolveRefs(in, look); got != want {
			t.Fatalf("resolveRefs(%q) = %q, want %q", in, got, want)
		}
	}
}
