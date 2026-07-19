import { useState } from "react";
import { useNavigate } from "react-router-dom";
import type { ColumnDef } from "@tanstack/react-table";
import { Plus } from "lucide-react";
import type { Session } from "@/types/api";
import { AgentAvatar } from "@/components/primitives/AgentAvatar";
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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { isRunning } from "@/types/api";
import { ago } from "@/lib/format";
import { useAgents } from "@/features/agents/queries";
import { useSessions, useCreateSession } from "./queries";

const NO_AGENT = "none";

const columns: ColumnDef<Session, any>[] = [
  {
    accessorKey: "agent_name",
    header: "Agent",
    cell: ({ row }) => {
      const s = row.original;
      return (
        <div className="flex items-center gap-3">
          <AgentAvatar
            name={s.agent_name}
            color={s.agent_color}
            icon={s.agent_icon}
            size="md"
            live={isRunning(s.status)}
          />
          <span className="truncate font-medium">{s.agent_name || "—"}</span>
        </div>
      );
    },
  },
  {
    accessorKey: "task",
    header: "Task",
    cell: ({ getValue }) => (
      <span className="line-clamp-2 max-w-md text-sm text-muted-foreground">
        {String(getValue() ?? "")}
      </span>
    ),
  },
  {
    accessorKey: "status",
    header: "Status",
    cell: ({ getValue }) => <StatusBadge status={String(getValue() ?? "")} />,
  },
  {
    accessorKey: "model",
    header: "Model",
    cell: ({ getValue }) => {
      const m = String(getValue() ?? "");
      return m ? (
        <span className="font-mono text-xs text-muted-foreground">{m}</span>
      ) : (
        <span className="text-xs text-muted-foreground">default</span>
      );
    },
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
  {
    accessorKey: "created_at",
    header: "Created",
    cell: ({ getValue }) => (
      <span className="whitespace-nowrap text-sm text-muted-foreground">
        {ago(String(getValue() ?? ""))}
      </span>
    ),
  },
];

export function SessionsList() {
  const { data, isLoading, isError } = useSessions();
  const [open, setOpen] = useState(false);
  const navigate = useNavigate();

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <h1 className="text-2xl font-semibold tracking-tight">Sessions</h1>
        <Button onClick={() => setOpen(true)}>
          <Plus className="size-4" /> New session
        </Button>
      </div>

      {isLoading ? (
        <Skeleton className="h-96 rounded-xl" />
      ) : isError ? (
        <div className="py-24 text-center text-sm text-muted-foreground">
          Couldn’t load sessions. Check that the control plane is reachable.
        </div>
      ) : (
        <DataTable
          columns={columns}
          data={data ?? []}
          filterPlaceholder="Filter sessions…"
          onRowClick={(s) => navigate(`/sessions/${s.id}`)}
          empty="No sessions yet. Launch one to get started."
        />
      )}

      <ComposerDialog
        open={open}
        onOpenChange={setOpen}
        onLaunched={(id) => {
          setOpen(false);
          navigate(`/sessions/${id}`);
        }}
      />
    </div>
  );
}

function ComposerDialog({
  open,
  onOpenChange,
  onLaunched,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  onLaunched: (id: string) => void;
}) {
  const { data: agents } = useAgents();
  const create = useCreateSession();
  const [task, setTask] = useState("");
  const [agentId, setAgentId] = useState(NO_AGENT);
  const [chat, setChat] = useState(false);

  const submit = () => {
    if (!task.trim()) return;
    create.mutate(
      {
        task: task.trim(),
        agent_id: agentId === NO_AGENT ? undefined : agentId,
        chat,
      },
      {
        onSuccess: (r) => {
          setTask("");
          setAgentId(NO_AGENT);
          setChat(false);
          onLaunched(r.session_id);
        },
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New session</DialogTitle>
          <DialogDescription>
            Launch an agent run. Budget and guardrail policies may block it.
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="task">Task</Label>
            <Textarea
              id="task"
              value={task}
              onChange={(e) => setTask(e.target.value)}
              placeholder="What should the agent do?"
              rows={4}
              autoFocus
            />
          </div>

          <div className="space-y-1.5">
            <Label>Agent</Label>
            <Select value={agentId} onValueChange={setAgentId}>
              <SelectTrigger>
                <SelectValue placeholder="Select an agent" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={NO_AGENT}>— No agent (default) —</SelectItem>
                {(agents ?? []).map((a) => (
                  <SelectItem key={a.id} value={a.id}>
                    {a.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          <div className="flex items-center justify-between rounded-lg border p-3">
            <div>
              <Label htmlFor="chat">Chat mode</Label>
              <p className="text-xs text-muted-foreground">
                Keep the session open for a back-and-forth conversation.
              </p>
            </div>
            <Switch id="chat" checked={chat} onCheckedChange={setChat} />
          </div>
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button onClick={submit} disabled={!task.trim() || create.isPending}>
            {create.isPending ? "Launching…" : "Launch"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
