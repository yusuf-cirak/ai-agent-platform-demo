package ws

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
)

// Attachments ride on inject_message as base64. The browser is untrusted, so the type
// allowlist and the size caps are enforced here before anything reaches a worker.
const (
	maxAttachments     = 4
	maxAttachmentBytes = 5 << 20 // decoded, all attachments of one message together
)

var attachmentMimes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "application/pdf": true,
}

// checkAttachments validates an inject_message payload's attachments and returns the payload
// to AUDIT: identical, minus the file bytes (the interventions table must not store uploads).
func checkAttachments(payload string) (audit string, err error) {
	var p map[string]json.RawMessage
	if json.Unmarshal([]byte(payload), &p) != nil || p["attachments"] == nil {
		return payload, nil // no attachments -> unchanged
	}
	var atts []struct {
		Name string `json:"name"`
		Mime string `json:"mime"`
		Data string `json:"data"`
	}
	if err := json.Unmarshal(p["attachments"], &atts); err != nil {
		return "", errors.New("attachments: must be a list of {name, mime, data}")
	}
	if len(atts) > maxAttachments {
		return "", fmt.Errorf("attachments: at most %d files per message", maxAttachments)
	}
	total := 0
	meta := make([]map[string]any, 0, len(atts))
	for _, a := range atts {
		if !attachmentMimes[a.Mime] {
			return "", fmt.Errorf("attachments: type %q not allowed (png, jpeg, gif, webp, pdf)", a.Mime)
		}
		raw, err := base64.StdEncoding.DecodeString(a.Data)
		if err != nil || len(raw) == 0 {
			return "", fmt.Errorf("attachments: %q is not valid base64", a.Name)
		}
		if total += len(raw); total > maxAttachmentBytes {
			return "", fmt.Errorf("attachments: over the %d MB limit", maxAttachmentBytes>>20)
		}
		meta = append(meta, map[string]any{"name": a.Name, "mime": a.Mime, "bytes": len(raw)})
	}
	p["attachments"], _ = json.Marshal(meta)
	out, _ := json.Marshal(p)
	return string(out), nil
}
