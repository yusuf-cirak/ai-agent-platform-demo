// Thin fetch wrapper. Same-origin in dev (Vite proxies to the control plane), so the
// aap_session cookie rides along automatically — never store tokens client-side.
export class ApiError extends Error {
  constructor(public status: number, message: string) {
    super(message);
  }
}

async function req<T>(method: string, path: string, body?: unknown): Promise<T> {
  // All product routes are namespaced under /api (control plane reserves /api/control-plane/*).
  const res = await fetch("/api" + path, {
    method,
    credentials: "same-origin",
    headers: body !== undefined ? { "Content-Type": "application/json" } : undefined,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  if (!res.ok) {
    const text = await res.text().catch(() => res.statusText);
    throw new ApiError(res.status, text || res.statusText);
  }
  if (res.status === 204) return undefined as T;
  const ct = res.headers.get("content-type") || "";
  return (ct.includes("application/json") ? res.json() : res.text()) as Promise<T>;
}

export const api = {
  get: <T>(p: string) => req<T>("GET", p),
  post: <T>(p: string, body?: unknown) => req<T>("POST", p, body),
  del: <T>(p: string) => req<T>("DELETE", p),
};

// ── domain types (bound to the Go control-plane JSON) ──
export interface Session {
  id: string;
  agent_name: string;
  task: string;
  status: string;
  created_at: string;
  model: string;
  prompt_tokens: number;
  completion_tokens: number;
  total_tokens: number;
  tool_calls: number;
  cost_usd: number;
  trace_id: string;
  agent_color: string;
  agent_icon: string;
  agent_group: string;
  agent_group_color: string;
}
export interface AgentHealth {
  agent: string;
  sessions: number;
  tokens: number;
  cost_usd: number;
}
export interface Dashboard {
  sessions: Session[];
  agents: AgentHealth[];
  totals: { sessions: number; running: number; tokens: number; cost_usd: number };
}
export interface Me {
  user: { id: string; email: string; name: string };
  memberships: { workspace_id: string; workspace_name: string; role: string }[];
  active_workspace?: string;
}

export const isRunning = (s: string) => s === "running" || s === "active" || s === "in_progress";
