package runtimesvc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"aapcp/internal/pb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// searchUsage is one session's Search budget: a per-minute window plus a lifetime total.
type searchUsage struct {
	windowStart time.Time
	inWindow    int
	total       int
}

func envInt(k string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(k)); err == nil && n > 0 {
		return n
	}
	return def
}

// searchAllowed counts one Search call against the session's budget: SEARCH_RATE_PER_MIN
// (default 10) per minute and SEARCH_MAX_PER_SESSION (default 100) in total.
// shortcut: in-memory, so a control-plane restart resets the counts and each replica counts
// alone; move the counters to Redis/Postgres when the CP runs replicated or the cap is billing-grade.
func (s *Server) searchAllowed(sessionID string, now time.Time) bool {
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	if s.searchUse == nil {
		s.searchUse = map[string]*searchUsage{}
	}
	u := s.searchUse[sessionID]
	if u == nil {
		u = &searchUsage{windowStart: now}
		s.searchUse[sessionID] = u
	}
	if now.Sub(u.windowStart) >= time.Minute {
		u.windowStart, u.inWindow = now, 0
	}
	if u.total >= envInt("SEARCH_MAX_PER_SESSION", 100) || u.inWindow >= envInt("SEARCH_RATE_PER_MIN", 10) {
		return false
	}
	u.inWindow++
	u.total++
	return true
}

const (
	maxSearchQuery   = 400 // chars; also bounds what one call can leak to the search provider
	maxSearchResults = 10
	maxSearchSnippet = 500
)

var tavilyURL = "https://api.tavily.com/search" // var: tests point it at a stub

// webSearchConfigured reports whether the control plane has a search backend. GetAgent tells
// the worker, which offers the search tool only then.
func webSearchConfigured() bool {
	return os.Getenv("TAVILY_API_KEY") != "" || os.Getenv("SEARXNG_URL") != ""
}

// Search serves the worker's search tool: Tavily (TAVILY_API_KEY), else SearXNG (SEARXNG_URL).
// The backend credentials stay on the control plane — worker pods run untrusted bash, so
// anything in their env is readable. Fails closed without a session-bound worker token.
// Each session has a search budget (searchAllowed): the token is readable inside the pod, so
// a hostile session could otherwise call this RPC in a loop and burn provider spend.
func (s *Server) Search(ctx context.Context, req *pb.WebSearchRequest) (*pb.WebSearchResponse, error) {
	sid := s.tokenSession(ctx)
	if sid == "" {
		return nil, status.Error(codes.Unauthenticated, "search requires a session-bound worker token")
	}
	q := strings.TrimSpace(req.Query)
	if q == "" || utf8.RuneCountInString(q) > maxSearchQuery {
		return nil, status.Errorf(codes.InvalidArgument, "query must be 1-%d characters", maxSearchQuery)
	}
	n := int(req.MaxResults)
	if n <= 0 {
		n = 5
	}
	n = min(n, maxSearchResults)
	if !webSearchConfigured() {
		return nil, status.Error(codes.FailedPrecondition, "web search is not configured")
	}
	if !s.searchAllowed(sid, time.Now()) { // counted before the backend call: a failed call may still be billed
		return nil, status.Error(codes.ResourceExhausted, "web search limit reached for this session")
	}

	var hreq *http.Request
	var err error
	if key := os.Getenv("TAVILY_API_KEY"); key != "" {
		body, _ := json.Marshal(map[string]any{"query": q, "max_results": n})
		if hreq, err = http.NewRequestWithContext(ctx, "POST", tavilyURL, bytes.NewReader(body)); err == nil {
			hreq.Header.Set("Content-Type", "application/json")
			hreq.Header.Set("Authorization", "Bearer "+key)
		}
	} else if base := os.Getenv("SEARXNG_URL"); base != "" {
		hreq, err = http.NewRequestWithContext(ctx, "GET",
			strings.TrimRight(base, "/")+"/search?"+url.Values{"q": {q}, "format": {"json"}}.Encode(), nil)
	} else {
		return nil, status.Error(codes.FailedPrecondition, "web search is not configured")
	}
	if err != nil {
		log.Printf("web search: bad backend URL: %v", err)
		return nil, status.Error(codes.Unavailable, "web search failed")
	}
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(hreq)
	if err != nil {
		log.Printf("web search: %v", err) // detail stays in the CP log, not in the worker's view
		return nil, status.Error(codes.Unavailable, "web search failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, status.Error(codes.Unavailable, fmt.Sprintf("web search failed: backend HTTP %d", resp.StatusCode))
	}
	var out struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&out); err != nil {
		return nil, status.Error(codes.Unavailable, "web search failed: bad backend response")
	}
	res := &pb.WebSearchResponse{}
	for _, r := range out.Results[:min(n, len(out.Results))] {
		snip := r.Content
		if rs := []rune(snip); len(rs) > maxSearchSnippet {
			snip = string(rs[:maxSearchSnippet])
		}
		res.Hits = append(res.Hits, &pb.WebHit{Title: r.Title, Url: r.URL, Snippet: snip})
	}
	return res, nil
}
