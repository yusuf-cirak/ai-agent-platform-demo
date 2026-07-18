package api

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCreateSessionBlocksJunk(t *testing.T) {
	t.Setenv("GUARDRAIL_ENABLED", "1")
	t.Setenv("GUARDRAIL_MODE", "block")
	a := &API{}
	req := httptest.NewRequest("POST", "/sessions", strings.NewReader(`{"task":"asdfghjkl"}`))
	rec := httptest.NewRecorder()
	a.createSession(rec, req)
	if rec.Code != 400 {
		t.Fatalf("junk task should be 400, got %d", rec.Code)
	}
}

func TestCreateSessionLogModePasses(t *testing.T) {
	t.Setenv("GUARDRAIL_ENABLED", "1")
	t.Setenv("GUARDRAIL_MODE", "log")
	a := &API{} // nil store: must get PAST the guardrail (log mode) to fail later, not 400
	req := httptest.NewRequest("POST", "/sessions", strings.NewReader(`{"task":"asdfghjkl"}`))
	rec := httptest.NewRecorder()
	defer func() { _ = recover() }() // may panic on nil store AFTER the guardrail — fine
	a.createSession(rec, req)
	if rec.Code == 400 {
		t.Fatalf("log mode must not 400 on junk")
	}
}
