// Triggers domain data layer — cron/webhook/connector automations. Mirrors agents/queries.ts.
import { useMutation, useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { queryClient, queryKeys } from "@/lib/query";

export type TriggerKind = "cron" | "webhook" | "connector";

// Bound to store.Trigger JSON.
export interface Trigger {
  id: string;
  agent_id: string;
  agent_name: string;
  name: string;
  kind: TriggerKind;
  spec: string;
  task_template: string;
  secret: string; // non-empty for webhook triggers
  enabled: boolean;
  last_run: string; // "YYYY-MM-DD HH:MM" or ""
  next_run: string;
}

// POST /triggers — fields used depend on `kind` (see createTrigger handler).
export interface TriggerBody {
  name: string;
  kind: TriggerKind;
  agent_id: string;
  task_template: string;
  spec?: string; // cron + connector poll schedule
  connector_id?: string; // connector only
  slug?: string;
  trigger_name?: string;
  params?: Record<string, unknown>;
}

export function useTriggers() {
  return useQuery({
    queryKey: queryKeys.triggers,
    queryFn: () => api.get<Trigger[]>("/triggers"),
  });
}

function invalidateTriggers() {
  queryClient.invalidateQueries({ queryKey: queryKeys.triggers });
}

export function useCreateTrigger() {
  return useMutation({
    mutationFn: (body: TriggerBody) => api.post<{ id: string; secret: string }>("/triggers", body),
    onSuccess: () => {
      invalidateTriggers();
      toast.success("Trigger created");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to create trigger"),
  });
}

export function useDeleteTrigger() {
  return useMutation({
    mutationFn: (id: string) => api.del<void>(`/triggers/${id}`),
    onSuccess: () => {
      invalidateTriggers();
      toast.success("Trigger deleted");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to delete trigger"),
  });
}

// toggle: enable/disable + recompute next_run (pass spec so a re-enabled cron reschedules).
export function useToggleTrigger() {
  return useMutation({
    mutationFn: (v: { id: string; enabled: boolean; spec: string }) =>
      api.post<void>(`/triggers/${v.id}/toggle`, { enabled: v.enabled, spec: v.spec }),
    onSuccess: () => invalidateTriggers(),
    onError: (e: Error) => toast.error(e.message || "Failed to toggle trigger"),
  });
}
