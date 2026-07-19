import { useState } from "react";
import type { ColumnDef } from "@tanstack/react-table";
import { Plus } from "lucide-react";
import type { Agent } from "@/types/api";
import { AgentAvatar } from "@/components/primitives/AgentAvatar";
import { DataTable } from "@/components/primitives/DataTable";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { useAgents } from "./queries";
import { AgentForm } from "./AgentForm";

// "3 connectors · 1 KB · 2 skills" — only non-zero parts. Bindings come from the
// resolved agent; the list endpoint omits them, so this reads "—" until then.
function bindings(a: Agent): string {
  const parts: string[] = [];
  const n = (arr?: unknown[]) => arr?.length ?? 0;
  if (n(a.connectors)) parts.push(`${n(a.connectors)} connector${n(a.connectors) > 1 ? "s" : ""}`);
  if (n(a.knowledge)) parts.push(`${n(a.knowledge)} KB`);
  if (n(a.skills)) parts.push(`${n(a.skills)} skill${n(a.skills) > 1 ? "s" : ""}`);
  return parts.join(" · ") || "—";
}

const columns: ColumnDef<Agent, any>[] = [
  {
    accessorKey: "name",
    header: "Agent",
    cell: ({ row }) => {
      const a = row.original;
      return (
        <div className="flex items-center gap-3">
          <AgentAvatar name={a.name} color={a.color} icon={a.icon} size="md" />
          <div className="min-w-0">
            <div className="truncate font-medium">{a.name}</div>
            {a.group_name && (
              <div className="truncate text-xs text-muted-foreground">{a.group_name}</div>
            )}
          </div>
        </div>
      );
    },
  },
  {
    accessorKey: "model",
    header: "Model",
    cell: ({ getValue }) => {
      const m = String(getValue() ?? "");
      return m ? (
        <Badge variant="secondary" className="font-mono text-xs">
          {m}
        </Badge>
      ) : (
        <span className="text-xs text-muted-foreground">default</span>
      );
    },
  },
  {
    id: "bindings",
    header: "Capabilities",
    enableSorting: false,
    cell: ({ row }) => (
      <span className="text-sm text-muted-foreground">{bindings(row.original)}</span>
    ),
  },
  {
    accessorKey: "group_name",
    header: "Group",
    cell: ({ row }) => {
      const a = row.original;
      if (!a.group_name) return <span className="text-muted-foreground">—</span>;
      return (
        <span className="inline-flex items-center gap-2 text-sm">
          <span
            className="inline-block size-2 rounded-full"
            style={{ background: a.group_color || "var(--muted-foreground)" }}
          />
          {a.group_name}
        </span>
      );
    },
  },
];

export function AgentsList() {
  const { data, isLoading, isError } = useAgents();
  const [open, setOpen] = useState(false);
  const [editId, setEditId] = useState<string | undefined>();

  const openCreate = () => {
    setEditId(undefined);
    setOpen(true);
  };
  const openEdit = (a: Agent) => {
    setEditId(a.id);
    setOpen(true);
  };

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <h1 className="text-2xl font-semibold tracking-tight">Agents</h1>
        <Button onClick={openCreate}>
          <Plus className="size-4" /> New agent
        </Button>
      </div>

      {isLoading ? (
        <Skeleton className="h-96 rounded-xl" />
      ) : isError ? (
        <div className="py-24 text-center text-sm text-muted-foreground">
          Couldn’t load agents. Check that the control plane is reachable.
        </div>
      ) : (
        <DataTable
          columns={columns}
          data={data ?? []}
          filterPlaceholder="Filter agents…"
          onRowClick={openEdit}
          empty="No agents yet — create one."
        />
      )}

      {/* key remounts the form per target so its seeded state stays clean */}
      <AgentForm key={editId ?? "new"} open={open} onOpenChange={setOpen} agentId={editId} />
    </div>
  );
}
