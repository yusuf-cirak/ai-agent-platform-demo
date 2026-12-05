// Pure frame → transcript reducer. Folds the ordered WS/event frame stream into
// renderable items. Kept pure + typed so the live view just maps over the result.
//
// Frame payload shapes (from apps/worker/worker: events.py, loop.py, tools.py):
//   StreamDelta   { turn, text }                     -> append to the open assistant bubble
//   StepCompleted { turn, assistant, usage, answer } -> finalize the bubble (authoritative text)
//   ToolRequested { request_id, tool, args, gated, decision, read_only, invalid?, ask_user? }
//   ToolExecuted  { request_id, tool, result | error }
//   HumanIntervention { action, request_id? }        -> resolves a tool gate
//   PlanCreated { model, tools } | { steps }         -> system line
//   TaskStarted/Completed/Failed/Suspended, OutcomeEvaluation -> system line
import type { Frame } from "@/lib/ws";

export interface Usage {
  prompt_tokens?: number;
  completion_tokens?: number;
  total_tokens?: number;
}

export interface AssistantItem {
  kind: "assistant";
  id: string;
  turn?: number;
  text: string;
  streaming: boolean;
  usage?: Usage;
  answer?: boolean;
}

export interface ToolItem {
  kind: "tool";
  id: string;
  requestId?: number;
  tool: string;
  args?: unknown;
  gated: boolean;
  decision?: string;
  readOnly?: boolean;
  invalid?: boolean;
  askUser?: boolean;
  status: "requested" | "executed";
  result?: unknown;
  error?: string;
  intervention?: string; // set once a HumanIntervention resolves the gate
}

export type SystemTone = "info" | "success" | "danger" | "warn" | "muted";
export interface SystemItem {
  kind: "system";
  id: string;
  label: string;
  detail?: string;
  tone: SystemTone;
}

export type TranscriptItem = AssistantItem | ToolItem | SystemItem;

export function usageTotal(u?: Usage): number {
  if (!u) return 0;
  if (typeof u.total_tokens === "number") return u.total_tokens;
  return (u.prompt_tokens ?? 0) + (u.completion_tokens ?? 0);
}

/** True if this tool card is a gate still awaiting a controller decision. */
export function isAwaitingApproval(t: ToolItem): boolean {
  return (
    t.kind === "tool" &&
    t.gated &&
    !t.askUser &&
    !t.invalid &&
    t.status === "requested" &&
    !t.intervention
  );
}

export function buildTranscript(frames: Frame[]): TranscriptItem[] {
  const items: TranscriptItem[] = [];
  const toolByReq = new Map<number, ToolItem>();
  let openAssistant: AssistantItem | null = null;

  const sys = (id: string, label: string, tone: SystemTone, detail?: string) =>
    items.push({ kind: "system", id, label, tone, detail });

  for (const f of frames) {
    const p = (f.payload ?? {}) as Record<string, any>;
    switch (f.type) {
      case "StreamDelta": {
        const text = String(p.text ?? p.delta ?? "");
        if (!openAssistant) {
          openAssistant = {
            kind: "assistant",
            id: `a-${f.seq}`,
            turn: p.turn,
            text: "",
            streaming: true,
          };
          items.push(openAssistant);
        }
        openAssistant.text += text;
        break;
      }
      case "StepCompleted": {
        // real loop: {turn, assistant, usage}; mock plan loop: {step, description, result}
        const content = String(p.assistant ?? p.description ?? "");
        if (openAssistant) {
          if (content) openAssistant.text = content;
          openAssistant.streaming = false;
          openAssistant.usage = p.usage;
          openAssistant.answer = p.answer;
          openAssistant = null;
        } else {
          items.push({
            kind: "assistant",
            id: `a-${f.seq}`,
            turn: p.turn,
            text: content,
            streaming: false,
            usage: p.usage,
            answer: p.answer,
          });
        }
        break;
      }
      case "ToolRequested": {
        openAssistant = null; // a tool call ends the current bubble
        const t: ToolItem = {
          kind: "tool",
          id: `t-${f.seq}`,
          requestId: p.request_id,
          tool: String(p.tool ?? ""),
          args: p.args,
          gated: !!p.gated,
          decision: p.decision,
          readOnly: p.read_only,
          invalid: p.invalid,
          askUser: p.ask_user,
          status: "requested",
        };
        if (typeof p.request_id === "number") toolByReq.set(p.request_id, t);
        items.push(t);
        break;
      }
      case "ToolExecuted": {
        const existing =
          typeof p.request_id === "number" ? toolByReq.get(p.request_id) : undefined;
        if (existing) {
          existing.status = "executed";
          existing.result = p.result;
          existing.error = p.error;
        } else {
          items.push({
            kind: "tool",
            id: `t-${f.seq}`,
            requestId: p.request_id,
            tool: String(p.tool ?? ""),
            gated: false,
            status: "executed",
            result: p.result,
            error: p.error,
          });
        }
        break;
      }
      case "HumanIntervention": {
        const t =
          typeof p.request_id === "number" ? toolByReq.get(p.request_id) : undefined;
        if (t) t.intervention = String(p.action ?? "");
        sys(`s-${f.seq}`, `Human: ${p.action ?? "intervention"}`, "warn", p.feedback);
        break;
      }
      case "PlanCreated": {
        const detail = Array.isArray(p.steps)
          ? p.steps.join(" → ")
          : p.model
            ? `${p.model}${Array.isArray(p.tools) && p.tools.length ? ` · ${p.tools.length} tools` : ""}`
            : undefined;
        sys(`s-${f.seq}`, "Plan created", "muted", detail);
        break;
      }
      case "TaskStarted":
        sys(`s-${f.seq}`, "Task started", "info", p.task);
        break;
      case "OutcomeEvaluation":
        sys(
          `s-${f.seq}`,
          `Graded #${p.iteration}: ${p.satisfied ? "passed" : "retry"} (score ${p.score})`,
          p.satisfied ? "success" : "warn",
          p.feedback,
        );
        break;
      case "TaskCompleted":
        sys(`s-${f.seq}`, "Task completed", "success", p.summary);
        break;
      case "TaskFailed":
        sys(`s-${f.seq}`, "Task failed", "danger", p.error);
        break;
      case "TaskSuspended":
        sys(`s-${f.seq}`, "Task suspended (resumable)", "warn", p.reason ?? p.error);
        break;
      // StoreMemory + anything else is internal plumbing — don't render.
      default:
        break;
    }
  }
  return items;
}

export interface Todo {
  content: string;
  status: "pending" | "in_progress" | "completed";
}

/** The agent's current plan = the args of its latest todo_write call (it resends the full list). */
export function latestTodos(frames: Frame[]): Todo[] {
  for (let i = frames.length - 1; i >= 0; i--) {
    const f = frames[i];
    const p = (f.payload ?? {}) as Record<string, any>;
    if (f.type === "ToolRequested" && p.tool === "todo_write" && !p.invalid) {
      return Array.isArray(p.args?.todos) ? (p.args.todos as Todo[]) : [];
    }
  }
  return [];
}

// Live tokens = sum of usage across finalized assistant steps.
export function liveTokens(items: TranscriptItem[]): number {
  let n = 0;
  for (const it of items) if (it.kind === "assistant") n += usageTotal(it.usage);
  return n;
}
