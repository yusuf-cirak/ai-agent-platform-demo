package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"

	"aapcp/internal/auth"
)

type mdSection struct {
	Heading string
	Text    string
}

// chunkMarkdown splits markdown into heading-anchored sections (better recall units than
// blind fixed-size). Oversized sections fall back to the char chunker, keeping the heading.
func chunkMarkdown(md string) []mdSection {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var secs []mdSection
	heading := ""
	var buf strings.Builder
	flush := func() {
		if strings.TrimSpace(buf.String()) != "" {
			secs = append(secs, mdSection{heading, strings.TrimSpace(buf.String())})
		}
		buf.Reset()
	}
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "# ") || strings.HasPrefix(t, "## ") || strings.HasPrefix(t, "### ") {
			flush()
			heading = strings.TrimSpace(strings.TrimLeft(t, "#"))
		}
		buf.WriteString(ln + "\n")
	}
	flush()
	if len(secs) == 0 {
		return []mdSection{{"", strings.TrimSpace(md)}}
	}
	out := make([]mdSection, 0, len(secs))
	for _, sc := range secs {
		if len(sc.Text) <= 1500 {
			out = append(out, sc)
			continue
		}
		for _, c := range chunkText(sc.Text, 1200) {
			out = append(out, mdSection{sc.Heading, c})
		}
	}
	return out
}

// ingestFile upserts one wiki markdown file and (re)embeds its heading sections.
func (a *API) ingestFile(ctx context.Context, kbID, path, content string) (int, error) {
	docID, err := a.store.UpsertDoc(ctx, kbID, path, content)
	if err != nil {
		return 0, err
	}
	secs := chunkMarkdown(content)
	for _, sc := range secs {
		vec, err := a.embedder.Embed(strings.TrimSpace(sc.Heading + "\n" + sc.Text))
		if err != nil {
			return 0, err
		}
		if err := a.store.AddChunkAt(ctx, kbID, docID, path, sc.Heading, sc.Text, vec); err != nil {
			return 0, err
		}
	}
	return len(secs), nil
}

// upsertFile: POST /kb/{id}/files {path, content} — create/replace a wiki file.
func (a *API) upsertFile(w http.ResponseWriter, r *http.Request) {
	if a.embedder == nil {
		http.Error(w, "ingest disabled (no embedder)", http.StatusServiceUnavailable)
		return
	}
	kbID := r.PathValue("id")
	if ws, err := a.store.KBWorkspace(r.Context(), kbID); err != nil || ws != auth.Scope(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	var b struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Path == "" {
		http.Error(w, "path + content required", http.StatusBadRequest)
		return
	}
	n, err := a.ingestFile(r.Context(), kbID, b.Path, b.Content)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"path": b.Path, "chunks": n})
}

// uploadFiles: POST /kb/{id}/upload (multipart). Each form file is a .md (filename = path)
// or a .zip whose .md entries are ingested with their in-zip paths.
func (a *API) uploadFiles(w http.ResponseWriter, r *http.Request) {
	if a.embedder == nil {
		http.Error(w, "ingest disabled (no embedder)", http.StatusServiceUnavailable)
		return
	}
	kbID := r.PathValue("id")
	if ws, err := a.store.KBWorkspace(r.Context(), kbID); err != nil || ws != auth.Scope(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<20) // cap the upload body (pre-decompression)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		http.Error(w, "upload too large or malformed", http.StatusBadRequest)
		return
	}
	count := 0
	for _, fhs := range r.MultipartForm.File {
		for _, fh := range fhs {
			f, err := fh.Open()
			if err != nil {
				continue
			}
			data, _ := io.ReadAll(f)
			f.Close()
			name := fh.Filename
			if strings.HasSuffix(strings.ToLower(name), ".zip") {
				count += a.ingestZip(r.Context(), kbID, data)
			} else if strings.HasSuffix(strings.ToLower(name), ".md") {
				if _, err := a.ingestFile(r.Context(), kbID, name, string(data)); err == nil {
					count++
				}
			}
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"files": count})
}

// zip-bomb guards: caps on entries, per-file size, and total decompressed bytes.
const (
	maxZipEntries   = 2000
	maxZipFileBytes = 5 << 20   // 5 MB per .md
	maxZipTotal     = 100 << 20 // 100 MB decompressed total
)

func (a *API) ingestZip(ctx context.Context, kbID string, data []byte) int {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return 0
	}
	n, total := 0, int64(0)
	for i, zf := range zr.File {
		if i >= maxZipEntries {
			break
		}
		if zf.FileInfo().IsDir() || !strings.HasSuffix(strings.ToLower(zf.Name), ".md") {
			continue
		}
		if zf.UncompressedSize64 > maxZipFileBytes { // reject oversized entry without opening
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			continue
		}
		content, _ := io.ReadAll(io.LimitReader(rc, maxZipFileBytes)) // bound even if the header lied
		rc.Close()
		total += int64(len(content))
		if total > maxZipTotal {
			break
		}
		if _, err := a.ingestFile(ctx, kbID, zf.Name, string(content)); err == nil {
			n++
		}
	}
	return n
}

// Obsidian-style link extraction: [[wikilink|alias#anchor]] and [text](target.md).
var (
	wikiLinkRe = regexp.MustCompile(`\[\[([^\]|#]+)`)
	mdLinkRe   = regexp.MustCompile(`\]\(([^)]+\.md)\)`)
)

type kbGraphNode struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Links int    `json:"links"`
}

type kbGraphEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

func baseName(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

// kbGraph: GET /kb/{id}/graph — parses wiki links into a file/link graph for the
// force-directed view. Nodes = files, edges = resolved links (deduped, self-links dropped,
// links to non-existent files ignored).
func (a *API) kbGraph(w http.ResponseWriter, r *http.Request) {
	kbID := r.PathValue("id")
	if ws, err := a.store.KBWorkspace(r.Context(), kbID); err != nil || ws != auth.Scope(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	files, err := a.store.FileContents(r.Context(), kbID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// Resolution indexes: exact path, and basename (lowercased, .md-stripped).
	byPath := make(map[string]string, len(files))
	byBase := make(map[string]string, len(files))
	for _, f := range files {
		byPath[f.Path] = f.Path
		byBase[strings.ToLower(strings.TrimSuffix(baseName(f.Path), ".md"))] = f.Path
	}
	resolve := func(target string) (string, bool) {
		t := strings.TrimSpace(target)
		if t == "" {
			return "", false
		}
		if p, ok := byPath[t]; ok {
			return p, true
		}
		if p, ok := byPath[t+".md"]; ok {
			return p, true
		}
		if p, ok := byBase[strings.ToLower(strings.TrimSuffix(baseName(t), ".md"))]; ok {
			return p, true
		}
		return "", false
	}

	degree := map[string]int{}
	seen := map[string]bool{}
	edges := []kbGraphEdge{}
	for _, f := range files {
		var targets []string
		for _, m := range wikiLinkRe.FindAllStringSubmatch(f.Content, -1) {
			targets = append(targets, m[1])
		}
		for _, m := range mdLinkRe.FindAllStringSubmatch(f.Content, -1) {
			targets = append(targets, m[1])
		}
		for _, t := range targets {
			dst, ok := resolve(t)
			if !ok || dst == f.Path {
				continue
			}
			key := f.Path + "\x00" + dst
			if seen[key] {
				continue
			}
			seen[key] = true
			edges = append(edges, kbGraphEdge{Source: f.Path, Target: dst})
			degree[f.Path]++
			degree[dst]++
		}
	}
	nodes := make([]kbGraphNode, 0, len(files))
	for _, f := range files {
		nodes = append(nodes, kbGraphNode{ID: f.Path, Label: baseName(f.Path), Links: degree[f.Path]})
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes, "edges": edges})
}

// listFilesAPI: GET /kb/{id}/files — the file tree.
func (a *API) listFilesAPI(w http.ResponseWriter, r *http.Request) {
	kbID := r.PathValue("id")
	if ws, err := a.store.KBWorkspace(r.Context(), kbID); err != nil || ws != auth.Scope(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	files, err := a.store.ListFiles(r.Context(), []string{kbID})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, files)
}

// getFileAPI: GET /kb/{id}/file?path=... — one file's markdown.
func (a *API) getFileAPI(w http.ResponseWriter, r *http.Request) {
	kbID := r.PathValue("id")
	if ws, err := a.store.KBWorkspace(r.Context(), kbID); err != nil || ws != auth.Scope(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	content, err := a.store.GetFile(r.Context(), []string{kbID}, r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"content": content})
}

// deleteFileAPI: DELETE /kb/{id}/file?path=...
func (a *API) deleteFileAPI(w http.ResponseWriter, r *http.Request) {
	kbID := r.PathValue("id")
	if ws, err := a.store.KBWorkspace(r.Context(), kbID); err != nil || ws != auth.Scope(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {  // empty path would match legacy flat docs (path='') — reject
		http.Error(w, "path required", http.StatusBadRequest)
		return
	}
	if err := a.store.DeleteFile(r.Context(), kbID, path); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
