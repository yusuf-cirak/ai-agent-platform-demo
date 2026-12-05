package ws

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestCheckAttachments(t *testing.T) {
	b64 := func(n int) string { return base64.StdEncoding.EncodeToString(make([]byte, n)) }

	// no attachments -> untouched
	if got, err := checkAttachments(`{"message":"hi"}`); err != nil || got != `{"message":"hi"}` {
		t.Fatalf("plain message changed: %q %v", got, err)
	}
	// valid: audit copy keeps metadata, drops the bytes
	data := b64(1000)
	audit, err := checkAttachments(`{"message":"see","attachments":[{"name":"a.png","mime":"image/png","data":"` + data + `"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(audit, data) || !strings.Contains(audit, `"bytes":1000`) || !strings.Contains(audit, `"message":"see"`) {
		t.Fatalf("audit payload wrong: %s", audit)
	}
	bad := map[string]string{
		"type":   `{"attachments":[{"name":"x.html","mime":"text/html","data":"` + b64(10) + `"}]}`,
		"svg":    `{"attachments":[{"name":"x.svg","mime":"image/svg+xml","data":"` + b64(10) + `"}]}`,
		"base64": `{"attachments":[{"name":"x.png","mime":"image/png","data":"!!!"}]}`,
		"empty":  `{"attachments":[{"name":"x.png","mime":"image/png","data":""}]}`,
		"shape":  `{"attachments":"nope"}`,
		"size":   `{"attachments":[{"name":"x.pdf","mime":"application/pdf","data":"` + b64(maxAttachmentBytes+1) + `"}]}`,
		"count": `{"attachments":[` + strings.Repeat(`{"name":"x.png","mime":"image/png","data":"`+b64(4)+`"},`, 4) +
			`{"name":"x.png","mime":"image/png","data":"` + b64(4) + `"}]}`,
	}
	for name, p := range bad {
		if _, err := checkAttachments(p); err == nil {
			t.Errorf("%s: expected rejection", name)
		}
	}
}
