import { useState } from "react";
import { useNavigate } from "react-router-dom";
import type { ColumnDef } from "@tanstack/react-table";
import { Plus } from "lucide-react";
import { StatusBadge } from "@/components/primitives/StatusBadge";
import { MetricNumber } from "@/components/primitives/MetricNumber";
import { DataTable } from "@/components/primitives/DataTable";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import { Label } from "@/components/ui/label";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { useLoops, useCreateLoop, type LoopReport } from "./queries";

const columns: ColumnDef<LoopReport, any>[] = [
  {
    accessorKey: "goal",
    header: "Goal",
    cell: ({ row }) => {
      const l = row.original;
      return (
        <div className="flex items-center gap-2">
          {l.live && (
            <span
              className="size-2 shrink-0 rounded-full"
              style={{ background: "var(--info)" }}
              title="live"
              aria-label="live"
            />
          )}
          <span className="line-clamp-2 max-w-md text-sm font-medium">{l.goal || "—"}</span>
        </div>
      );
    },
  },
  {
    accessorKey: "status",
    header: "Status",
    cell: ({ getValue }) => <StatusBadge status={String(getValue() ?? "")} />,
  },
  {
    id: "tasks",
    header: "Tasks",
    accessorFn: (l) => l.tasks_done,
    cell: ({ row }) => {
      const l = row.original;
      return (
        <span className="font-mono text-sm tabular-nums text-muted-foreground">
          {l.tasks_done}/{l.tasks_total}
        </span>
      );
    },
  },
  {
    accessorKey: "sessions",
    header: "Sessions",
    cell: ({ getValue }) => (
      <span className="font-mono text-sm tabular-nums text-muted-foreground">
        {Number(getValue() ?? 0)}
      </span>
    ),
  },
  {
    accessorKey: "total_tokens",
    header: "Tokens",
    cell: ({ getValue }) => <MetricNumber value={Number(getValue() ?? 0)} variant="tokens" />,
  },
  {
    accessorKey: "cost_usd",
    header: "Cost",
    cell: ({ getValue }) => <MetricNumber value={Number(getValue() ?? 0)} variant="cost" />,
  },
];

export function LoopsList() {
  const { data, isLoading, isError } = useLoops();
  const [open, setOpen] = useState(false);
  const navigate = useNavigate();

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <h1 className="text-2xl font-semibold tracking-tight">Loops</h1>
        <Button onClick={() => setOpen(true)}>
          <Plus className="size-4" /> New loop
        </Button>
      </div>

      {isLoading ? (
        <Skeleton className="h-96 rounded-xl" />
      ) : isError ? (
        <div className="py-24 text-center text-sm text-muted-foreground">
          Couldn’t load loops. Check that the control plane is reachable.
        </div>
      ) : (
        <DataTable
          columns={columns}
          data={data ?? []}
          filterPlaceholder="Filter loops…"
          onRowClick={(l) => navigate(`/loops/${l.work_id}`)}
          empty="No loops yet. Create one to decompose a goal into a task DAG."
        />
      )}

      <ComposerDialog
        open={open}
        onOpenChange={setOpen}
        onCreated={(id) => {
          setOpen(false);
          navigate(`/loops/${id}`);
        }}
      />
    </div>
  );
}

function ComposerDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  onCreated: (id: string) => void;
}) {
  const create = useCreateLoop();
  const [goal, setGoal] = useState("");
  const [planNow, setPlanNow] = useState(true);
  const [planning, setPlanning] = useState(false);

  const busy = create.isPending || planning;

  const submit = () => {
    if (!goal.trim()) return;
    create.mutate(goal.trim(), {
      onSuccess: async (r) => {
        // The plan endpoint needs the id we only get here — call it directly (no bound hook).
        // Swallow failures so a planning miss still lands the user on the loop they just made.
        if (planNow) {
          setPlanning(true);
          try {
            await api.post(`/loops/${r.id}/plan`, { auto_run: false });
          } catch (e) {
            toast.error((e as Error).message || "Planning failed");
          } finally {
            setPlanning(false);
          }
        }
        setGoal("");
        setPlanNow(true);
        onCreated(r.id);
      },
    });
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New loop</DialogTitle>
          <DialogDescription>
            Describe a goal. Optionally let the planner decompose it into a multi-agent task DAG.
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="goal">Goal</Label>
            <Textarea
              id="goal"
              value={goal}
              onChange={(e) => setGoal(e.target.value)}
              placeholder="What should the team of agents accomplish?"
              rows={4}
              autoFocus
            />
          </div>

          <div className="flex items-center justify-between rounded-lg border p-3">
            <div>
              <Label htmlFor="plan">Plan now</Label>
              <p className="text-xs text-muted-foreground">
                Decompose the goal into a task DAG right after creating.
              </p>
            </div>
            <Switch id="plan" checked={planNow} onCheckedChange={setPlanNow} />
          </div>
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button onClick={submit} disabled={!goal.trim() || busy}>
            {busy ? "Creating…" : "Create loop"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
