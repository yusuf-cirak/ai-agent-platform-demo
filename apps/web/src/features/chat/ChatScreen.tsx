import { useRef, useState, type RefObject } from "react";
import { toast } from "sonner";
import { useNavigate, useParams } from "react-router-dom";
import { Hand, Paperclip, Pause, Play, Plus, Send, Square, X } from "lucide-react";
import { AgentAvatar } from "@/components/primitives/AgentAvatar";
import { StatusBadge } from "@/components/primitives/StatusBadge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { cn } from "@/lib/utils";
import { isRunning } from "@/types/api";
import { useSessionStream } from "@/lib/sse";
import { useSessions, useCreateSession, useSession, type CreateSessionBody } from "@/features/sessions/queries";
import { useAgents, useModels, useKBs, useSkillsList } from "@/features/agents/queries";
import {
  ATTACHMENT_MAX_BYTES,
  ATTACHMENT_MAX_FILES,
  ATTACHMENT_TYPES,
  useSessionControls,
  type Attachment,
} from "./queries";
import { ChatThread } from "./ChatThread";

export function ChatScreen() {
  const { id } = useParams<{ id: string }>();
  const { data: sessions } = useSessions();
  const navigate = useNavigate();
  const create = useCreateSession();

  const startNew = (body: Omit<CreateSessionBody, "chat">) =>
    create.mutate(
      { ...body, chat: true },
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
  const { files, setFiles, addFiles } = useFiles();
  const fileInput = useRef<HTMLInputElement>(null);

  const send = async () => {
    const m = msg.trim();
    if (!m && files.length === 0) return;
    let attachments: Attachment[];
    try {
      attachments = await Promise.all(files.map(toAttachment));
    } catch {
      return toast.error("Could not read the attached file.");
    }
    controls.inject(m, attachments);
    setMsg("");
    setFiles([]);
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
      <FileChips files={files} setFiles={setFiles} className="border-t px-3 pt-2" />
      <div className={cn("flex items-center gap-2 p-3", files.length === 0 && "border-t")}>
        <FileInput inputRef={fileInput} onPick={addFiles} />
        <Button
          variant="outline"
          aria-label="Attach image or PDF"
          title="Attach image or PDF"
          disabled={!isController}
          onClick={() => fileInput.current?.click()}
        >
          <Paperclip className="size-4" />
        </Button>
        <Input
          value={msg}
          onChange={(e) => setMsg(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && send()}
          placeholder={isController ? "Message…" : "Take control to send"}
          disabled={!isController}
          className="h-10"
        />
        <Button aria-label="Send" onClick={send} disabled={!isController || (!msg.trim() && files.length === 0)}><Send className="size-4" /></Button>
      </div>
    </div>
  );
}

// Files picked for one message, checked against the limits the server enforces.
function useFiles() {
  const [files, setFiles] = useState<File[]>([]);
  const addFiles = (picked: FileList | null) => {
    const next = [...files, ...Array.from(picked ?? [])];
    if (next.some((f) => !ATTACHMENT_TYPES.includes(f.type))) return toast.error("Only images (PNG, JPEG, GIF, WebP) and PDFs can be attached.");
    if (next.length > ATTACHMENT_MAX_FILES) return toast.error(`At most ${ATTACHMENT_MAX_FILES} files per message.`);
    if (next.reduce((n, f) => n + f.size, 0) > ATTACHMENT_MAX_BYTES) return toast.error("Attachments are limited to 5 MB per message.");
    setFiles(next);
  };
  return { files, setFiles, addFiles };
}

function FileInput({ inputRef, onPick }: { inputRef: RefObject<HTMLInputElement | null>; onPick: (f: FileList | null) => void }) {
  return (
    <input
      ref={inputRef}
      type="file"
      multiple
      accept={ATTACHMENT_TYPES.join(",")}
      className="hidden"
      onChange={(e) => {
        onPick(e.target.files);
        e.target.value = ""; // allow re-picking the same file
      }}
    />
  );
}

function FileChips({ files, setFiles, className }: { files: File[]; setFiles: (f: File[]) => void; className?: string }) {
  if (files.length === 0) return null;
  return (
    <ul className={cn("flex flex-wrap gap-1.5", className)} aria-label="Attached files">
      {files.map((f, i) => (
        <li key={i} className="inline-flex items-center gap-1 rounded-md border bg-muted/50 px-2 py-0.5 text-xs">
          <span className="max-w-40 truncate">{f.name}</span>
          <button
            type="button"
            aria-label={`Remove ${f.name}`}
            onClick={() => setFiles(files.filter((_, j) => j !== i))}
            className="rounded text-muted-foreground hover:text-foreground"
          >
            <X className="size-3" />
          </button>
        </li>
      ))}
    </ul>
  );
}

// File -> {name, mime, base64} (FileReader data URL minus its "data:...;base64," prefix).
function toAttachment(file: File): Promise<Attachment> {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onerror = () => reject(r.error);
    r.onload = () => resolve({ name: file.name, mime: file.type, data: String(r.result).split(",", 2)[1] ?? "" });
    r.readAsDataURL(file);
  });
}

const DEFAULT_MODEL = "__default";

function NewChatPane({
  onStart,
  pending,
}: {
  onStart: (body: Omit<CreateSessionBody, "chat">) => void;
  pending: boolean;
}) {
  const [msg, setMsg] = useState("");
  const [showAttach, setShowAttach] = useState(false);
  const [agentId, setAgentId] = useState(""); // optional preset agent; overrides attach
  const [model, setModel] = useState("");
  const [skills, setSkills] = useState<string[]>([]);
  const [knowledge, setKnowledge] = useState<string[]>([]);
  const { files, setFiles, addFiles } = useFiles();
  const fileInput = useRef<HTMLInputElement>(null);

  const agents = useAgents().data ?? [];
  const modelGroups = useModels().data ?? [];
  const kbs = useKBs().data ?? [];
  const skillList = useSkillsList().data ?? [];

  const toggle = (arr: string[], set: (v: string[]) => void, id: string) =>
    set(arr.includes(id) ? arr.filter((x) => x !== id) : [...arr, id]);

  const attachCount = skills.length + knowledge.length + (model ? 1 : 0);

  const go = async () => {
    const m = msg.trim();
    if (!m) return;
    let attachments: Attachment[] | undefined;
    try {
      if (files.length) attachments = await Promise.all(files.map(toAttachment));
    } catch {
      return toast.error("Could not read the attached file.");
    }
    // A chosen preset agent wins; otherwise the ephemeral chat agent carries the attachments.
    if (agentId) onStart({ task: m, agent_id: agentId, attachments });
    else onStart({ task: m, model: model || undefined, skills, knowledge, attachments });
  };

  return (
    <div className="mx-auto flex min-w-0 max-w-2xl flex-1 flex-col items-center justify-center gap-4 p-8">
      <div className="text-lg font-medium text-muted-foreground">Start a new chat</div>
      <div className="flex w-full items-center gap-2">
        <Input
          autoFocus
          value={msg}
          onChange={(e) => setMsg(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && go()}
          placeholder="What should the agent do?"
          className="h-11"
        />
        <FileInput inputRef={fileInput} onPick={addFiles} />
        <Button
          variant="outline"
          className="h-11"
          aria-label="Attach image or PDF"
          title="Attach image or PDF"
          onClick={() => fileInput.current?.click()}
        >
          <Paperclip className="size-4" />
        </Button>
        <Button aria-label="Send" onClick={go} disabled={pending || !msg.trim()}><Send className="size-4" /></Button>
      </div>
      <FileChips files={files} setFiles={setFiles} className="w-full" />

      <div className="w-full">
        <button
          onClick={() => setShowAttach((v) => !v)}
          className="inline-flex items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground"
        >
          <Paperclip className="size-3.5" /> Attach{attachCount > 0 && !agentId ? ` · ${attachCount}` : ""}
          {agentId ? " · agent" : ""}
        </button>

        {showAttach && (
          <div className="mt-3 space-y-4 rounded-lg border p-3 text-left">
            {/* optional preset agent */}
            <div>
              <div className="mb-1 text-xs font-medium">Agent (optional preset)</div>
              <Select value={agentId || "__none"} onValueChange={(v) => setAgentId(v === "__none" ? "" : v)}>
                <SelectTrigger className="h-9"><SelectValue placeholder="None (default agent)" /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="__none">None (default agent)</SelectItem>
                  {agents.map((a) => (
                    <SelectItem key={a.id} value={a.id}>{a.name}</SelectItem>
                  ))}
                </SelectContent>
              </Select>
              {agentId && <p className="mt-1 text-xs text-muted-foreground">Using this agent; skills/knowledge/model below are ignored.</p>}
            </div>

            {!agentId && (
              <>
                <div>
                  <div className="mb-1 text-xs font-medium">Model</div>
                  <Select value={model || DEFAULT_MODEL} onValueChange={(v) => setModel(v === DEFAULT_MODEL ? "" : v)}>
                    <SelectTrigger className="h-9"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      <SelectItem value={DEFAULT_MODEL}>(default)</SelectItem>
                      {modelGroups.flatMap((g) => g.models).map((m) => (
                        <SelectItem key={m.id} value={m.id}>{m.name}</SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>

                {skillList.length > 0 && (
                  <div>
                    <div className="mb-1 text-xs font-medium">Skills</div>
                    <div className="grid gap-1.5 sm:grid-cols-2">
                      {skillList.map((s) => (
                        <label key={s.id} className="flex cursor-pointer items-center gap-2 rounded-md border px-2.5 py-1.5 text-sm">
                          <Checkbox checked={skills.includes(s.id)} onCheckedChange={() => toggle(skills, setSkills, s.id)} />
                          <span className="truncate">{s.name}</span>
                        </label>
                      ))}
                    </div>
                  </div>
                )}

                {kbs.length > 0 && (
                  <div>
                    <div className="mb-1 text-xs font-medium">Knowledge</div>
                    <div className="grid gap-1.5 sm:grid-cols-2">
                      {kbs.map((k) => (
                        <label key={k.id} className="flex cursor-pointer items-center gap-2 rounded-md border px-2.5 py-1.5 text-sm">
                          <Checkbox checked={knowledge.includes(k.id)} onCheckedChange={() => toggle(knowledge, setKnowledge, k.id)} />
                          <span className="truncate">{k.name}</span>
                        </label>
                      ))}
                    </div>
                  </div>
                )}
              </>
            )}
          </div>
        )}
      </div>

      {!showAttach && (
        <p className="text-xs text-muted-foreground">Runs a default agent. Click Attach to add skills, knowledge, a model, or a specific agent.</p>
      )}
    </div>
  );
}
