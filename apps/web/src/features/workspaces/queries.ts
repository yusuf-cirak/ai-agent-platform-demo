// Workspaces & members domain data layer. Bound to the Go control-plane JSON
// (see api/workspaces_http.go, api/auth_http.go).
import { useMutation, useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import { api, ApiError } from "@/lib/api";
import { queryClient, queryKeys } from "@/lib/query";
import type { Me, Workspace } from "@/types/api";

// store.WorkspaceMember
export interface Member {
  user_id: string;
  email: string;
  name: string;
  role: string; // owner | admin | member | viewer
}

export const MEMBER_ROLES = ["admin", "member", "viewer"] as const;

export function useWorkspaces() {
  return useQuery({
    queryKey: queryKeys.workspaces,
    queryFn: () => api.get<Workspace[]>("/workspaces"),
  });
}

export function useMe() {
  return useQuery({
    queryKey: queryKeys.me,
    queryFn: () => api.get<Me>("/auth/me"),
  });
}

export function useCreateWorkspace() {
  return useMutation({
    mutationFn: (name: string) => api.post<{ id: string }>("/workspaces", { name }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.workspaces });
      toast.success("Workspace created");
    },
    onError: (e: ApiError) => toast.error(e.message || "Failed to create workspace"),
  });
}

export function useMembers(wsId: string | undefined) {
  return useQuery({
    queryKey: queryKeys.members(wsId ?? ""),
    queryFn: () => api.get<Member[]>(`/workspaces/${wsId}/members`),
    enabled: !!wsId,
  });
}

export function useAddMember(wsId: string) {
  return useMutation({
    mutationFn: (body: { email: string; role: string }) =>
      api.post<void>(`/workspaces/${wsId}/members`, body),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.members(wsId) });
      toast.success("Member invited");
    },
    onError: (e: ApiError) => toast.error(e.message || "Failed to invite member"),
  });
}

export function useRemoveMember(wsId: string) {
  return useMutation({
    mutationFn: (uid: string) =>
      api.del<void>(`/workspaces/${wsId}/members/${uid}`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.members(wsId) });
      toast.success("Member removed");
    },
    onError: (e: ApiError) => toast.error(e.message || "Failed to remove member"),
  });
}

// Switching the active workspace is driven by the X-Workspace-Id header
// (localStorage "aap_ws"); the POST syncs the server-side cookie for real-auth
// mode and is best-effort (dev-bypass may 403 on membership).
export function useSwitchWorkspace() {
  return useMutation({
    mutationFn: async (id: string) => {
      localStorage.setItem("aap_ws", id);
      await api.post<void>("/auth/workspace", { id }).catch(() => {});
    },
    onSuccess: () => {
      queryClient.invalidateQueries(); // scope changed — refetch everything
      toast.success("Workspace switched");
    },
  });
}
