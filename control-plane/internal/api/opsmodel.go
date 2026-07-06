package api

import (
	"context"

	"aapcp/internal/provider"
)

// tenantOpsModel loads the org's ops_model setting and resolves its credential via the shared
// pure helper provider.OpsModel (the same one the gRPC grader uses). Empty setting -> env
// OPS_MODEL_DEFAULT (default "auto") with the platform key.
func (a *API) tenantOpsModel(ctx context.Context, orgID string) (string, provider.ModelCredential) {
	s, _ := a.store.GetSettings(ctx, orgID)
	return provider.OpsModel(s.OpsModel, envOr("OPS_MODEL_DEFAULT", "auto"), func(name string) (string, bool) {
		return a.store.GetSecretValue(ctx, orgID, name)
	})
}
