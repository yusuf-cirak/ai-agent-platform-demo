package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"aapcp/internal/auth"
)

// catalogSkill is a curated skill file (packages/skills/*.json). prompt+files are the payload;
// slug/name/category/description are metadata for the browse list.
type catalogSkill struct {
	Slug        string            `json:"slug"`
	Name        string            `json:"name"`
	Category    string            `json:"category"`
	Description string            `json:"description"`
	Prompt      string            `json:"prompt"`
	Files       map[string]string `json:"files"`
}

// skillDirs resolves where the curated catalog lives (CP runs from repo root in dev; an env
// override covers other layouts). Mirrors connectors' manifestDirs.
func skillDirs() []string {
	return []string{
		os.Getenv("SKILLS_CATALOG_DIR"),
		"packages/skills",       // from repo root
		"../../packages/skills", // from apps/api
	}
}

var (
	skillCatMu     sync.Mutex
	skillCatCache  []catalogSkill
	skillCatExpiry time.Time
)

// skillCatalog returns the curated catalog, re-read from disk at most every 5 min (the "shared
// source refreshed ~every 5 min" semantics). Best-effort: a bad file is skipped, not fatal.
func skillCatalog() []catalogSkill {
	skillCatMu.Lock()
	defer skillCatMu.Unlock()
	if skillCatCache != nil && time.Now().Before(skillCatExpiry) {
		return skillCatCache
	}
	for _, d := range skillDirs() {
		if d == "" {
			continue
		}
		files, err := filepath.Glob(filepath.Join(d, "*.json"))
		if err != nil || len(files) == 0 {
			continue
		}
		var out []catalogSkill
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			var c catalogSkill
			if json.Unmarshal(b, &c) == nil && c.Slug != "" {
				if c.Files == nil {
					c.Files = map[string]string{}
				}
				out = append(out, c)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		skillCatCache, skillCatExpiry = out, time.Now().Add(5*time.Minute)
		return out // first dir that yields files wins
	}
	return nil
}

func skillCatalogBySlug(slug string) *catalogSkill {
	for i, c := range skillCatalog() {
		if c.Slug == slug {
			return &skillCatalog()[i] // note: re-reads cache; fine within TTL
		}
	}
	return nil
}

// GET /skills/catalog — the curated catalog for browsing (no full file bodies in the list).
func (a *API) skillCatalogHandler(w http.ResponseWriter, r *http.Request) {
	type entry struct {
		Slug          string `json:"slug"`
		Name          string `json:"name"`
		Category      string `json:"category"`
		Description   string `json:"description"`
		PromptPreview string `json:"prompt_preview"`
		FileCount     int    `json:"file_count"`
	}
	cat := skillCatalog()
	out := make([]entry, 0, len(cat))
	for _, c := range cat {
		out = append(out, entry{
			Slug: c.Slug, Name: c.Name, Category: c.Category, Description: c.Description,
			PromptPreview: preview(c.Prompt, 240), FileCount: len(c.Files),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func preview(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// parseSkillMd parses a SKILL.md: name = a `name:` frontmatter key or the first `# H1`;
// prompt = the body with any leading `---` frontmatter block stripped.
func parseSkillMd(content string) (name, prompt string) {
	body := content
	if strings.HasPrefix(strings.TrimLeft(content, "\ufeff \t\r\n"), "---") {
		// strip a leading YAML-ish frontmatter block; pull a name: key if present.
		trimmed := strings.TrimLeft(content, "\ufeff \t\r\n")
		rest := strings.TrimPrefix(trimmed, "---")
		if i := strings.Index(rest, "\n---"); i >= 0 {
			fm := rest[:i]
			body = rest[i+len("\n---"):]
			for _, line := range strings.Split(fm, "\n") {
				if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "name") {
					name = strings.TrimSpace(strings.Trim(strings.TrimSpace(v), `"'`))
				}
			}
		}
	}
	body = strings.TrimLeft(body, "\r\n")
	if name == "" {
		for _, line := range strings.Split(body, "\n") {
			if h := strings.TrimSpace(line); strings.HasPrefix(h, "# ") {
				name = strings.TrimSpace(h[2:])
				break
			}
		}
	}
	if name == "" {
		name = "Imported Skill"
	}
	return name, strings.TrimSpace(body)
}

const maxSkillFetch = 256 << 10 // 256KB cap on a fetched SKILL.md

// validSkillFetchURL allows only https raw-GitHub content (SSRF guard): raw.githubusercontent.com,
// gist.githubusercontent.com, or a github.com/.../raw/ URL. Applied to the initial URL AND every
// redirect hop.
func validSkillFetchURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	switch u.Hostname() {
	case "raw.githubusercontent.com", "gist.githubusercontent.com":
		return true
	case "github.com":
		return strings.Contains(u.Path, "/raw/")
	}
	return false
}

// POST /skills/import — {source:"paste",content} or {source:"github",url}. Parses a SKILL.md
// into name+prompt and stores it (origin=import).
func (a *API) importSkill(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Source  string `json:"source"`
		Content string `json:"content"`
		URL     string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	content := b.Content
	switch b.Source {
	case "paste", "":
		if strings.TrimSpace(content) == "" {
			http.Error(w, "content required", http.StatusBadRequest)
			return
		}
	case "github":
		if !validSkillFetchURL(b.URL) {
			http.Error(w, "url must be an https raw.githubusercontent.com or github.com/.../raw/ link", http.StatusBadRequest)
			return
		}
		fetched, err := fetchSkillURL(r.Context(), b.URL)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		content = fetched
	default:
		http.Error(w, "source must be paste or github", http.StatusBadRequest)
		return
	}
	name, prompt := parseSkillMd(content)
	id, err := a.store.CreateSkillFull(r.Context(), auth.Scope(r.Context()), name, prompt, nil, "", "import")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func fetchSkillURL(ctx context.Context, raw string) (string, error) {
	client := &http.Client{
		Timeout: 8 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if !validSkillFetchURL(req.URL.String()) {
				return errDisallowedRedirect
			}
			return nil
		},
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", raw, nil)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", errFetchStatus
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSkillFetch))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

var (
	errDisallowedRedirect = &fetchErr{"redirect to a disallowed host"}
	errFetchStatus        = &fetchErr{"fetch returned non-2xx status"}
)

type fetchErr struct{ msg string }

func (e *fetchErr) Error() string { return e.msg }

// POST /skills/upload — multipart .zip. A SKILL.md sets name+prompt; every other entry becomes a
// starter file. Stored with origin=import.
func (a *API) uploadSkill(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		http.Error(w, "upload too large or malformed", http.StatusBadRequest)
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "file required", http.StatusBadRequest)
		return
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		http.Error(w, "read failed", http.StatusBadRequest)
		return
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		http.Error(w, "not a valid zip", http.StatusBadRequest)
		return
	}
	name, prompt := "Imported Skill", ""
	files := map[string]string{}
	total := int64(0)
	for i, zf := range zr.File {
		if i >= maxZipEntries || zf.FileInfo().IsDir() {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			continue
		}
		buf, _ := io.ReadAll(io.LimitReader(rc, maxZipFileBytes))
		rc.Close()
		total += int64(len(buf))
		if total > maxZipTotal {
			break
		}
		base := strings.ToLower(filepath.Base(zf.Name))
		if base == "skill.md" {
			name, prompt = parseSkillMd(string(buf))
		} else {
			files[zf.Name] = string(buf)
		}
	}
	id, err := a.store.CreateSkillFull(r.Context(), auth.Scope(r.Context()), name, prompt, files, "", "import")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}
