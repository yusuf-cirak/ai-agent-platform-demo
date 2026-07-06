package provider

// OpsModel picks the model + credential for platform ops (planner / grader / eval). opsModel is
// the tenant's org setting; empty falls back to envDefault. getSecret reads a tenant secret by
// name. Shared by the api package (tenantOpsModel) and the gRPC runtime server (grader), so the
// resolution logic lives in exactly one place.
func OpsModel(opsModel, envDefault string, getSecret func(name string) (string, bool)) (string, ModelCredential) {
	m := opsModel
	if m == "" {
		m = envDefault
	}
	cred := ModelCredential{Model: m}
	if prov := ProviderOf(m); prov != "" {
		if key, ok := getSecret("byok:" + prov); ok && key != "" {
			cred.APIKey = key
		}
	}
	return m, cred
}
