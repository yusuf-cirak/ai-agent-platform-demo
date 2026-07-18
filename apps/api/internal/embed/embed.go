// Package embed turns query text into a vector for memory search. It must match
// the embedder the worker used to produce stored vectors, or search is garbage.
package embed

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"
)

type Embedder interface {
	Embed(text string) ([]float64, error)
}

// Mock mirrors apps/worker/worker/llm.py MockLLM.embed EXACTLY (16-dim) so a query
// embedded here lands in the same space as worker-stored vectors.
type Mock struct{}

func (Mock) Embed(text string) ([]float64, error) {
	h := make([]float64, 16)
	for i, r := range []rune(text) {
		h[i%16] += float64(int(r)%17) / 17.0
	}
	return h, nil
}

// Proxy calls the LiteLLM proxy /embeddings (used when LITELLM_URL is set, i.e.
// the worker used real embeddings too — both sides go through the same proxy).
type Proxy struct {
	BaseURL string
	Model   string
	APIKey  string
	Dim     int // request this output dimensionality (e.g. Gemini defaults to 3072; we pin to EMBED_DIM)
}

func (p Proxy) Embed(text string) ([]float64, error) {
	payload := map[string]any{"model": p.Model, "input": text}
	if p.Dim > 0 {
		payload["dimensions"] = p.Dim
	}
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", p.BaseURL+"/embeddings", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.APIKey)
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if len(out.Data) == 0 {
		return nil, fmt.Errorf("empty embeddings response")
	}
	return out.Data[0].Embedding, nil
}

// Default picks Proxy when LITELLM_URL is set, else Mock.
func Default() Embedder {
	if url := os.Getenv("LITELLM_URL"); url != "" {
		dim, _ := strconv.Atoi(os.Getenv("EMBED_DIM"))
		return Proxy{
			BaseURL: url,
			Model:   getenv("EMBED_MODEL", "text-embedding-3-small"),
			APIKey:  getenv("LITELLM_API_KEY", "sk-noauth"),
			Dim:     dim,
		}
	}
	return Mock{}
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
