// Billing data layer — usage display only. No subscription endpoint exists yet
// (Lemon Squeezy / Clerk Billing wires later); plan is hardcoded "Free" in the UI.
import { useQuery } from "@tanstack/react-query";
import { api } from "@/lib/api";
import { queryKeys } from "@/lib/query";
import type { AgentReport, Dashboard, DayPoint } from "@/types/api";

// Budget (budget vs spend) is governance's — reuse it, don't duplicate.
export { useWorkspaceBudget } from "@/features/governance/queries";

export function useDashboard() {
  return useQuery({
    queryKey: queryKeys.dashboard,
    queryFn: () => api.get<Dashboard>("/dashboard"),
  });
}

export function useUsageTrend(days = 30) {
  return useQuery({
    queryKey: [...queryKeys.reports.usage, days],
    queryFn: () => api.get<DayPoint[]>(`/reports/timeseries?days=${days}`),
  });
}

export function useAgentUsage() {
  return useQuery({
    queryKey: queryKeys.reports.agents,
    queryFn: () => api.get<AgentReport[]>("/reports/agents"),
  });
}
