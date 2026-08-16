import { useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Hand, Pause, Play, Plus, Send, Square } from "lucide-react";
import { AgentAvatar } from "@/components/primitives/AgentAvatar";
import { StatusBadge } from "@/components/primitives/StatusBadge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import { isRunning } from "@/types/api";
import { useSessionStream } from "@/lib/sse";
import { useSessions, useCreateSession, useSession } from "@/features/sessions/queries";
import { useSessionControls } from "./queries";
import { ChatThread } from "./ChatThread";

export function ChatScreen() {
  const { id } = useParams<{ id: string }>();
  const { data: sessions } = useSessions();
  const navigate = useNavigate();
  const create = useCreateSession();

  const startNew = (task: string) =>
    create.mutate(
      { task, chat: true },
      { onSuccess: (r) => navigate(`/chat/${r.session_id}`) },
    );

  return (
    <div className="flex h-[calc(100vh-6rem)] overflow-hidden rounded-xl border">
      {/* left rail */}
      <aside className="flex w-64 shrink-0 flex-col border-r bg-card/40">
        <div className="p-2">
          <Button className="w-full justify-start" variant="outline" onClick={() => navigate("/chat")}>
            <Plus className="size-4" /> New chat
          </Button>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto">
          {(sessions ?? []).map((s) => (
            <button
              key={s.id}
              onClick={() => navigate(`/chat/${s.id}`)}
              className={cn(
                "flex w-full items-center gap-2 px-3 py-2 text-left text-sm hover:bg-muted/50",
                s.id === id && "bg-muted",
              )}
            >
              <AgentAvatar name={s.agent_name ?? "chat"} color={s.agent_color} icon={s.agent_icon} size="sm" live={isRunning(s.status)} />
              <span className="min-w-0 flex-1 truncate">{s.task || s.agent_name || s.id}</span>
            </button>
          ))}
        </div>
      </aside>

      {/* center */}
      {id ? (
        <ChatPane key={id} id={id} />
      ) : (
        <NewChatPane onStart={startNew} pending={create.isPending} />
      )}
    </div>
  );
}

function ChatPane({ id }: { id: string }) {
  const session = useSession(id);
  const { frames, status, role } = useSessionStream(id);
  // SSE sends role once at connect; a fresh acquire/release updates this override so the
  // controller UI flips immediately without waiting for a stream reconnect.
  const [override, setOverride] = useState<"controller" | "viewer" | null>(null);
  const isController = (override ?? role) === "controller";
  const controls = useSessionControls(id, setOverride);
  const [msg, setMsg] = useState("");

  const send = () => {
    const m = msg.trim();
    if (!m) return;
    controls.inject(m);
    setMsg("");
  };

  return (
    <div className="flex min-w-0 flex-1 flex-col">
      {/* control header */}
      <div className="flex items-center gap-2 border-b px-4 py-2 text-sm">
        <AgentAvatar name={session?.agent_name ?? "chat"} color={session?.agent_color} icon={session?.agent_icon} size="sm" live={isRunning(session?.status ?? "")} />
        <span className="truncate font-medium">{session?.agent_name ?? "Chat"}</span>
        <StatusBadge status={session?.status ?? (status === "open" ? "running" : "unknown")} />
        <span className="ml-auto flex items-center gap-1.5">
          {isController ? (
            <>
              <Button size="sm" variant="outline" onClick={() => controls.cmd("pause")}><Pause className="size-4" /></Button>
              <Button size="sm" variant="outline" onClick={() => controls.cmd("resume")}><Play className="size-4" /></Button>
              <Button size="sm" variant="outline" onClick={() => controls.cmd("cancel")}><Square className="size-4" /></Button>
              <Button size="sm" variant="ghost" onClick={controls.release}>Release</Button>
            </>
          ) : (
            <Button size="sm" onClick={controls.acquire}><Hand className="size-4" /> Take control</Button>
          )}
        </span>
      </div>

      <ChatThread frames={frames} controls={{ isController, approve: controls.approve, reject: controls.reject, answer: controls.answer }} />

      {/* composer */}
      <div className="flex items-center gap-2 border-t p-3">
        <Input
          value={msg}
          onChange={(e) => setMsg(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && send()}
          placeholder={isController ? "Message…" : "Take control to send"}
          disabled={!isController}
          className="h-10"
        />
        <Button onClick={send} disabled={!isController || !msg.trim()}><Send className="size-4" /></Button>
      </div>
    </div>
  );
}

function NewChatPane({ onStart, pending }: { onStart: (task: string) => void; pending: boolean }) {
  const [msg, setMsg] = useState("");
  const go = () => {
    const m = msg.trim();
    if (m) onStart(m);
  };
  return (
    <div className="flex min-w-0 flex-1 flex-col items-center justify-center gap-4 p-8">
      <div className="text-lg font-medium text-muted-foreground">Start a new chat</div>
      <div className="flex w-full max-w-xl items-center gap-2">
        <Input
          autoFocus
          value={msg}
          onChange={(e) => setMsg(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && go()}
          placeholder="What should the agent do?"
          className="h-11"
        />
        <Button onClick={go} disabled={pending || !msg.trim()}><Send className="size-4" /></Button>
      </div>
      <p className="text-xs text-muted-foreground">Runs a default agent. Attach skills, knowledge, or a specific agent later.</p>
    </div>
  );
}
