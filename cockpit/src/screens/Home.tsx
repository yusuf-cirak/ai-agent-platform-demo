import { Link } from "react-router-dom";
import { Activity, Coins, Cpu, Radio, ArrowUpRight } from "lucide-react";
import { api, isRunning, type Dashboard } from "@/lib/api";
import { usePoll } from "@/lib/usePoll";
import { Shell } from "@/components/Shell";
import { Panel, Eyebrow } from "@/components/ui/Panel";
import { KPICard, human, usd } from "@/components/Stat";
import { Spark } from "@/components/Spark";
import { AgentAvatar } from "@/components/AgentAvatar";
import { StatusPill } from "@/components/ui/Pill";

interface TrendRow { date: string; total_tokens: number; cost_usd: number; sessions: number }

export function Home() {
  const { data: d } = usePoll<Dashboard>(() => api.get("/dashboard"), 5000);
  const { data: trend } = usePoll<TrendRow[]>(() => api.get("/reports/timeseries?days=14"), 30000);

  const totals = d?.totals ?? { sessions: 0, running: 0, tokens: 0, cost_usd: 0 };
  const running = (d?.sessions ?? []).filter((s) => isRunning(s.status));
  const agents = [...(d?.agents ?? [])].sort((a, b) => b.tokens - a.tokens).slice(0, 6);
  const trows = trend ?? [];

  return (
    <Shell title="~/home" actions={
      <Link to="/fleet" className="inline-flex items-center gap-1.5 h-8 px-3 rounded-lg border border-live/40 bg-live/15 text-live text-[13px] font-medium hover:bg-live/25">
        <Radio className="size-4" /> Fleet
      </Link>
    }>
      {/* KPI row */}
      <div className="grid grid-cols-2 lg:grid-cols-4 gap-3">
        <KPICard label="Live now" value={totals.running} accent="#2bd4bd"
          icon={<Radio className="size-4" />}
          sub={<span>{totals.sessions} sessions total</span>} />
        <KPICard label="Tokens (all-time)" value={human(totals.tokens)}
          icon={<Cpu className="size-4" />} sub="prompt + completion" />
        <KPICard label="Spend" value={usd(totals.cost_usd)} accent="#d29922"
          icon={<Coins className="size-4" />} sub="tenant total" />
        <KPICard label="Agents active" value={agents.length}
          icon={<Activity className="size-4" />} sub="with sessions" />
      </div>

      {/* trend + live strip */}
      <div className="mt-4 grid lg:grid-cols-3 gap-4">
        <Panel className="lg:col-span-2 p-4 rise">
          <div className="flex items-center justify-between">
            <Eyebrow>Tokens · last 14 days</Eyebrow>
            <span className="font-mono text-[11px] text-faint">
              {human(trows.reduce((a, r) => a + r.total_tokens, 0))} tok · {usd(trows.reduce((a, r) => a + r.cost_usd, 0))}
            </span>
          </div>
          <div className="mt-3">
            {trows.length ? <Spark data={trows} dataKey="total_tokens" color="#2f81f7" height={120} />
              : <div className="h-[120px] grid place-items-center text-xs text-faint">no history yet</div>}
          </div>
        </Panel>

        <Panel className="p-4 rise">
          <div className="flex items-center justify-between">
            <Eyebrow>Running</Eyebrow>
            <Link to="/fleet" className="text-faint hover:text-command"><ArrowUpRight className="size-4" /></Link>
          </div>
          <div className="mt-3 flex flex-col gap-2 max-h-[120px] overflow-y-auto scroll-slim">
            {running.length ? running.slice(0, 5).map((s) => (
              <div key={s.id} className="flex items-center gap-2.5">
                <AgentAvatar name={s.agent_name} color={s.agent_color} icon={s.agent_icon} size="sm" live />
                <div className="min-w-0 flex-1">
                  <div className="truncate text-sm">{s.agent_name}</div>
                  <div className="truncate font-mono text-[11px] text-faint">{s.task || "—"}</div>
                </div>
              </div>
            )) : <div className="text-xs text-faint py-4 text-center">fleet idle</div>}
          </div>
        </Panel>
      </div>

      {/* agent leaderboard */}
      <Panel className="mt-4 rise">
        <div className="flex items-center justify-between p-4 pb-2">
          <Eyebrow>Agent health · top by tokens</Eyebrow>
          <Link to="/agents" className="text-xs text-muted hover:text-command">all agents →</Link>
        </div>
        <div className="divide-y divide-line">
          {agents.length ? agents.map((a) => (
            <div key={a.agent} className="flex items-center gap-3 px-4 py-2.5">
              <AgentAvatar name={a.agent} size="sm" />
              <span className="flex-1 truncate text-sm">{a.agent}</span>
              <span className="font-mono tnum text-[13px] text-muted w-16 text-right">{human(a.tokens)}</span>
              <span className="font-mono tnum text-[13px] text-warn w-16 text-right">{usd(a.cost_usd)}</span>
              <StatusPill status={a.sessions > 0 ? "completed" : "cancelled"} className="hidden sm:inline-flex" />
            </div>
          )) : <div className="px-4 py-8 text-center text-xs text-faint">no agents yet</div>}
        </div>
      </Panel>
    </Shell>
  );
}
