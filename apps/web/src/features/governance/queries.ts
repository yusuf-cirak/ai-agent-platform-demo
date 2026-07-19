// Governance domain data layer — org settings, workspace budget, permission rules,
// and platform system limits. Bound to the Go control-plane JSON (see api/governance.go,
// api/workspace_budget.go, api/limits.go).
import { useMutation, useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import { api, ApiError } from "@/lib/api";
import { queryClient, queryKeys } from "@/lib/query";

// store.Settings
export interface Settings {
  budget_usd: number;
  gate_all: boolean;
  permission_mode: string; // auto | ask | readonly | plan
  loop_prompt: string;
  max_workers: number;
  max_loops: number;
  ops_model: string;
}

// store.Rule
export interface PermissionRule {
  id: string;
  effect: string; // allow | deny | ask
  pattern: string;
}

// GET /governance envelope
export interface Governance {
  settings: Settings;
  rules: PermissionRule[] | null;
  spend_usd: number;
}

export interface WorkspaceBudget {
  budget_usd: number;
  spent_usd: number;
}

export interface SystemLimits {
  max_workers: number;
  max_loops: number;
}

export const PERMISSION_MODES = ["auto", "ask", "readonly", "plan"] as const;
export const RULE_EFFECTS = ["allow", "deny", "ask"] as const;

export function useGovernance() {
  return useQuery({
    queryKey: queryKeys.governance,
    queryFn: () => api.get<Governance>("/governance"),
  });
}

// PUT /governance — the full settings body (admin). Rules are managed separately.
export function useSaveGovernance() {
  return useMutation({
    mutationFn: (body: Settings) => api.put<void>("/governance", body),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.governance });
      toast.success("Policy saved");
    },
    onError: (e: ApiError) => toast.error(e.message || "Failed to save policy"),
  });
}

export function useWorkspaceBudget() {
  return useQuery({
    queryKey: queryKeys.budget,
    queryFn: () => api.get<WorkspaceBudget>("/workspace/budget"),
  });
}

export function useSaveBudget() {
  return useMutation({
    mutationFn: (budget_usd: number) =>
      api.post<{ budget_usd: number }>("/workspace/budget", { budget_usd }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.budget });
      queryClient.invalidateQueries({ queryKey: queryKeys.governance });
      toast.success("Budget updated");
    },
    onError: (e: ApiError) => toast.error(e.message || "Failed to set budget"),
  });
}

// Permission rules live inside GET /governance (no dedicated list endpoint).
export function usePermissionRules() {
  const q = useGovernance();
  return { ...q, rules: q.data?.rules ?? [] };
}

export function useCreateRule() {
  return useMutation({
    mutationFn: (body: { pattern: string; effect: string }) =>
      api.post<{ id: string }>("/permission_rules", body),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.governance });
      toast.success("Rule added");
    },
    onError: (e: ApiError) => toast.error(e.message || "Failed to add rule"),
  });
}

export function useDeleteRule() {
  return useMutation({
    mutationFn: (id: string) => api.del<void>(`/permission_rules/${id}`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.governance });
      toast.success("Rule removed");
    },
    onError: (e: ApiError) => toast.error(e.message || "Failed to remove rule"),
  });
}

export function useSystemLimits() {
  return useQuery({
    queryKey: queryKeys.systemLimits,
    queryFn: () => api.get<SystemLimits>("/system/limits"),
  });
}

// PUT /system/limits — 403 unless AAP_SYSTEM_LIMITS_WRITABLE=1 (ops-managed, owner-only).
export function useSaveLimits() {
  return useMutation({
    mutationFn: (body: SystemLimits) => api.put<void>("/system/limits", body),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.systemLimits });
      toast.success("System limits saved");
    },
    onError: (e: ApiError) =>
      toast.error(e.message || "Failed to save system limits"),
  });
}
