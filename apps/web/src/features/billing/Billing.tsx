import { useMemo } from "react";
import type { ColumnDef } from "@tanstack/react-table";
import type { AgentReport } from "@/types/api";
import { KPICard } from "@/components/primitives/KPICard";
import { MetricNumber } from "@/components/primitives/MetricNumber";
import { Chart } from "@/components/primitives/Chart";
import { DataTable } from "@/components/primitives/DataTable";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Progress } from "@/components/ui/progress";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import { usd } from "@/lib/format";
import {
  useAgentUsage,
  useDashboard,
  useUsageTrend,
  useWorkspaceBudget,
} from "./queries";

export function Billing() {
  return (
    <div className="space-y-6">
      <header>
        <h1 className="text-2xl font-semibold tracking-tight">Billing</h1>
        <p className="mt-1 text-sm text-muted-foreground">
          Your plan and workspace usage.
        </p>
      </header>

      <PlanCard />
      <UsageSection />
      <AgentUsageCard />
    </div>
  );
}

function PlanCard() {
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          Plan
          <Badge variant="secondary">Free</Badge>
        </CardTitle>
        <CardDescription>
          You’re on the Free plan. Paid plans and invoices arrive with billing
          setup.
        </CardDescription>
      </CardHeader>
      <CardContent>
        <TooltipProvider>
          <Tooltip>
            <TooltipTrigger asChild>
              {/* span wrapper: disabled buttons don't fire the tooltip's pointer events */}
              <span className="inline-block">
                <Button disabled>Manage subscription</Button>
              </span>
            </TooltipTrigger>
            <TooltipContent>Billing setup coming soon</TooltipContent>
          </Tooltip>
        </TooltipProvider>
      </CardContent>
    </Card>
  );
}

function UsageSection() {
  const budget = useWorkspaceBudget();
  const dash = useDashboard();
  const trend = useUsageTrend(30);

  const chartData = useMemo(
    () => (trend.data ?? []).map((d) => ({ ...d, label: d.date.slice(5) })),
    [trend.data],
  );

  if (budget.isLoading || dash.isLoading) {
    return <Skeleton className="h-64 rounded-xl" />;
  }

  const b = budget.data;
  const totals = dash.data?.totals;
  const pct =
    b && b.budget_usd > 0 ? Math.min(100, (b.spent_usd / b.budget_usd) * 100) : 0;
  const rawPct = b && b.budget_usd > 0 ? (b.spent_usd / b.budget_usd) * 100 : 0;
  // Progress bar tone crosses at 80% (warn) and 100% (danger).
  const barTone =
    rawPct >= 100
      ? "[&>*]:bg-destructive"
      : rawPct >= 80
        ? "[&>*]:bg-[var(--warn)]"
        : undefined;

  return (
    <Card>
      <CardHeader>
        <CardTitle>Usage</CardTitle>
        <CardDescription>Spend against budget and 30-day trend.</CardDescription>
      </CardHeader>
      <CardContent className="space-y-6">
        <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
          <KPICard
            label="Budget"
            value={b && b.budget_usd > 0 ? usd(b.budget_usd) : "Unlimited"}
            sub="workspace cap"
          />
          <KPICard
            label="Spend"
            value={usd(b?.spent_usd ?? 0)}
            accent={rawPct >= 80 ? "var(--warn)" : undefined}
            sub={b && b.budget_usd > 0 ? `${pct.toFixed(0)}% of budget` : "total"}
          />
          <KPICard label="Tokens" value={totals?.tokens ?? 0} variant="tokens" sub="total" />
          <KPICard label="Sessions" value={totals?.sessions ?? 0} sub="total" />
        </div>

        {b && b.budget_usd > 0 && <Progress value={pct} className={barTone} />}

        <div className="space-y-3">
          <div className="flex items-baseline justify-between">
            <h2 className="text-sm font-medium">Spend · last 30 days</h2>
            <span className="font-mono text-xs text-muted-foreground">
              {usd(totals?.cost_usd ?? 0)} total
            </span>
          </div>
          {chartData.length ? (
            <Chart type="area" data={chartData} dataKey="cost_usd" xKey="label" color="var(--warn)" />
          ) : (
            <div className="grid h-40 place-items-center text-sm text-muted-foreground">
              No usage yet.
            </div>
          )}
        </div>
      </CardContent>
    </Card>
  );
}

const agentColumns: ColumnDef<AgentReport, any>[] = [
  {
    accessorKey: "agent",
    header: "Agent",
    cell: ({ getValue }) => <span className="truncate">{String(getValue() ?? "")}</span>,
  },
  {
    accessorKey: "sessions",
    header: "Sessions",
    cell: ({ getValue }) => <MetricNumber value={Number(getValue())} />,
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
];

function AgentUsageCard() {
  const agents = useAgentUsage();
  const rows = useMemo(
    () => [...(agents.data ?? [])].sort((a, b) => b.cost_usd - a.cost_usd),
    [agents.data],
  );

  if (agents.isLoading) return <Skeleton className="h-56 rounded-xl" />;

  return (
    <Card>
      <CardHeader>
        <CardTitle>Usage by agent</CardTitle>
        <CardDescription>Cost attribution across your agents.</CardDescription>
      </CardHeader>
      <CardContent>
        <DataTable
          columns={agentColumns}
          data={rows}
          filter={false}
          pageSize={10}
          empty="No agent usage yet."
        />
      </CardContent>
    </Card>
  );
}
