package api

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSaveProviderRejectsUnknown(t *testing.T) {
	a := &API{}
	req := httptest.NewRequest("POST", "/providers/notaprovider", strings.NewReader(`{"key":"x"}`))
	req.SetPathValue("name", "notaprovider")
	rec := httptest.NewRecorder()
	a.saveProvider(rec, req)
	if rec.Code != 400 {
		t.Fatalf("want 400 for unknown provider, got %d", rec.Code)
	}
}

func TestProviderKeyFormatHint(t *testing.T) {
	if looksLikeKey("groq", "gsk_abc") == false {
		t.Error("valid groq prefix should pass")
	}
	if looksLikeKey("groq", "") == true {
		t.Error("empty key must fail")
	}
}
