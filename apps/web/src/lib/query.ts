import { QueryClient } from "@tanstack/react-query";

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 15_000,
      retry: 1,
      refetchOnWindowFocus: false,
    },
  },
});

// Query-key factory. Keys are arrays; parameterized domains are tuples.
export const queryKeys = {
  dashboard: ["dashboard"] as const,
  agents: ["agents"] as const,
  agent: (id: string) => ["agent", id] as const,
  connectors: ["connectors"] as const,
  catalog: (source: string) => ["catalog", source] as const,
  loops: ["loops"] as const,
  loop: (id: string) => ["loop", id] as const,
  sessions: ["sessions"] as const,
  session: (id: string) => ["session", id] as const,
  reports: {
    agents: ["reports", "agents"] as const,
    loops: ["reports", "loops"] as const,
    usage: ["reports", "usage"] as const,
  },
  me: ["me"] as const,
  workspaces: ["workspaces"] as const,
  members: (wsId: string) => ["members", wsId] as const,
  budget: ["budget"] as const,
  systemLimits: ["system-limits"] as const,
  search: (q: string) => ["search", q] as const,
  providers: ["providers"] as const,
  models: ["models"] as const,
  secrets: ["secrets"] as const,
  secretAccess: ["secrets", "access"] as const,
  kb: ["kb"] as const,
  skills: ["skills"] as const,
  triggers: ["triggers"] as const,
  evals: ["evals"] as const,
  groups: ["groups"] as const,
  governance: ["governance"] as const,
  approvals: ["approvals"] as const,
};
