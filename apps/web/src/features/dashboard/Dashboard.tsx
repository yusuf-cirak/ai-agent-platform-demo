import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "react-router-dom";
import type { ColumnDef } from "@tanstack/react-table";
import { api } from "@/lib/api";
import { queryKeys } from "@/lib/query";
import { human, ago } from "@/lib/format";
import type { Dashboard as DashboardData, Session, AgentHealth, DayPoint } from "@/types/api";
import { KPICard } from "@/components/primitives/KPICard";
import { DataTable } from "@/components/primitives/DataTable";
import { StatusBadge } from "@/components/primitives/StatusBadge";
import { AgentAvatar } from "@/components/primitives/AgentAvatar";
import { MetricNumber } from "@/components/primitives/MetricNumber";
import { Chart } from "@/components/primitives/Chart";
import { Card } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";

const columns: ColumnDef<Session, any>[] = [
  {
    accessorKey: "agent_name",
    header: "Agent",
    cell: ({ row }) => {
      const s = row.original;
      return (
        <span className="inline-flex items-center gap-2">
          <AgentAvatar name={s.agent_name} color={s.agent_color} icon={s.agent_icon} size="sm" live={s.status === "running"} />
          <span className="truncate">{s.agent_name}</span>
        </span>
      );
    },
  },
  {
    accessorKey: "task",
    header: "Task",
    cell: ({ getValue }) => (
      <span className="block max-w-[22rem] truncate text-muted-foreground">{String(getValue() ?? "")}</span>
    ),
  },
  {
    accessorKey: "status",
    header: "Status",
    cell: ({ getValue }) => <StatusBadge status={String(getValue())} />,
  },
  {
    accessorKey: "model",
    header: "Model",
    cell: ({ getValue }) => <span className="font-mono text-xs text-muted-foreground">{String(getValue() ?? "")}</span>,
  },
  {
    accessorKey: "total_tokens",
    header: "Tokens",
    cell: ({ getValue }) => <MetricNumber value={Number(getValue())} variant="tokens" />,
  },
  {
    accessorKey: "cost_usd",
    header: "Cost",
    cell: ({ getValue }) => <MetricNumber value={Number(getValue())} variant="cost" />,
  },
  {
    accessorKey: "created_at",
    header: "Created",
    cell: ({ getValue }) => <span className="text-muted-foreground">{ago(String(getValue()))}</span>,
  },
];

export function Dashboard() {
  const navigate = useNavigate();

  const { data, isLoading, isError } = useQuery({
    queryKey: queryKeys.dashboard,
    queryFn: () => api.get<DashboardData>("/dashboard"),
    refetchInterval: 5000,
  });

  const { data: series } = useQuery({
    queryKey: [...queryKeys.reports.usage, 14],
    queryFn: () => api.get<DayPoint[]>("/reports/timeseries?days=14"),
  });

  const topAgents = useMemo<AgentHealth[]>(
    () => [...(data?.agents ?? [])].sort((a, b) => b.tokens - a.tokens).slice(0, 8),
    [data?.agents],
  );

  const chartData = useMemo(
    () => (series ?? []).map((d) => ({ ...d, label: d.date.slice(5) })),
    [series],
  );

  if (isLoading) {
    return (
      <div className="space-y-6">
        <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
          {Array.from({ length: 4 }).map((_, i) => (
            <Skeleton key={i} className="h-24 rounded-xl" />
          ))}
        </div>
        <Skeleton className="h-56 rounded-xl" />
        <Skeleton className="h-80 rounded-xl" />
      </div>
    );
  }

  if (isError || !data) {
    return (
      <div className="py-24 text-center text-sm text-muted-foreground">
        Couldn’t load the dashboard. Check that the control plane is reachable.
      </div>
    );
  }

  const t = data.totals;

  return (
    <div className="space-y-6">
      <h1 className="text-2xl font-semibold tracking-tight">Dashboard</h1>

      {/* KPI row */}
      <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
        <KPICard label="Live now" value={t.running} accent="var(--info)" sub="running sessions" />
        <KPICard label="Sessions" value={t.sessions} sub="total" />
        <KPICard label="Tokens" value={t.tokens} variant="tokens" sub="total" />
        <KPICard label="Spend" value={t.cost_usd} variant="cost" accent="var(--warn)" sub="total" />
      </div>

      {/* Tokens timeseries */}
      <Card className="gap-3 p-5">
        <div className="flex items-baseline justify-between">
          <h2 className="text-sm font-medium">Tokens · last 14 days</h2>
          <span className="font-mono text-xs text-muted-foreground">{human(t.tokens)} total</span>
        </div>
        {chartData.length ? (
          <Chart type="area" data={chartData} dataKey="total_tokens" xKey="label" color="var(--info)" />
        ) : (
          <div className="grid h-40 place-items-center text-sm text-muted-foreground">No usage yet.</div>
        )}
      </Card>

      {/* Sessions + agent health */}
      <div className="grid gap-6 lg:grid-cols-[1fr_20rem]">
        <div className="space-y-3">
          <h2 className="text-sm font-medium">Sessions</h2>
          <DataTable
            columns={columns}
            data={data.sessions}
            filterPlaceholder="Filter sessions…"
            onRowClick={() => navigate("/sessions")}
            empty="No sessions yet."
          />
        </div>

        <Card className="h-fit gap-3 p-5">
          <h2 className="text-sm font-medium">Agent health</h2>
          <div className="space-y-1">
            {topAgents.length ? (
              topAgents.map((a) => (
                <div key={a.agent} className="flex items-center gap-3 py-1.5">
                  <AgentAvatar name={a.agent} size="sm" />
                  <span className="min-w-0 flex-1 truncate text-sm">{a.agent}</span>
                  <MetricNumber value={a.tokens} variant="tokens" className="text-sm" />
                </div>
              ))
            ) : (
              <div className="py-6 text-center text-sm text-muted-foreground">No agents yet.</div>
            )}
          </div>
        </Card>
      </div>
    </div>
  );
}
