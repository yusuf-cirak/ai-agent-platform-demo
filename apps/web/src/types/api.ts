// Shared response types — bound to the Go control-plane JSON.

export interface Me {
  user: { id: string; email: string; name: string };
  memberships: { workspace_id: string; workspace_name: string; role: string }[];
  active_workspace?: string;
}

export interface Workspace {
  id: string;
  org_id: string;
  name: string;
  slug: string;
}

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

export interface Agent {
  id: string;
  org_id: string;
  workspace_id: string;
  name: string;
  system_prompt: string;
  model: string;
  reasoning_effort: string;
  color: string;
  icon: string;
  soul: string;
  group_id: string;
  group_name: string;
  group_color: string;
  tools: string[];
  knowledge: string[];
  connectors: { id: string; name: string; transport: string }[];
  skills: { id: string; name: string }[];
}

export interface CatalogEntry {
  key: string;
  name: string;
  icon: string;
  transport: string;
  url: string;
  params: { key: string; label: string; placeholder?: string; secret?: boolean }[];
  command?: string;
  description?: string;
}

export interface LoopReport {
  work_id: string;
  goal: string;
  status: string;
  tasks_total: number;
  tasks_done: number;
  sessions: number;
  total_tokens: number;
  cost_usd: number;
  live: boolean;
}

export interface AgentReport {
  agent_id: string;
  agent: string;
  sessions: number;
  completed: number;
  failed: number;
  total_tokens: number;
  cost_usd: number;
  tool_calls: number;
  avg_tokens: number;
  success_rate: number;
}

export interface DayPoint {
  date: string;
  sessions: number;
  total_tokens: number;
  cost_usd: number;
}

export const isRunning = (s: string) =>
  s === "running" || s === "active" || s === "in_progress";

// A gated tool call awaiting a human approve/reject (TopBar notification inbox).
export interface PendingApproval {
  session_id: string;
  agent_name: string;
  agent_color?: string;
  agent_icon?: string;
  tool: string;
  args_preview?: string;
  request_id: number;
  ts: string;
}
