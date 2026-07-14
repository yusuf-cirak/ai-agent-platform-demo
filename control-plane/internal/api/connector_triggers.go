package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"aapcp/internal/connectors"
	"aapcp/internal/store"
)

// connTriggerConfig is packed into a connector trigger's task_template (JSON). It carries everything
// PollConnectorTrigger needs — no extra lookups for name/org.
type connTriggerConfig struct {
	ConnectorID string         `json:"connector_id"`
	Slug        string         `json:"slug"`         // manifest slug
	TriggerName string         `json:"trigger_name"` // which manifest trigger
	OrgID       string         `json:"org_id"`       // for secret/oauth resolution
	Params      map[string]any `json:"params"`       // e.g. {"channel":"C1"}
	Task        string         `json:"task"`         // task template for launched agents ({{item...}} allowed)
}

// PollConnectorTrigger is the engine PollFunc for kind='connector' triggers: resolve the connector's
// auth, poll the manifest trigger, render one task per NEW item, persist the dedupe cursor.
func (a *API) PollConnectorTrigger(ctx context.Context, d store.DueCron) ([]string, error) {
	var cfg connTriggerConfig
	if err := json.Unmarshal([]byte(d.TaskTemplate), &cfg); err != nil {
		return nil, fmt.Errorf("connector trigger %s: bad config: %w", d.ID, err)
	}
	m := appManifestFull(cfg.Slug)
	if m == nil {
		return nil, fmt.Errorf("connector trigger %s: unknown manifest %q", d.ID, cfg.Slug)
	}
	var spec *connectors.TriggerSpec
	for i := range m.Triggers {
		if m.Triggers[i].Name == cfg.TriggerName {
			spec = &m.Triggers[i]
			break
		}
	}
	if spec == nil {
		return nil, fmt.Errorf("connector trigger %s: no trigger %q in %s", d.ID, cfg.TriggerName, cfg.Slug)
	}

	// resolve the connector's auth mapping -> concrete credential dict (audited, like GetAgent)
	auth := map[string]any{}
	if headers, _, err := a.store.ConnectorAuth(ctx, cfg.ConnectorID); err == nil {
		for k, tmpl := range headers {
			auth[k] = a.store.ResolveSecretsAudited(ctx, cfg.OrgID, "", "", tmpl)
		}
	}

	items, newCursor, err := connectors.Poll(m.BaseURL, *spec, auth, cfg.Params, d.Cursor, connectorEgressHTTP)
	if err != nil {
		return nil, err
	}
	_ = a.store.SetTriggerCursor(ctx, d.ID, newCursor)

	tasks := make([]string, 0, len(items))
	for _, it := range items {
		tasks = append(tasks, renderTaskItem(cfg.Task, it))
	}
	return tasks, nil
}

// renderTaskItem substitutes {{item.<field>}} in the task template with the polled item's fields.
func renderTaskItem(task string, item map[string]any) string {
	out := task
	for k, v := range item {
		out = strings.ReplaceAll(out, "{{item."+k+"}}", fmt.Sprint(v))
	}
	if b, err := json.Marshal(item); err == nil {
		out = strings.ReplaceAll(out, "{{item}}", string(b))
	}
	return out
}

// connectorEgressHTTP is the poller's HTTP getter. The base_url comes from a first-party bundled
// manifest (not user input), so only the templated scheme is validated here (https/http).
func connectorEgressHTTP(method, url string, headers map[string]string) ([]byte, error) {
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return nil, fmt.Errorf("connector poll: url must be http(s)")
	}
	return connectors.DefaultHTTP(method, url, headers)
}
