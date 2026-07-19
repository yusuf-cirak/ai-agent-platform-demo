import type { ColumnDef } from "@tanstack/react-table";
import { DataTable } from "@/components/primitives/DataTable";
import { KPICard } from "@/components/primitives/KPICard";
import { StatusBadge } from "@/components/primitives/StatusBadge";
import { AgentAvatar } from "@/components/primitives/AgentAvatar";
import { MetricNumber } from "@/components/primitives/MetricNumber";

// P0.2 smoke demo — proves the primitives render. Replaced by the real shell next task.
interface Row {
  id: string;
  agent: string;
  status: string;
  tokens: number;
  cost: number;
}

const rows: Row[] = [
  { id: "s_01", agent: "Scout", status: "running", tokens: 12400, cost: 0.0231 },
  { id: "s_02", agent: "Archivist", status: "completed", tokens: 3_200_000, cost: 4.12 },
];

const columns: ColumnDef<Row, any>[] = [
  {
    accessorKey: "agent",
    header: "Agent",
    cell: ({ row }) => (
      <span className="inline-flex items-center gap-2">
        <AgentAvatar name={row.original.agent} size="sm" live={row.original.status === "running"} />
        {row.original.agent}
      </span>
    ),
  },
  {
    accessorKey: "status",
    header: "Status",
    cell: ({ getValue }) => <StatusBadge status={String(getValue())} />,
  },
  {
    accessorKey: "tokens",
    header: "Tokens",
    cell: ({ getValue }) => <MetricNumber value={Number(getValue())} variant="tokens" />,
  },
  {
    accessorKey: "cost",
    header: "Cost",
    cell: ({ getValue }) => <MetricNumber value={Number(getValue())} variant="cost" />,
  },
];

export default function App() {
  return (
    <div className="mx-auto max-w-4xl space-y-6 p-8">
      <h1 className="text-xl font-semibold">AAOP · primitives smoke test</h1>
      <div className="grid grid-cols-3 gap-4">
        <KPICard label="Sessions" value={128} sub="last 24h" />
        <KPICard label="Tokens" value={3_212_400} variant="tokens" accent="var(--info)" />
        <KPICard label="Cost" value={4.14} variant="cost" accent="var(--success)" />
      </div>
      <DataTable columns={columns} data={rows} />
    </div>
  );
}
