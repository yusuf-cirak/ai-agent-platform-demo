import { useState } from "react";
import type { ColumnDef } from "@tanstack/react-table";
import { Check, Globe, Lock, Plug, Plus, Terminal, Unlock, X, Zap } from "lucide-react";
import { DataTable } from "@/components/primitives/DataTable";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import { useConnectors, useTestConnector, type Connector } from "./queries";
import { ConnectorCatalog } from "./ConnectorCatalog";

// Connector rows carry no icon — pick one from the transport.
function TransportIcon({ transport }: { transport: string }) {
  const Icon = transport === "stdio" ? Terminal : transport === "app" ? Plug : Globe;
  return <Icon className="size-4 text-muted-foreground" />;
}

// Per-row health test — each cell owns its own mutation so results stay isolated.
function TestCell({ id }: { id: string }) {
  const test = useTestConnector();
  const r = test.data;
  return (
    <div className="flex items-center gap-2">
      <Button
        size="sm"
        variant="outline"
        disabled={test.isPending}
        onClick={(e) => {
          e.stopPropagation();
          test.mutate(id);
        }}
      >
        <Zap className="size-3.5" /> {test.isPending ? "Testing…" : "Test"}
      </Button>
      {r && (
        <span
          className={cn(
            "inline-flex items-center gap-1 text-xs",
            r.ok ? "text-[var(--success)]" : "text-[var(--danger)]",
          )}
          title={r.detail}
        >
          {r.ok ? <Check className="size-3.5" /> : <X className="size-3.5" />}
          <span className="max-w-[16rem] truncate">{r.detail}</span>
        </span>
      )}
    </div>
  );
}

const columns: ColumnDef<Connector, any>[] = [
  {
    accessorKey: "name",
    header: "Connector",
    cell: ({ row }) => {
      const c = row.original;
      return (
        <div className="flex items-center gap-3">
          <TransportIcon transport={c.transport} />
          <span className="truncate font-medium">{c.name}</span>
        </div>
      );
    },
  },
  {
    accessorKey: "transport",
    header: "Transport",
    cell: ({ getValue }) => (
      <Badge variant="secondary" className="font-mono text-xs">
        {String(getValue())}
      </Badge>
    ),
  },
  {
    accessorKey: "has_auth",
    header: "Auth",
    cell: ({ getValue }) =>
      getValue() ? (
        <span className="inline-flex items-center gap-1 text-xs text-[var(--success)]">
          <Lock className="size-3.5" /> authed
        </span>
      ) : (
        <span className="inline-flex items-center gap-1 text-xs text-muted-foreground">
          <Unlock className="size-3.5" /> no auth
        </span>
      ),
  },
  {
    id: "target",
    header: "Endpoint",
    enableSorting: false,
    cell: ({ row }) => {
      const c = row.original;
      const t = c.url || [c.command, ...(c.args ?? [])].filter(Boolean).join(" ") || "—";
      return (
        <span className="block max-w-[22rem] truncate font-mono text-xs text-muted-foreground">
          {t}
        </span>
      );
    },
  },
  {
    id: "test",
    header: "Health",
    enableSorting: false,
    cell: ({ row }) => <TestCell id={row.original.id} />,
  },
];

export function ConnectorsList() {
  const { data, isLoading, isError } = useConnectors();
  const [open, setOpen] = useState(false);

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <h1 className="text-2xl font-semibold tracking-tight">Connectors</h1>
        <Button onClick={() => setOpen(true)}>
          <Plus className="size-4" /> Add connector
        </Button>
      </div>

      {isLoading ? (
        <Skeleton className="h-96 rounded-xl" />
      ) : isError ? (
        <div className="py-24 text-center text-sm text-muted-foreground">
          Couldn’t load connectors. Check that the control plane is reachable.
        </div>
      ) : (
        <DataTable
          columns={columns}
          data={data ?? []}
          filterPlaceholder="Filter connectors…"
          empty="No connectors yet — add one from the catalog."
        />
      )}

      <ConnectorCatalog open={open} onOpenChange={setOpen} />
    </div>
  );
}
