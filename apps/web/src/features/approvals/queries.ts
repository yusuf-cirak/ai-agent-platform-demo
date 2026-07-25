// Pending-approval inbox: gated tool calls awaiting a human decision across the workspace's
// live sessions. Polled so the TopBar bell badge stays current.
import { useQuery } from "@tanstack/react-query";
import { api } from "@/lib/api";
import { queryKeys } from "@/lib/query";
import type { PendingApproval } from "@/types/api";

export function usePendingApprovals() {
  return useQuery({
    queryKey: queryKeys.approvals,
    queryFn: () => api.get<PendingApproval[]>("/approvals"),
    refetchInterval: 5000,
    staleTime: 0,
  });
}
