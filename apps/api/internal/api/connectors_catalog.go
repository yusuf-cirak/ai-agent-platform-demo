package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"aapcp/internal/connectors"
)

// appManifestFull returns the full loaded manifest (base_url + triggers) for a slug, nil if unknown.
func appManifestFull(slug string) *appManifest { return appManifestBySlug(slug) }

// appManifest is the subset of a connector manifest the catalog needs (the worker owns execution).
type appManifest struct {
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Icon     string `json:"icon"`
	Category string `json:"category"`
	Auth     struct {
		Kind     string `json:"kind"`     // oauth2 | secret | custom | none
		Provider string `json:"provider"` // oauth2: our OAuth provider key
	} `json:"auth"`
	BaseURL string `json:"base_url"`
	Actions []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"actions"`
	Triggers []connectors.TriggerSpec `json:"triggers"`
	Probe    *connectors.RecipeHTTP   `json:"probe"` // optional no-param auth-verify recipe (health check)
}

var (
	appCatOnce sync.Once
	appCat     []appManifest
)

// manifestDirs resolves where the bundled connector manifests live (CP runs from repo root in
// dev; an env override covers other layouts).
func manifestDirs() []string {
	return []string{
		os.Getenv("CONNECTOR_MANIFESTS_DIR"),
		"packages/connectors/manifests",       // from repo root
		"../../packages/connectors/manifests", // from apps/api
	}
}

// loadAppManifests reads every connectors/manifests/*.json once (cached). Best-effort: a bad file
// is skipped, not fatal.
func loadAppManifests() []appManifest {
	appCatOnce.Do(func() {
		for _, d := range manifestDirs() {
			if d == "" {
				continue
			}
			files, err := filepath.Glob(filepath.Join(d, "*.json"))
			if err != nil || len(files) == 0 {
				continue
			}
			for _, f := range files {
				b, err := os.ReadFile(f)
				if err != nil {
					continue
				}
				var m appManifest
				if json.Unmarshal(b, &m) == nil && m.Slug != "" {
					appCat = append(appCat, m)
				}
			}
			sort.Slice(appCat, func(i, j int) bool { return appCat[i].Name < appCat[j].Name })
			return // first dir that yields files wins
		}
	})
	return appCat
}

var manifestSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// appManifestBySlug returns the loaded manifest for a slug (nil if unknown / bad slug).
func appManifestBySlug(slug string) *appManifest {
	if !manifestSlugRe.MatchString(slug) {
		return nil
	}
	for i := range loadAppManifests() {
		if loadAppManifests()[i].Slug == slug {
			return &loadAppManifests()[i]
		}
	}
	return nil
}

// appCatalogEntries exposes the app manifests as catalog entries (transport "app", key "app:<slug>").
// The action names are surfaced in Description so the UI can preview what the connector offers.
func appCatalogEntries() []CatalogEntry {
	var out []CatalogEntry
	for _, m := range loadAppManifests() {
		names := make([]string, 0, len(m.Actions))
		for _, a := range m.Actions {
			names = append(names, a.Name)
		}
		desc := m.Category
		if len(names) > 0 {
			desc = m.Category + " · actions: " + strings.Join(names, ", ")
		}
		var params []CatalogParam
		switch m.Auth.Kind {
		case "secret":
			params = []CatalogParam{{Key: "api_key", Label: m.Name + " API key", Placeholder: "paste your key", Secret: true}}
			desc += " · needs an API key"
		case "oauth2":
			desc += " · connect via OAuth"
		}
		out = append(out, CatalogEntry{
			Key:         "app:" + m.Slug,
			Name:        m.Name,
			Icon:        m.Icon,
			Transport:   "app",
			Params:      params,
			Description: desc,
		})
	}
	return out
}
