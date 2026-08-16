package ws

import (
	"strings"
	"testing"
)

func TestFormatSSE(t *testing.T) {
	// a data frame with an id
	got := formatSSE(7, "", []byte(`{"a":1}`))
	want := "id: 7\ndata: {\"a\":1}\n\n"
	if got != want {
		t.Fatalf("data frame:\n got %q\nwant %q", got, want)
	}
	// a named event (control) has no id line (id must not advance Last-Event-ID for control)
	got = formatSSE(0, "control", []byte(`{"role":"viewer"}`))
	if !strings.HasPrefix(got, "event: control\n") || !strings.Contains(got, "data: {\"role\":\"viewer\"}\n\n") {
		t.Fatalf("control frame: %q", got)
	}
	if strings.Contains(got, "id:") {
		t.Fatalf("control frame must not carry an id: %q", got)
	}
}
