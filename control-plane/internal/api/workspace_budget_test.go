package api

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSetWorkspaceBudgetRejectsNegative(t *testing.T) {
	a := &API{}
	req := httptest.NewRequest("POST", "/workspace/budget", strings.NewReader(`{"budget_usd":-5}`))
	rec := httptest.NewRecorder()
	a.setWorkspaceBudget(rec, req)
	if rec.Code != 400 {
		t.Fatalf("want 400 for negative budget, got %d", rec.Code)
	}
}
