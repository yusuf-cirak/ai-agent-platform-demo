import { useEffect, useMemo, useRef, useState } from "react";
import { useParams, Link } from "react-router-dom";
import { toast } from "sonner";
import {
  ArrowLeft,
  ExternalLink,
  Pause,
  Play,
  Square,
  ThumbsDown,
  ThumbsUp,
  Send,
  Hand,
} from "lucide-react";
import { AgentAvatar } from "@/components/primitives/AgentAvatar";
import { StatusBadge } from "@/components/primitives/StatusBadge";
import { MetricNumber } from "@/components/primitives/MetricNumber";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import { isRunning } from "@/types/api";
import { useSessionWatch, type WatchStatus } from "@/lib/ws";
import { useSession, useFeedback, useResumeSession } from "./queries";
import {
  buildTranscript,
  isAwaitingApproval,
  liveTokens,
  type SystemTone,
  type ToolItem,
  type TranscriptItem,
} from "./transcript";

const TONE_VAR: Record<SystemTone, string> = {
  info: "var(--info)",
  success: "var(--success)",
  danger: "var(--danger)",
  warn: "var(--warn)",
  muted: "var(--muted-foreground)",
};

const CONN: Record<WatchStatus, { tone: SystemTone; label: string }> = {
  connecting: { tone: "warn", label: "Connecting" },
  open: { tone: "success", label: "Live" },
  closed: { tone: "danger", label: "Disconnected" },
};

export function SessionWatch() {
  const { id } = useParams<{ id: string }>();
  const session = useSession(id);
  const { frames, status, role, send } = useSessionWatch(id ?? null);
  const isController = role === "controller";

  const items = useMemo(() => buildTranscript(frames), [frames]);
  const tokens = liveTokens(items) || session?.total_tokens || 0;

  const bottomRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: "smooth", block: "end" });
  }, [items.length, frames.length]);

  // Toast when a gated tool starts awaiting approval (dedupe by request id).
  const toasted = useRef<Set<number>>(new Set());
  useEffect(() => {
    for (const it of items) {
      if (it.kind !== "tool" || !isAwaitingApproval(it)) continue;
      const rid = it.requestId;
      if (rid == null || toasted.current.has(rid)) continue;
      toasted.current.add(rid);
      toast.warning(`${session?.agent_name ?? "Agent"} needs approval`, {
        description: `${it.tool} — awaiting your decision`,
      });
    }
  }, [items, session?.agent_name]);

  const sessionStatus = session?.status ?? (status === "open" ? "running" : "unknown");
  const completed = !!session && !isRunning(session.status);

  return (
    <div className="flex h-[calc(100vh-8rem)] flex-col gap-4">
      {/* Header */}
      <div className="flex flex-wrap items-center gap-3">
        <Button asChild variant="ghost" size="sm" className="-ml-2">
          <Link to="/sessions">
            <ArrowLeft className="size-4" /> Sessions
          </Link>
        </Button>
        <AgentAvatar
          name={session?.agent_name ?? "agent"}
          color={session?.agent_color}
          icon={session?.agent_icon}
          size="lg"
          live={isRunning(sessionStatus)}
        />
        <div className="min-w-0">
          <div className="truncate font-medium">{session?.agent_name ?? "Session"}</div>
          <div className="truncate font-mono text-xs text-muted-foreground">{id}</div>
        </div>
        <StatusBadge status={sessionStatus} />
        <ConnPill status={status} />
        <div className="ml-auto flex items-center gap-4 text-sm">
          <span className="flex items-center gap-1.5 text-muted-foreground">
            tokens <MetricNumber value={tokens} variant="tokens" className="text-foreground" />
          </span>
          <span className="flex items-center gap-1.5 text-muted-foreground">
            cost
            <MetricNumber
              value={session?.cost_usd ?? 0}
              variant="cost"
              className="text-foreground"
            />
          </span>
          {session?.trace_id && (
            <a
              className="inline-flex items-center gap-1 text-xs text-[var(--info)] hover:underline"
              href={`http://localhost:16686/trace/${session.trace_id}`}
              target="_blank"
              rel="noreferrer"
            >
              trace <ExternalLink className="size-3" />
            </a>
          )}
        </div>
      </div>

      {/* Transcript */}
      <div className="min-h-0 flex-1 space-y-3 overflow-y-auto rounded-xl border bg-card/40 p-4">
        {items.length === 0 ? (
          <div className="grid h-full place-items-center text-sm text-muted-foreground">
            {status === "connecting" ? "Connecting to the live stream…" : "No events yet."}
          </div>
        ) : (
          items.map((it) => (
            <TranscriptRow key={it.id} item={it} isController={isController} send={send} />
          ))
        )}
        <div ref={bottomRef} />
      </div>

      {/* Controls */}
      <Controls
        isController={isController}
        onAcquire={() => send("acquire")}
        onRelease={() => send("release")}
        onCmd={(cmd) => send("intervene", cmd)}
        onInject={(message) => send("intervene", "inject_message", { message })}
      />

      {/* Feedback (completed sessions only) */}
      {completed && id && <Feedback id={id} />}
    </div>
  );
}

function ConnPill({ status }: { status: WatchStatus }) {
  const c = CONN[status];
  return (
    <span
      className="inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-xs"
      style={{ background: `color-mix(in oklab, ${TONE_VAR[c.tone]} 15%, transparent)` }}
    >
      <span
        className={cn("size-1.5 rounded-full", status === "open" && "animate-pulse")}
        style={{ background: TONE_VAR[c.tone] }}
      />
      {c.label}
    </span>
  );
}

function TranscriptRow({
  item,
  isController,
  send,
}: {
  item: TranscriptItem;
  isController: boolean;
  send: (action: string, cmd?: string, payload?: unknown) => void;
}) {
  if (item.kind === "assistant") {
    return (
      <div className="max-w-3xl rounded-xl bg-muted/50 px-4 py-3 text-sm">
        <div className="whitespace-pre-wrap break-words">
          {item.text}
          {item.streaming && (
            <span className="ml-0.5 inline-block h-4 w-[2px] animate-pulse bg-foreground align-middle" />
          )}
        </div>
        {item.usage && (
          <div className="mt-1.5 font-mono text-[11px] text-muted-foreground">
            {item.answer ? "answer · " : ""}
            {(item.usage.total_tokens ??
              (item.usage.prompt_tokens ?? 0) + (item.usage.completion_tokens ?? 0)) || 0}{" "}
            tokens
          </div>
        )}
      </div>
    );
  }
  if (item.kind === "tool") return <ToolCard t={item} isController={isController} send={send} />;

  // system line
  return (
    <div className="flex items-center gap-2 py-1 text-xs text-muted-foreground">
      <span
        className="inline-block size-1.5 shrink-0 rounded-full"
        style={{ background: TONE_VAR[item.tone] }}
      />
      <span className="font-medium">{item.label}</span>
      {item.detail && <span className="truncate opacity-80">· {item.detail}</span>}
    </div>
  );
}

function ToolCard({
  t,
  isController,
  send,
}: {
  t: ToolItem;
  isController: boolean;
  send: (action: string, cmd?: string, payload?: unknown) => void;
}) {
  // Compact gray status line once executed.
  if (t.status === "executed") {
    const summary = t.error
      ? `error: ${t.error}`
      : summarize(t.result);
    return (
      <div className="flex items-center gap-2 py-1 font-mono text-xs text-muted-foreground">
        <span className="inline-block size-1.5 rounded-full bg-[var(--muted-foreground)]" />
        <span className="text-foreground/80">{t.tool}</span>
        <span className="truncate opacity-80">→ {summary}</span>
      </div>
    );
  }

  const awaiting = isAwaitingApproval(t);
  return (
    <div className="max-w-3xl rounded-xl border border-dashed p-3">
      <div className="flex items-center gap-2 text-sm">
        <span className="font-medium">Tool requested</span>
        <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">{t.tool}</code>
        {t.readOnly && <span className="text-xs text-muted-foreground">read-only</span>}
        {t.askUser && <span className="text-xs text-[var(--warn)]">awaiting user answer</span>}
        {awaiting && <span className="text-xs text-[var(--warn)]">awaiting approval</span>}
      </div>
      {t.args != null && (
        <pre className="mt-2 max-h-32 overflow-auto rounded bg-muted/60 p-2 font-mono text-[11px]">
          {truncate(JSON.stringify(t.args, null, 2), 800)}
        </pre>
      )}
      {t.intervention && (
        <div className="mt-2 text-xs text-muted-foreground">resolved: {t.intervention}</div>
      )}
      {awaiting && isController && (
        <div className="mt-2 flex gap-2">
          <Button
            size="sm"
            onClick={() => send("intervene", "approve_tool", { request_id: t.requestId })}
          >
            Approve
          </Button>
          <Button
            size="sm"
            variant="outline"
            onClick={() =>
              send("intervene", "reject_tool", {
                request_id: t.requestId,
                mode: "feedback",
                feedback: "Rejected by operator.",
              })
            }
          >
            Reject
          </Button>
        </div>
      )}
      {awaiting && !isController && (
        <div className="mt-2 text-xs text-muted-foreground">
          Acquire control to approve or reject.
        </div>
      )}
    </div>
  );
}

function Controls({
  isController,
  onAcquire,
  onRelease,
  onCmd,
  onInject,
}: {
  isController: boolean;
  onAcquire: () => void;
  onRelease: () => void;
  onCmd: (cmd: "pause" | "resume" | "cancel") => void;
  onInject: (message: string) => void;
}) {
  const [msg, setMsg] = useState("");
  const submit = () => {
    const m = msg.trim();
    if (!m) return;
    onInject(m);
    setMsg("");
  };

  return (
    <div className="flex flex-wrap items-center gap-2 rounded-xl border p-3">
      {isController ? (
        <>
          <Button size="sm" variant="outline" onClick={() => onCmd("pause")}>
            <Pause className="size-4" /> Pause
          </Button>
          <Button size="sm" variant="outline" onClick={() => onCmd("resume")}>
            <Play className="size-4" /> Resume
          </Button>
          <Button size="sm" variant="outline" onClick={() => onCmd("cancel")}>
            <Square className="size-4" /> Cancel
          </Button>
          <Button size="sm" variant="ghost" onClick={onRelease}>
            Release control
          </Button>
        </>
      ) : (
        <Button size="sm" onClick={onAcquire}>
          <Hand className="size-4" /> Acquire control
        </Button>
      )}

      <div className="ml-auto flex min-w-[16rem] flex-1 items-center gap-2">
        <Input
          value={msg}
          onChange={(e) => setMsg(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && submit()}
          placeholder={isController ? "Inject a message…" : "Read-only — acquire control"}
          disabled={!isController}
          className="h-9"
        />
        <Button size="sm" onClick={submit} disabled={!isController || !msg.trim()}>
          <Send className="size-4" />
        </Button>
      </div>
    </div>
  );
}

function Feedback({ id }: { id: string }) {
  const fb = useFeedback(id);
  const resume = useResumeSession();
  return (
    <div className="flex items-center gap-3 text-sm text-muted-foreground">
      <span>Rate this session:</span>
      <Button
        size="sm"
        variant="outline"
        disabled={fb.isPending}
        onClick={() => fb.mutate({ rating: 1 })}
      >
        <ThumbsUp className="size-4" />
      </Button>
      <Button
        size="sm"
        variant="outline"
        disabled={fb.isPending}
        onClick={() => fb.mutate({ rating: -1 })}
      >
        <ThumbsDown className="size-4" />
      </Button>
      <Button
        size="sm"
        variant="ghost"
        className="ml-auto"
        disabled={resume.isPending}
        onClick={() => resume.mutate(id)}
      >
        Resume
      </Button>
    </div>
  );
}

function summarize(result: unknown): string {
  if (result == null) return "done";
  const s = typeof result === "string" ? result : JSON.stringify(result);
  return truncate(s, 160);
}
function truncate(s: string, n: number): string {
  return s.length > n ? s.slice(0, n) + "…" : s;
}
