import { useState } from "react";
import { Mic, Volume2, VolumeX, Send, Radio, Cpu, Wrench, ExternalLink } from "lucide-react";
import { api, isRunning, type Dashboard, type Session } from "@/lib/api";
import { usePoll } from "@/lib/usePoll";
import { useVoice } from "@/lib/useVoice";
import { Shell } from "@/components/Shell";
import { Panel, Eyebrow } from "@/components/ui/Panel";
import { Button } from "@/components/ui/Button";
import { AgentAvatar } from "@/components/AgentAvatar";
import { StatusPill } from "@/components/ui/Pill";
import { human } from "@/components/Stat";
import { cn } from "@/lib/cn";

function WorkerCard({ s }: { s: Session }) {
  const tokens = s.total_tokens || s.prompt_tokens + s.completion_tokens;
  return (
    <Panel className="p-4 rise hover:border-line-bright transition-colors">
      <div className="flex items-start gap-3">
        <AgentAvatar name={s.agent_name} color={s.agent_color} icon={s.agent_icon} size="md" live={isRunning(s.status)} />
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <span className="truncate font-medium">{s.agent_name}</span>
            <StatusPill status={s.status} />
          </div>
          <p className="mt-1 line-clamp-2 font-mono text-[11px] leading-relaxed text-muted">{s.task || "—"}</p>
        </div>
      </div>
      <div className="mt-3 flex items-center gap-3 font-mono text-[11px] text-faint">
        <span className="inline-flex items-center gap-1"><Cpu className="size-3" /> {s.model || "—"}</span>
        <span className="inline-flex items-center gap-1 tnum text-command"><Radio className="size-3" /> {human(tokens)} tok</span>
        <span className="inline-flex items-center gap-1 tnum"><Wrench className="size-3" /> {s.tool_calls}</span>
        {s.trace_id && (
          <a className="ml-auto inline-flex items-center gap-1 hover:text-command"
            href={`http://localhost:16686/trace/${s.trace_id}`} target="_blank" rel="noreferrer">
            trace <ExternalLink className="size-3" />
          </a>
        )}
      </div>
    </Panel>
  );
}

function Overseer() {
  const [q, setQ] = useState("");
  const [answer, setAnswer] = useState("");
  const [busy, setBusy] = useState(false);
  const { supported, listening, listen, speak, speakOn, setSpeakOn } = useVoice((t) => { setQ(t); ask(t); });

  const ask = async (question: string) => {
    const text = question.trim() || "ne durumdasınız?";
    setBusy(true); setAnswer("");
    try {
      const r = await api.post<{ summary?: string; answer?: string }>("/report", { question: text });
      const out = r.summary || r.answer || "(no answer)";
      setAnswer(out); speak(out);
    } catch {
      setAnswer("overseer unavailable");
    } finally { setBusy(false); }
  };

  return (
    <Panel className="p-4 sticky top-4">
      <div className="flex items-center justify-between">
        <Eyebrow>Overseer</Eyebrow>
        <button onClick={() => setSpeakOn(!speakOn)} title="toggle voice out"
          className={cn("rounded-md p-1", speakOn ? "text-live" : "text-faint")}>
          {speakOn ? <Volume2 className="size-4" /> : <VolumeX className="size-4" />}
        </button>
      </div>

      <div className="mt-3 min-h-[7rem] rounded-lg border border-line bg-surface/60 p-3 text-sm leading-relaxed">
        {busy ? <span className="text-faint cursor-blink">thinking</span>
          : answer ? <span>{answer}</span>
          : <span className="text-faint">Ask the whole fleet — “kaç iş çalışıyor?”, “en pahalı agent hangisi?”</span>}
      </div>

      <form className="mt-3 flex items-center gap-2" onSubmit={(e) => { e.preventDefault(); ask(q); }}>
        {supported && (
          <Button type="button" size="icon" variant={listening ? "live" : "outline"} onClick={listen} title="speak">
            <Mic className={cn("size-4", listening && "animate-pulse")} />
          </Button>
        )}
        <input
          value={q} onChange={(e) => setQ(e.target.value)} placeholder="ask the fleet…"
          className="flex-1 rounded-lg border border-line bg-surface px-3 h-9 text-sm outline-none focus:border-command"
        />
        <Button type="submit" size="icon" variant="primary" disabled={busy}><Send className="size-4" /></Button>
      </form>
    </Panel>
  );
}

export function Fleet() {
  const { data: d } = usePoll<Dashboard>(() => api.get("/dashboard"), 2500);
  const sessions = d?.sessions ?? [];
  const running = sessions.filter((s) => isRunning(s.status));
  const recent = sessions.filter((s) => !isRunning(s.status)).slice(0, 8);

  return (
    <Shell title="~/fleet"
      actions={<span className="font-mono text-[11px] text-faint">{running.length} live · {sessions.length} total</span>}>
      <div className="grid lg:grid-cols-[1fr_20rem] gap-4">
        <div>
          <Eyebrow className="mb-2">Live workers</Eyebrow>
          {running.length ? (
            <div className="grid sm:grid-cols-2 gap-3">
              {running.map((s) => <WorkerCard key={s.id} s={s} />)}
            </div>
          ) : (
            <Panel className="grid place-items-center py-16 text-center">
              <Radio className="size-7 text-faint" />
              <div className="mt-2 text-sm text-muted">fleet idle — no running sessions</div>
            </Panel>
          )}

          {recent.length > 0 && (
            <>
              <Eyebrow className="mt-6 mb-2">Recently finished</Eyebrow>
              <Panel className="divide-y divide-line">
                {recent.map((s) => (
                  <div key={s.id} className="flex items-center gap-3 px-4 py-2.5 opacity-80">
                    <AgentAvatar name={s.agent_name} color={s.agent_color} icon={s.agent_icon} size="sm" />
                    <span className="w-32 truncate text-sm">{s.agent_name}</span>
                    <span className="min-w-0 flex-1 truncate font-mono text-[11px] text-faint">{s.task || "—"}</span>
                    <StatusPill status={s.status} />
                  </div>
                ))}
              </Panel>
            </>
          )}
        </div>

        <Overseer />
      </div>
    </Shell>
  );
}
