package runtimesvc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"aapcp/internal/pb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestSearch(t *testing.T) {
	var calls int
	var gotAuth, gotQuery string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		gotAuth = r.Header.Get("Authorization")
		if r.Method == "POST" { // Tavily
			var b struct{ Query string }
			_ = json.NewDecoder(r.Body).Decode(&b)
			gotQuery = b.Query
		} else { // SearXNG
			gotQuery = r.URL.Query().Get("q")
		}
		_, _ = w.Write([]byte(`{"results":[{"title":"T1","url":"https://example.com/a","content":"` +
			strings.Repeat("x", 600) + `"},{"title":"T2","url":"https://example.com/b","content":"two"}]}`))
	}))
	defer backend.Close()
	old := tavilyURL
	tavilyURL = backend.URL
	defer func() { tavilyURL = old }()
	s := &Server{store: &fakeDelStore{}}

	// unconfigured: not advertised, and the RPC refuses
	t.Setenv("TAVILY_API_KEY", "")
	t.Setenv("SEARXNG_URL", "")
	if webSearchConfigured() {
		t.Fatal("search must not be advertised without a backend")
	}
	if _, err := s.Search(withToken("tok-parent"), &pb.WebSearchRequest{Query: "q"}); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("want FailedPrecondition, got %v", err)
	}

	t.Setenv("SEARXNG_URL", backend.URL+"/")
	if !webSearchConfigured() {
		t.Fatal("search should be advertised with SEARXNG_URL")
	}
	// no / forged token, empty or oversized query -> refused before the backend is touched
	for _, ctx := range []context.Context{context.Background(), withToken("forged")} {
		if _, err := s.Search(ctx, &pb.WebSearchRequest{Query: "q"}); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("want Unauthenticated, got %v", err)
		}
	}
	for _, q := range []string{"  ", strings.Repeat("a", maxSearchQuery+1)} {
		if _, err := s.Search(withToken("tok-parent"), &pb.WebSearchRequest{Query: q}); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("want InvalidArgument, got %v", err)
		}
	}
	if calls != 0 {
		t.Fatalf("backend reached by a refused request (%d calls)", calls)
	}

	// SearXNG: results capped to max_results, snippet truncated
	resp, err := s.Search(withToken("tok-parent"), &pb.WebSearchRequest{Query: " go grpc ", MaxResults: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Hits) != 1 || resp.Hits[0].Title != "T1" || len(resp.Hits[0].Snippet) != maxSearchSnippet || gotQuery != "go grpc" {
		t.Fatalf("unexpected hits %+v (query %q)", resp.Hits, gotQuery)
	}

	// Tavily wins when its key is set; the key goes to the backend only, never into the response
	t.Setenv("TAVILY_API_KEY", "tvly-secret")
	resp, err = s.Search(withToken("tok-parent"), &pb.WebSearchRequest{Query: "q", MaxResults: 99})
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer tvly-secret" || len(resp.Hits) != 2 || strings.Contains(resp.String(), "tvly-secret") {
		t.Fatalf("auth=%q hits=%d", gotAuth, len(resp.Hits))
	}

	// per-session rate limit: the call over the limit is refused before the backend is touched
	t.Setenv("SEARCH_RATE_PER_MIN", "3") // 2 calls above + 1 here
	before := calls
	if _, err := s.Search(withToken("tok-parent"), &pb.WebSearchRequest{Query: "q"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Search(withToken("tok-parent"), &pb.WebSearchRequest{Query: "q"}); status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("want ResourceExhausted, got %v", err)
	}
	if calls != before+1 {
		t.Fatalf("backend reached by a rate-limited request (%d calls)", calls-before)
	}
}

func TestSearchAllowed(t *testing.T) {
	t.Setenv("SEARCH_RATE_PER_MIN", "2")
	t.Setenv("SEARCH_MAX_PER_SESSION", "3")
	s := &Server{store: &fakeBindStore{}}
	t0 := time.Now()
	if !s.searchAllowed("a", t0) || !s.searchAllowed("a", t0) || s.searchAllowed("a", t0.Add(59*time.Second)) {
		t.Fatal("want 2 calls allowed per minute, the 3rd refused")
	}
	if !s.searchAllowed("b", t0) {
		t.Fatal("one session's usage must not limit another")
	}
	if !s.searchAllowed("a", t0.Add(time.Minute)) { // new window; 3rd call in total
		t.Fatal("want the rate window to reset after a minute")
	}
	if s.searchAllowed("a", t0.Add(time.Hour)) {
		t.Fatal("want the per-session total (3) to hold across windows")
	}
	s.onTerminal("a", "completed") // session end frees its counter
	if _, ok := s.searchUse["a"]; ok {
		t.Fatal("terminal session's usage should be dropped")
	}
}
