package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"aapcp/internal/auth"
)

func (a *API) listKBs(w http.ResponseWriter, r *http.Request) {
	kbs, err := a.store.ListKBs(r.Context(), auth.Scope(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, kbs)
}

func (a *API) createKB(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	id, err := a.store.CreateKB(r.Context(), auth.Scope(r.Context()), b.Name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

// deleteKB removes a knowledge base (docs/chunks/wiki files cascade). Workspace-guarded.
func (a *API) deleteKB(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	scope := auth.Scope(r.Context())
	if ws, err := a.store.KBWorkspace(r.Context(), id); err != nil || ws != scope {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err := a.store.DeleteKB(r.Context(), id, scope); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ingestDoc chunks the content, embeds each chunk, and stores them in pgvector.
func (a *API) ingestDoc(w http.ResponseWriter, r *http.Request) {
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
		Title   string `json:"title"`
		Source  string `json:"source"`
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Content == "" {
		http.Error(w, "content required", http.StatusBadRequest)
		return
	}
	docID, err := a.store.CreateDoc(r.Context(), kbID, b.Title, b.Source)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	chunks := chunkText(b.Content, 600)
	for _, c := range chunks {
		vec, err := a.embedder.Embed(c)
		if err != nil {
			http.Error(w, "embed: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if err := a.store.AddChunk(r.Context(), kbID, docID, c, vec); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"doc_id": docID, "chunks": len(chunks)})
}

// searchKB embeds a query and returns nearest chunks across the given KBs.
// Used by the worker's search_kb tool and by the UI.
func (a *API) searchKB(w http.ResponseWriter, r *http.Request) {
	if a.embedder == nil {
		http.Error(w, "search disabled (no embedder)", http.StatusServiceUnavailable)
		return
	}
	var b struct {
		KBIDs []string `json:"kb_ids"`
		Query string   `json:"query"`
		K     int      `json:"k"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Query == "" {
		http.Error(w, "query required", http.StatusBadRequest)
		return
	}
	scope := auth.Scope(r.Context())
	for _, kbID := range b.KBIDs {
		if ws, err := a.store.KBWorkspace(r.Context(), kbID); err != nil || ws != scope {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}
	vec, err := a.embedder.Embed(b.Query)
	if err != nil {
		http.Error(w, "embed: "+err.Error(), http.StatusInternalServerError)
		return
	}
	hits, err := a.store.SearchKnowledge(r.Context(), b.KBIDs, vec, b.K)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, hits)
}

// chunkText packs paragraphs (split on blank lines) into chunks up to ~size chars.
// ponytail: naive char-based chunker; swap for token-aware splitting if recall suffers.
func chunkText(text string, size int) []string {
	paras := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n")
	var chunks []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			chunks = append(chunks, strings.TrimSpace(cur.String()))
			cur.Reset()
		}
	}
	for _, p := range paras {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if cur.Len()+len(p)+2 > size && cur.Len() > 0 {
			flush()
		}
		if len(p) > size { // a single huge paragraph -> hard-split
			flush()
			for len(p) > size {
				chunks = append(chunks, p[:size])
				p = p[size:]
			}
		}
		if p != "" {
			if cur.Len() > 0 {
				cur.WriteString("\n\n")
			}
			cur.WriteString(p)
		}
	}
	flush()
	if len(chunks) == 0 {
		return []string{strings.TrimSpace(text)}
	}
	return chunks
}
