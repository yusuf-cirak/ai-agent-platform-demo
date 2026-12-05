// Agents domain data layer — the repeatable CRUD pattern other domains copy.
// react-query hooks over the shared `api` client + `queryKeys` factory.
import { useMutation, useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { queryClient, queryKeys } from "@/lib/query";
import type { Agent } from "@/types/api";

// --- form-select shapes (bound to the Go store JSON) ---
export interface Group {
  id: string;
  org_id: string;
  name: string;
  color: string;
}
export interface ModelGroup {
  provider: string;
  label: string;
  icon: string;
  models: { id: string; name: string }[];
}
export interface KB {
  id: string;
  org_id: string;
  name: string;
  chunks: number;
}
export interface SkillItem {
  id: string;
  org_id: string;
  name: string;
  prompt: string;
  is_system: boolean;
}
export interface ConnectorRow {
  id: string;
  name: string;
  transport: string;
}

// Request body for POST/PUT /agents — bindings are arrays of ids.
export interface AgentBody {
  name: string;
  system_prompt: string;
  model: string;
  reasoning_effort: string;
  color: string;
  icon: string;
  soul: string;
  group_id: string;
  tools: string[];
  knowledge: string[];
  connectors: string[];
  skills: string[];
}

// --- agents ---
export function useAgents() {
  return useQuery({
    queryKey: queryKeys.agents,
    queryFn: () => api.get<Agent[]>("/agents"),
  });
}

export function useAgent(id?: string) {
  return useQuery({
    queryKey: queryKeys.agent(id ?? ""),
    queryFn: () => api.get<Agent>(`/agents/${id}`),
    enabled: !!id,
  });
}

// Invalidate agent lists + the dashboard (agent health / sessions derive from them).
function invalidateAgents() {
  queryClient.invalidateQueries({ queryKey: queryKeys.agents });
  queryClient.invalidateQueries({ queryKey: queryKeys.dashboard });
}

export function useCreateAgent() {
  return useMutation({
    mutationFn: (body: AgentBody) => api.post<{ id: string }>("/agents", body),
    onSuccess: () => {
      invalidateAgents();
      toast.success("Agent created");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to create agent"),
  });
}

export function useUpdateAgent(id: string) {
  return useMutation({
    mutationFn: (body: AgentBody) => api.put<{ id: string }>(`/agents/${id}`, body),
    onSuccess: () => {
      invalidateAgents();
      queryClient.invalidateQueries({ queryKey: queryKeys.agent(id) });
      toast.success("Agent saved");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to save agent"),
  });
}

export function useDeleteAgent() {
  return useMutation({
    mutationFn: (id: string) => api.del<void>(`/agents/${id}`),
    onSuccess: () => {
      invalidateAgents();
      toast.success("Agent deleted");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to delete agent"),
  });
}

// --- lookups for the form's selects ---
export function useGroups() {
  return useQuery({ queryKey: queryKeys.groups, queryFn: () => api.get<Group[]>("/groups") });
}
export function useModels() {
  return useQuery({ queryKey: queryKeys.models, queryFn: () => api.get<ModelGroup[]>("/models") });
}
export function useConnectorsList() {
  return useQuery({ queryKey: queryKeys.connectors, queryFn: () => api.get<ConnectorRow[]>("/connectors") });
}
export function useKBs() {
  return useQuery({ queryKey: queryKeys.kb, queryFn: () => api.get<KB[]>("/kb") });
}
export function useSkillsList() {
  return useQuery({ queryKey: queryKeys.skills, queryFn: () => api.get<SkillItem[]>("/skills") });
}
