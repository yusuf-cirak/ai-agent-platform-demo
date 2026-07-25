// Providers domain data layer — BYOK API-key manager. Mirrors agents/queries.ts.
// The catalog never returns the key itself; `configured` just says whether one is saved.
import { useMutation, useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { queryClient, queryKeys } from "@/lib/query";

// Bound to providers.go listProviders JSON.
export interface Provider {
  name: string;
  label: string;
  signup_url: string;
  configured: boolean;
  verified: boolean; // last live ping of the saved key succeeded
}

export interface TestResult {
  ok: boolean;
  detail: string;
}

export function useProviders() {
  return useQuery({
    queryKey: queryKeys.providers,
    queryFn: () => api.get<Provider[]>("/providers"),
  });
}

// Saving a BYOK key can unlock new models — invalidate both.
function invalidateProviders() {
  queryClient.invalidateQueries({ queryKey: queryKeys.providers });
  queryClient.invalidateQueries({ queryKey: queryKeys.models });
}

export function useSaveKey(name: string) {
  return useMutation({
    mutationFn: (key: string) =>
      api.post<{ configured: boolean; verified: boolean; detail?: string }>(`/providers/${name}`, { key }),
    onSuccess: (r) => {
      invalidateProviders();
      if (r.verified) toast.success("Key saved & verified");
      else toast.warning(`Key saved but not verified${r.detail ? `: ${r.detail}` : ""}`);
    },
    onError: (e: Error) => toast.error(e.message || "Failed to save key"),
  });
}

// Validate a key via a 1-token LiteLLM ping. Non-invalidating — returns {ok,detail}
// to render inline. The backend pings the key supplied in the body (not the stored one),
// so pass the typed key when testing before save.
export function useTestProvider(name: string) {
  return useMutation({
    mutationFn: (key?: string) =>
      api.post<TestResult>(`/providers/${name}/test`, key ? { key } : {}),
    onSuccess: (_r, key) => {
      // Testing the STORED key (no typed key) persists verified server-side -> refresh the list
      // so the card's verified badge updates. Dialog tests (typed key) don't persist.
      if (!key) invalidateProviders();
    },
    onError: (e: Error) => toast.error(e.message || "Test failed"),
  });
}

export function useDeleteKey(name: string) {
  return useMutation({
    mutationFn: () => api.del<{ configured: boolean }>(`/providers/${name}`),
    onSuccess: () => {
      invalidateProviders();
      toast.success("Key removed");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to remove key"),
  });
}
