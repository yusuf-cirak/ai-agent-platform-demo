package connectors

import "testing"

var slackTrigger = TriggerSpec{
	Name: "new_message", Type: "polling",
	HTTP: RecipeHTTP{Method: "GET", Path: "/conversations.history",
		Headers: map[string]string{"Authorization": "Bearer {{auth.access_token}}"},
		Query:   map[string]string{"channel": "{{channel}}"}},
	Items: "$.messages", Dedup: map[string]string{"by": "ts"},
}

func TestPollDedupeAndTemplate(t *testing.T) {
	var gotURL, gotAuth string
	httpDo := func(method, url string, h map[string]string) ([]byte, error) {
		gotURL, gotAuth = url, h["Authorization"]
		return []byte(`{"messages":[{"ts":"100","text":"a"},{"ts":"200","text":"b"},{"ts":"300","text":"c"}]}`), nil
	}
	auth := map[string]any{"access_token": "xoxb-1"}
	params := map[string]any{"channel": "C1"}

	// first poll with cursor "200" -> only ts 300 is new; cursor advances to 300
	items, cur, err := Poll("https://slack.com/api", slackTrigger, auth, params, "200", httpDo)
	if err != nil {
		t.Fatal(err)
	}
	if gotURL != "https://slack.com/api/conversations.history?channel=C1" {
		t.Fatalf("url templating: %s", gotURL)
	}
	if gotAuth != "Bearer xoxb-1" {
		t.Fatalf("auth header: %s", gotAuth)
	}
	if len(items) != 1 || items[0]["ts"] != "300" {
		t.Fatalf("dedupe: want [300], got %+v", items)
	}
	if cur != "300" {
		t.Fatalf("cursor: want 300, got %s", cur)
	}

	// empty cursor (first run) -> all items new
	items, cur, _ = Poll("https://slack.com/api", slackTrigger, auth, params, "", httpDo)
	if len(items) != 3 || cur != "300" {
		t.Fatalf("first run: want 3 items + cursor 300, got %d / %s", len(items), cur)
	}

	// re-poll at cursor 300 -> nothing new
	items, cur, _ = Poll("https://slack.com/api", slackTrigger, auth, params, "300", httpDo)
	if len(items) != 0 || cur != "300" {
		t.Fatalf("no-new: want 0 items + cursor 300, got %d / %s", len(items), cur)
	}
}
