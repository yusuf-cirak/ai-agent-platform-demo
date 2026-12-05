import { useEffect, useMemo, useRef } from "react";
import {
  buildTranscript,
  isAwaitingApproval,
  latestTodos,
  type ToolItem,
  type TranscriptItem,
} from "@/features/sessions/transcript";
import type { Frame } from "@/lib/ws";
import { Button } from "@/components/ui/button";
import { Questionnaire } from "./Questionnaire";
import { TodoProgress } from "./TodoProgress";

interface Controls {
  isController: boolean;
  approve: (rid: number) => void;
  reject: (rid: number) => void;
  answer: (rid: number, selected: string[], comment: string) => void;
}

export function ChatThread({ frames, controls }: { frames: Frame[]; controls: Controls }) {
  const items = useMemo(() => buildTranscript(frames), [frames]);
  const todos = useMemo(() => latestTodos(frames), [frames]);
  const bottomRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: "smooth", block: "end" });
  }, [items.length, frames.length]);

  return (
    <div className="min-h-0 flex-1 space-y-3 overflow-y-auto px-4 py-4">
      <TodoProgress todos={todos} />
      {items.length === 0 ? (
        <div className="grid h-full place-items-center text-sm text-muted-foreground">
          No messages yet — say something below.
        </div>
      ) : (
        items.map((it) => <Row key={it.id} it={it} c={controls} />)
      )}
      <div ref={bottomRef} />
    </div>
  );
}

function Row({ it, c }: { it: TranscriptItem; c: Controls }) {
  if (it.kind === "assistant") {
    return (
      <div className="max-w-2xl rounded-2xl bg-muted/50 px-4 py-3 text-sm">
        <div className="whitespace-pre-wrap break-words">
          {it.text}
          {it.streaming && (
            <span className="ml-0.5 inline-block h-4 w-[2px] animate-pulse bg-foreground align-middle" />
          )}
        </div>
      </div>
    );
  }
  if (it.kind === "tool") return <ToolRow t={it} c={c} />;
  return (
    <div className="flex items-center gap-2 py-0.5 text-xs text-muted-foreground">
      <span className="inline-block size-1.5 shrink-0 rounded-full bg-current opacity-50" />
      <span className="font-medium">{it.label}</span>
      {it.detail && <span className="truncate opacity-80">· {it.detail}</span>}
    </div>
  );
}

function ToolRow({ t, c }: { t: ToolItem; c: Controls }) {
  // ask_user -> questionnaire
  if (t.askUser && t.status === "requested" && !t.intervention) {
    return (
      <Questionnaire
        item={t}
        disabled={!c.isController}
        onAnswer={(sel, comment) => t.requestId != null && c.answer(t.requestId, sel, comment)}
      />
    );
  }
  // executed tool -> compact gray line
  if (t.status === "executed") {
    const summary = t.error ? `error: ${t.error}` : "done";
    return (
      <div className="flex items-center gap-2 py-0.5 font-mono text-xs text-muted-foreground">
        <span className="inline-block size-1.5 rounded-full bg-current opacity-50" />
        <span className="text-foreground/80">{t.tool}</span>
        <span className="truncate opacity-80">→ {summary}</span>
      </div>
    );
  }
  // gated tool awaiting approval
  const awaiting = isAwaitingApproval(t);
  return (
    <div className="max-w-2xl rounded-xl border border-dashed p-3 text-sm">
      <div className="flex items-center gap-2">
        <span className="font-medium">Tool requested</span>
        <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">{t.tool}</code>
        {awaiting && <span className="text-xs text-[var(--warn)]">awaiting approval</span>}
      </div>
      {awaiting && c.isController && (
        <div className="mt-2 flex gap-2">
          <Button size="sm" onClick={() => t.requestId != null && c.approve(t.requestId)}>
            Approve
          </Button>
          <Button size="sm" variant="outline" onClick={() => t.requestId != null && c.reject(t.requestId)}>
            Reject
          </Button>
        </div>
      )}
      {awaiting && !c.isController && (
        <div className="mt-2 text-xs text-muted-foreground">Acquire control to approve or reject.</div>
      )}
    </div>
  );
}
