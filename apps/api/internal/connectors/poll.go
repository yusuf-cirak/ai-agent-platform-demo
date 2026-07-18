// Package connectors runs connector POLLING triggers on the CP side: template a manifest trigger's
// HTTP recipe, fetch, extract items, and dedupe against a saved cursor. The worker owns ACTION
// execution (tools); the CP cron owns TRIGGER polling. Auth values are resolved+audited by the
// caller (like GetAgent headers) and passed in — the poller never touches secrets directly.
package connectors

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// TriggerSpec is the subset of a manifest trigger the poller needs.
type TriggerSpec struct {
	Name  string            `json:"name"`
	Type  string            `json:"type"` // "polling"
	HTTP  RecipeHTTP        `json:"http"`
	Items string            `json:"items"`  // JSONPath-lite to the item array, e.g. "$.messages"
	Dedup map[string]string `json:"dedupe"` // {"by":"ts"} — the per-item unique key field
}

// RecipeHTTP mirrors a manifest action/trigger http block.
type RecipeHTTP struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Query   map[string]string `json:"query"`
}

var tmplRe = regexp.MustCompile(`\{\{\s*([^}]+?)\s*\}\}`)

// render substitutes {{path}} refs (dotted) against ctx. Missing → empty.
func render(s string, ctx map[string]any) string {
	return tmplRe.ReplaceAllStringFunc(s, func(m string) string {
		path := strings.TrimSpace(tmplRe.FindStringSubmatch(m)[1])
		cur := any(ctx)
		for _, p := range strings.Split(path, ".") {
			mm, ok := cur.(map[string]any)
			if !ok {
				return ""
			}
			cur = mm[p]
		}
		if cur == nil {
			return ""
		}
		return fmt.Sprint(cur)
	})
}

func jsonPathLite(v any, path string) any {
	cur := v
	for _, p := range strings.Split(strings.TrimPrefix(strings.TrimPrefix(path, "$"), "."), ".") {
		if p == "" {
			continue
		}
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}

// Poll runs a polling trigger. auth = resolved credential dict (e.g. {"access_token":"…"}), params
// = the trigger's configured params (e.g. {"channel":"C1"}), cursor = the last-seen dedupe value.
// Returns items strictly newer than the cursor (by the dedupe field, string-compared) and the new
// cursor. httpDo is injectable for tests.
func Poll(baseURL string, t TriggerSpec, auth, params map[string]any, cursor string,
	httpDo func(method, url string, headers map[string]string) ([]byte, error)) (newItems []map[string]any, newCursor string, err error) {
	ctx := map[string]any{"auth": auth}
	for k, v := range params {
		ctx[k] = v
	}
	url := t.HTTP.URL
	if url != "" {
		url = render(url, ctx)
	} else {
		url = strings.TrimRight(baseURL, "/") + "/" + strings.TrimLeft(render(t.HTTP.Path, ctx), "/")
	}
	if len(t.HTTP.Query) > 0 {
		parts := []string{}
		for k, v := range t.HTTP.Query {
			rv := render(v, ctx)
			if rv != "" {
				parts = append(parts, k+"="+rv)
			}
		}
		if len(parts) > 0 {
			sep := "?"
			if strings.Contains(url, "?") {
				sep = "&"
			}
			url += sep + strings.Join(parts, "&")
		}
	}
	headers := map[string]string{}
	for k, v := range t.HTTP.Headers {
		headers[k] = render(v, ctx)
	}
	method := t.HTTP.Method
	if method == "" {
		method = "GET"
	}
	body, err := httpDo(method, url, headers)
	if err != nil {
		return nil, cursor, err
	}
	var parsed any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, cursor, fmt.Errorf("poll %s: bad json: %w", t.Name, err)
	}
	arr, _ := jsonPathLite(parsed, t.Items).([]any)
	byField := t.Dedup["by"]
	maxCur := cursor
	for _, it := range arr {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		key := ""
		if byField != "" {
			key = fmt.Sprint(m[byField])
		}
		if byField != "" && cursor != "" && key <= cursor { // already seen
			continue
		}
		newItems = append(newItems, m)
		if key > maxCur {
			maxCur = key
		}
	}
	return newItems, maxCur, nil
}

// Probe runs a manifest's no-param auth-verify recipe (e.g. GitHub GET /user) with the resolved
// auth and reports whether the credential works (status < 400). Used by connector health checks.
func Probe(baseURL string, p RecipeHTTP, auth map[string]any) (ok bool, detail string) {
	ctx := map[string]any{"auth": auth}
	url := p.URL
	if url == "" {
		url = strings.TrimRight(baseURL, "/") + "/" + strings.TrimLeft(render(p.Path, ctx), "/")
	}
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return false, "no probe url"
	}
	method := p.Method
	if method == "" {
		method = "GET"
	}
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		return false, err.Error()
	}
	for k, v := range p.Headers {
		req.Header.Set(k, render(v, ctx))
	}
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return false, err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode < 400 {
		return true, fmt.Sprintf("ok (%d)", resp.StatusCode)
	}
	return false, fmt.Sprintf("auth failed (HTTP %d)", resp.StatusCode)
}

// DefaultHTTP is a guarded-ish HTTP getter for production use (callers should pass an egress-checked
// variant). Kept minimal; the cron wires the real one.
func DefaultHTTP(method, url string, headers map[string]string) ([]byte, error) {
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	cl := &http.Client{Timeout: 20 * time.Second}
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}
