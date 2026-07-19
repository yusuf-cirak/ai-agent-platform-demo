// Loops (multi-agent work DAG) data layer. Backend calls a loop a "work"; work_id == loop id.
// List is the per-loop report (GET /reports/loops); detail + graph are the by-id reads.
import { useMutation, useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { queryClient, queryKeys } from "@/lib/query";

// --- shapes (bound to the Go store JSON) ---
export interface LoopReport {
  work_id: string;
  goal: string;
  status: string;
  tasks_total: number;
  tasks_done: number;
  sessions: number;
  prompt_tokens: number;
  completion_tokens: number;
  total_tokens: number;
  cost_usd: number;
  live: boolean;
}

export interface LoopTask {
  id: string;
  work_id: string;
  agent_id: string;
  agent_name: string;
  title: string;
  depends_on: string[];
  status: string;
}

export interface Loop {
  id: string;
  org_id: string;
  goal: string;
  status: string;
  tasks: LoopTask[];
}

// GraphNode: note task_id (not id) + agent_name, and depends_on holds edges (no separate edge list).
export interface GraphNode {
  task_id: string;
  title: string;
  agent_name: string;
  status: string;
  depends_on: string[];
  session_id: string;
  tokens: number;
  tool_calls: number;
}

export interface LoopGraph {
  goal: string;
  status: string;
  nodes: GraphNode[];
}

// A loop is "live" while it's actively scheduling — poll the detail + graph in that window.
export function isLoopLive(status?: string): boolean {
  return status === "running" || status === "active" || status === "in_progress";
}

// --- reads ---
export function useLoops() {
  return useQuery({
    queryKey: queryKeys.reports.loops,
    queryFn: () => api.get<LoopReport[]>("/reports/loops"),
  });
}

// Both reads self-poll while the loop is live (status carries on Loop + LoopGraph),
// so the DAG animates as tasks complete and stops polling once it's terminal.
export function useLoop(id?: string) {
  return useQuery({
    queryKey: queryKeys.loop(id ?? ""),
    queryFn: () => api.get<Loop>(`/loops/${id}`),
    enabled: !!id,
    refetchInterval: (q) => (isLoopLive(q.state.data?.status) ? 4000 : false),
  });
}

export function useLoopGraph(id?: string) {
  return useQuery({
    queryKey: [...queryKeys.loop(id ?? ""), "graph"] as const,
    queryFn: () => api.get<LoopGraph>(`/loops/${id}/graph`),
    enabled: !!id,
    refetchInterval: (q) => (isLoopLive(q.state.data?.status) ? 4000 : false),
  });
}

// Invalidate every view of a loop: its detail, its graph, and the report list.
function invalidateLoop(id?: string) {
  queryClient.invalidateQueries({ queryKey: queryKeys.reports.loops });
  if (id) queryClient.invalidateQueries({ queryKey: queryKeys.loop(id) });
}

// --- mutations ---
export function useCreateLoop() {
  return useMutation({
    mutationFn: (goal: string) => api.post<{ id: string }>("/loops", { goal }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.reports.loops });
      toast.success("Loop created");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to create loop"),
  });
}

export interface AddTaskBody {
  title: string;
  agent_id: string;
  depends_on: string[];
}
export function useAddTask(loopId: string) {
  return useMutation({
    mutationFn: (body: AddTaskBody) => api.post<{ id: string }>(`/loops/${loopId}/tasks`, body),
    onSuccess: () => {
      invalidateLoop(loopId);
      toast.success("Task added");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to add task"),
  });
}

export function usePlanLoop(loopId: string) {
  return useMutation<unknown, Error, boolean>({
    mutationFn: (autoRun) => api.post<unknown>(`/loops/${loopId}/plan`, { auto_run: autoRun }),
    onSuccess: () => {
      invalidateLoop(loopId);
      toast.success("Goal planned into a task DAG");
    },
    onError: (e: Error) => toast.error(e.message || "Planning failed"),
  });
}

export function useStartLoop(loopId: string) {
  return useMutation({
    mutationFn: () => api.post<unknown>(`/loops/${loopId}/start`),
    onSuccess: () => {
      invalidateLoop(loopId);
      toast.success("Loop started");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to start loop"),
  });
}

export function useForkLoop(loopId: string) {
  return useMutation({
    mutationFn: () => api.post<{ id: string }>(`/loops/${loopId}/fork`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.reports.loops });
      toast.success("Loop forked");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to fork loop"),
  });
}

export function useRollbackTask(loopId: string) {
  return useMutation({
    mutationFn: (taskId: string) => api.post<unknown>(`/loops/${loopId}/tasks/${taskId}/rollback`),
    onSuccess: () => {
      invalidateLoop(loopId);
      toast.success("Task rolled back — re-running from here");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to roll back task"),
  });
}
