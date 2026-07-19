// Evals domain data layer — golden cases + LLM-judge scoring. Mirrors agents/queries.ts.
import { useMutation, useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { queryClient, queryKeys } from "@/lib/query";

// Bound to store.EvalCase JSON.
export interface EvalCase {
  id: string;
  agent_id: string;
  agent_name: string;
  task: string;
  rubric: string;
}

// Bound to store.EvalRun JSON. score is null until the LLM judge scores it.
export interface EvalRun {
  id: string;
  case_id: string;
  session_id: string;
  task: string;
  status: string; // session status
  score: number | null;
  verdict: string;
}

export interface EvalsPayload {
  cases: EvalCase[];
  runs: EvalRun[];
}

export interface CaseBody {
  agent_id: string;
  task: string;
  rubric: string;
}

export function useEvalCases() {
  return useQuery({
    queryKey: queryKeys.evals,
    queryFn: () => api.get<EvalCase[]>("/evals/cases"),
  });
}

// GET /evals — lazily judges completed-but-unscored runs, then returns {cases, runs}.
export function useEvalRuns() {
  return useQuery({
    queryKey: [...queryKeys.evals, "runs"] as const,
    queryFn: () => api.get<EvalsPayload>("/evals"),
  });
}

function invalidateEvals() {
  queryClient.invalidateQueries({ queryKey: queryKeys.evals });
}

export function useCreateCase() {
  return useMutation({
    mutationFn: (body: CaseBody) => api.post<{ id: string }>("/evals/cases", body),
    onSuccess: () => {
      invalidateEvals();
      toast.success("Eval case created");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to create case"),
  });
}

export function useDeleteCase() {
  return useMutation({
    mutationFn: (id: string) => api.del<void>(`/evals/cases/${id}`),
    onSuccess: () => {
      invalidateEvals();
      toast.success("Eval case deleted");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to delete case"),
  });
}

// POST /evals/run?agent=<id> — launches a session per matching case.
export function useRunEvals() {
  return useMutation({
    mutationFn: (agentID: string) =>
      api.post<{ launched: number }>(`/evals/run${agentID ? `?agent=${agentID}` : ""}`),
    onSuccess: (r) => {
      invalidateEvals();
      toast.success(r.launched ? `Launched ${r.launched} eval run(s)` : "No cases for that agent");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to run evals"),
  });
}
