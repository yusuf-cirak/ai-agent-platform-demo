// Secrets domain data layer — the encrypted secrets vault. Mirrors agents/queries.ts.
// The value is write-only: no endpoint ever returns it, so it never enters the client.
import { useMutation, useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { queryClient, queryKeys } from "@/lib/query";

// Metadata only — bound to store.Secret JSON (value is never present).
export interface Secret {
  id: string;
  name: string;
  kind: string;
  created_at: string;
  updated_at: string;
}

// One audit-log row — bound to store.SecretAccess JSON.
export interface SecretAccess {
  name: string;
  agent_id: string;
  session_id: string;
  found: boolean;
  at: string;
}

export interface SecretBody {
  name: string;
  kind?: string;
  value: string;
}

export function useSecrets() {
  return useQuery({
    queryKey: queryKeys.secrets,
    queryFn: () => api.get<Secret[]>("/secrets"),
  });
}

export function useSecretAccess() {
  return useQuery({
    queryKey: queryKeys.secretAccess,
    queryFn: () => api.get<SecretAccess[]>("/secrets/access"),
  });
}

export function useCreateSecret() {
  return useMutation({
    mutationFn: (body: SecretBody) => api.post<{ id: string }>("/secrets", body),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.secrets });
      toast.success("Secret saved");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to save secret"),
  });
}

export function useDeleteSecret() {
  return useMutation({
    mutationFn: (id: string) => api.del<void>(`/secrets/${id}`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.secrets });
      toast.success("Secret deleted");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to delete secret"),
  });
}
