package api

import "testing"

func TestRenderTaskItem(t *testing.T) {
	item := map[string]any{"ts": "300", "text": "hello", "user": "U1"}
	got := renderTaskItem("New Slack msg from {{item.user}}: {{item.text}}", item)
	if got != "New Slack msg from U1: hello" {
		t.Fatalf("field render: %q", got)
	}
	// {{item}} injects the whole item as JSON
	whole := renderTaskItem("Handle: {{item}}", map[string]any{"ts": "1"})
	if whole != `Handle: {"ts":"1"}` {
		t.Fatalf("whole-item render: %q", whole)
	}
}
