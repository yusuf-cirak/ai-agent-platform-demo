// Sessions domain data layer. There is no GET /sessions list endpoint — the list
// is the `.sessions` array on GET /dashboard, so useSessions() shares that cache.
// Live streaming is the WS hook (useSessionWatch); these are the REST bits.
import { useMutation, useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { queryClient, queryKeys } from "@/lib/query";
import type { Dashboard, Session } from "@/types/api";
import type { Frame } from "@/lib/ws";

// POST /sessions body (bound to createSession in api.go). task required; the rest optional.
export interface CreateSessionBody {
  task: string;
  agent_id?: string;
  chat?: boolean;
  model?: string;      // chat attach: model for the ephemeral chat agent (ignored if agent_id set)
  skills?: string[];   // chat attach: skill ids
  knowledge?: string[]; // chat attach: kb ids
  rubric?: string;
  max_iterations?: number;
  /** images / PDFs sent with the first message (base64; validated server-side) */
  attachments?: { name: string; mime: string; data: string }[];
}

// Session list == dashboard.sessions. Same queryKey+queryFn as the Dashboard, so the
// cache is shared; `select` narrows to the array.
export function useSessions() {
  return useQuery({
    queryKey: queryKeys.dashboard,
    queryFn: () => api.get<Dashboard>("/dashboard"),
    select: (d) => d.sessions,
  });
}

// No by-id endpoint — read the one we already have from the dashboard cache.
export function useSession(id?: string): Session | undefined {
  const { data } = useSessions();
  return data?.find((s) => s.id === id);
}

// Persisted event replay (GET /sessions/{id}/events?after=seq). The WS hook already
// backfills from Postgres on connect (last_seq=0), so this is only for out-of-band history.
export function useSessionEvents(id?: string, afterSeq = 0) {
  return useQuery({
    queryKey: [...queryKeys.session(id ?? ""), "events", afterSeq] as const,
    queryFn: () => api.get<Frame[]>(`/sessions/${id}/events?after=${afterSeq}`),
    enabled: !!id,
  });
}

export function useCreateSession() {
  return useMutation({
    mutationFn: (body: CreateSessionBody) =>
      api.post<{ session_id: string; work_id: string }>("/sessions", body),
    onSuccess: (r) => {
      queryClient.invalidateQueries({ queryKey: queryKeys.dashboard });
      toast.success("Session launched");
      return r;
    },
    onError: (e: Error) => toast.error(e.message || "Failed to launch session"),
  });
}

export function useResumeSession() {
  return useMutation({
    mutationFn: (id: string) => api.post<unknown>(`/sessions/${id}/resume`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.dashboard });
      toast.success("Session resumed");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to resume session"),
  });
}

export function useFeedback(id: string) {
  return useMutation({
    mutationFn: (body: { rating: 1 | -1; comment?: string }) =>
      api.post<unknown>(`/sessions/${id}/feedback`, body),
    onSuccess: () => toast.success("Thanks for the feedback"),
    onError: (e: Error) => toast.error(e.message || "Failed to send feedback"),
  });
}
