import { useState } from "react";
import type { ColumnDef } from "@tanstack/react-table";
import { Clock, Copy, Plus, Trash2, Webhook, Zap } from "lucide-react";
import { DataTable } from "@/components/primitives/DataTable";
import { AgentAvatar } from "@/components/primitives/AgentAvatar";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { toast } from "sonner";
import { ago } from "@/lib/format";
import { useAgents, useConnectorsList } from "@/features/agents/queries";
import {
  useCreateTrigger,
  useDeleteTrigger,
  useToggleTrigger,
  useTriggers,
  type Trigger,
  type TriggerBody,
  type TriggerKind,
} from "./queries";

const KIND_TONE: Record<TriggerKind, string> = {
  cron: "var(--info)",
  webhook: "var(--success)",
  connector: "var(--warn)",
};

function copy(text: string) {
  navigator.clipboard.writeText(text).then(
    () => toast.success("Copied to clipboard"),
    () => toast.error("Copy failed"),
  );
}

function TriggerForm({ open, onOpenChange }: { open: boolean; onOpenChange: (v: boolean) => void }) {
  const [kind, setKind] = useState<TriggerKind>("cron");
  const [name, setName] = useState("");
  const [agentID, setAgentID] = useState("");
  const [spec, setSpec] = useState("*/5 * * * *");
  const [task, setTask] = useState("");
  const [connectorID, setConnectorID] = useState("");
  const [slug, setSlug] = useState("");
  const [triggerName, setTriggerName] = useState("");
  const agents = useAgents();
  const connectors = useConnectorsList();
  const create = useCreateTrigger();

  function reset() {
    setKind("cron");
    setName("");
    setAgentID("");
    setSpec("*/5 * * * *");
    setTask("");
    setConnectorID("");
    setSlug("");
    setTriggerName("");
  }

  const valid =
    name.trim() &&
    agentID &&
    (kind === "webhook" ||
      (spec.trim() && (kind === "cron" || (connectorID && slug.trim() && triggerName.trim()))));

  function submit() {
    if (!valid) return;
    const body: TriggerBody = { name: name.trim(), kind, agent_id: agentID, task_template: task };
    if (kind === "cron") body.spec = spec.trim();
    if (kind === "connector") {
      body.spec = spec.trim();
      body.connector_id = connectorID;
      body.slug = slug.trim();
      body.trigger_name = triggerName.trim();
    }
    create.mutate(body, {
      onSuccess: () => {
        reset();
        onOpenChange(false);
      },
    });
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>New trigger</DialogTitle>
          <DialogDescription>
            Fire an agent on a schedule, an inbound webhook, or a connector event.
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-4 py-2">
          <div className="space-y-1.5">
            <Label htmlFor="trigger-kind">Kind</Label>
            <Select value={kind} onValueChange={(v) => setKind(v as TriggerKind)}>
              <SelectTrigger id="trigger-kind" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="cron">cron — run on a schedule</SelectItem>
                <SelectItem value="webhook">webhook — run on inbound POST</SelectItem>
                <SelectItem value="connector">connector — poll an app event</SelectItem>
              </SelectContent>
            </Select>
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="trigger-name">Name</Label>
            <Input
              id="trigger-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Nightly digest"
            />
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="trigger-agent">Agent</Label>
            <Select value={agentID || undefined} onValueChange={setAgentID}>
              <SelectTrigger id="trigger-agent" className="w-full">
                <SelectValue placeholder="Select an agent…" />
              </SelectTrigger>
              <SelectContent>
                {(agents.data ?? []).map((a) => (
                  <SelectItem key={a.id} value={a.id}>
                    {a.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          {(kind === "cron" || kind === "connector") && (
            <div className="space-y-1.5">
              <Label htmlFor="trigger-spec">
                {kind === "cron" ? "Schedule" : "Poll schedule"}
              </Label>
              <Input
                id="trigger-spec"
                value={spec}
                onChange={(e) => setSpec(e.target.value)}
                placeholder="*/5 * * * *  or  @every 1m"
                className="font-mono"
              />
            </div>
          )}

          {kind === "connector" && (
            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-1.5 col-span-2">
                <Label htmlFor="trigger-connector">Connector</Label>
                <Select
                  value={connectorID || undefined}
                  onValueChange={setConnectorID}
                >
                  <SelectTrigger id="trigger-connector" className="w-full">
                    <SelectValue placeholder="Select a connector…" />
                  </SelectTrigger>
                  <SelectContent>
                    {(connectors.data ?? []).map((c) => (
                      <SelectItem key={c.id} value={c.id}>
                        {c.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="trigger-slug">App slug</Label>
                <Input
                  id="trigger-slug"
                  value={slug}
                  onChange={(e) => setSlug(e.target.value)}
                  placeholder="github"
                  className="font-mono"
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="trigger-tname">Trigger name</Label>
                <Input
                  id="trigger-tname"
                  value={triggerName}
                  onChange={(e) => setTriggerName(e.target.value)}
                  placeholder="new_issue"
                  className="font-mono"
                />
              </div>
            </div>
          )}

          <div className="space-y-1.5">
            <Label htmlFor="trigger-task">Task template</Label>
            <Textarea
              id="trigger-task"
              value={task}
              onChange={(e) => setTask(e.target.value)}
              placeholder={
                kind === "webhook"
                  ? "Handle this event: {{body}}"
                  : "What should the agent do when this fires?"
              }
              rows={3}
            />
            {kind === "webhook" && (
              <p className="text-xs text-muted-foreground">
                <code className="font-mono">{"{{body}}"}</code> is replaced with the request body.
              </p>
            )}
          </div>
        </div>

        <DialogFooter className="gap-2">
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button type="button" onClick={submit} disabled={!valid || create.isPending}>
            Create
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function EnabledCell({ trigger }: { trigger: Trigger }) {
  const toggle = useToggleTrigger();
  return (
    <Switch
      checked={trigger.enabled}
      disabled={toggle.isPending}
      onCheckedChange={(v) =>
        toggle.mutate({ id: trigger.id, enabled: v, spec: trigger.spec })
      }
      onClick={(e) => e.stopPropagation()}
      aria-label="Toggle trigger"
    />
  );
}

function WebhookUrlCell({ trigger }: { trigger: Trigger }) {
  if (trigger.kind !== "webhook" || !trigger.secret) {
    return <span className="font-mono text-xs text-muted-foreground">{trigger.spec || "—"}</span>;
  }
  const url = `${window.location.origin}/hooks/${trigger.secret}`;
  return (
    <div className="flex items-center gap-1.5">
      <code className="max-w-[220px] truncate font-mono text-xs text-muted-foreground" title={url}>
        /hooks/{trigger.secret}
      </code>
      <Button
        size="icon"
        variant="ghost"
        className="size-6 shrink-0 text-muted-foreground"
        onClick={() => copy(url)}
        aria-label="Copy webhook URL"
      >
        <Copy className="size-3.5" />
      </Button>
    </div>
  );
}

function DeleteTriggerCell({ trigger }: { trigger: Trigger }) {
  const del = useDeleteTrigger();
  return (
    <AlertDialog>
      <AlertDialogTrigger asChild>
        <Button
          size="icon"
          variant="ghost"
          className="text-muted-foreground hover:text-destructive"
          onClick={(e) => e.stopPropagation()}
        >
          <Trash2 className="size-4" />
        </Button>
      </AlertDialogTrigger>
      <AlertDialogContent onClick={(e) => e.stopPropagation()}>
        <AlertDialogHeader>
          <AlertDialogTitle>Delete “{trigger.name}”?</AlertDialogTitle>
          <AlertDialogDescription>
            This trigger will stop firing. This can’t be undone.
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <AlertDialogAction onClick={() => del.mutate(trigger.id)}>Delete</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

const columns: ColumnDef<Trigger, any>[] = [
  {
    accessorKey: "name",
    header: "Name",
    cell: ({ row }) => <span className="truncate font-medium">{row.original.name}</span>,
  },
  {
    accessorKey: "kind",
    header: "Kind",
    cell: ({ row }) => {
      const k = row.original.kind;
      const c = KIND_TONE[k] ?? "var(--muted-foreground)";
      return (
        <Badge
          variant="ghost"
          className="gap-1.5 font-mono text-xs"
          style={{ background: `color-mix(in oklab, ${c} 15%, transparent)`, color: c }}
        >
          {k === "webhook" ? <Webhook className="size-3" /> : <Clock className="size-3" />}
          {k}
        </Badge>
      );
    },
  },
  {
    accessorKey: "agent_name",
    header: "Agent",
    cell: ({ row }) => (
      <div className="flex items-center gap-2">
        <AgentAvatar name={row.original.agent_name || "—"} size="sm" />
        <span className="truncate text-sm">{row.original.agent_name || "—"}</span>
      </div>
    ),
  },
  {
    id: "url",
    header: "Schedule / URL",
    enableSorting: false,
    cell: ({ row }) => <WebhookUrlCell trigger={row.original} />,
  },
  {
    accessorKey: "last_run",
    header: "Last run",
    cell: ({ getValue }) => (
      <span className="text-sm text-muted-foreground">{ago(String(getValue() || ""))}</span>
    ),
  },
  {
    accessorKey: "next_run",
    header: "Next run",
    cell: ({ getValue }) => (
      <span className="text-sm text-muted-foreground">{ago(String(getValue() || ""))}</span>
    ),
  },
  {
    accessorKey: "enabled",
    header: "Enabled",
    cell: ({ row }) => <EnabledCell trigger={row.original} />,
  },
  {
    id: "actions",
    header: "",
    enableSorting: false,
    cell: ({ row }) => (
      <div className="flex justify-end">
        <DeleteTriggerCell trigger={row.original} />
      </div>
    ),
  },
];

export function TriggersList() {
  const triggers = useTriggers();
  const [open, setOpen] = useState(false);

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Triggers</h1>
          <p className="mt-1 text-sm text-muted-foreground">
            Automations that fire an agent — on a cron schedule, an inbound webhook, or a connector
            event.
          </p>
        </div>
        <Button onClick={() => setOpen(true)}>
          <Plus className="size-4" /> New trigger
        </Button>
      </div>

      {triggers.isLoading ? (
        <Skeleton className="h-80 rounded-xl" />
      ) : triggers.isError ? (
        <div className="py-24 text-center text-sm text-muted-foreground">
          Couldn’t load triggers. Check that the control plane is reachable.
        </div>
      ) : (triggers.data ?? []).length === 0 ? (
        <div className="flex flex-col items-center gap-3 py-24 text-center">
          <Zap className="size-8 text-muted-foreground" />
          <p className="text-sm text-muted-foreground">
            No triggers yet — create one to run an agent automatically.
          </p>
          <Button variant="outline" onClick={() => setOpen(true)}>
            <Plus className="size-4" /> New trigger
          </Button>
        </div>
      ) : (
        <DataTable
          columns={columns}
          data={triggers.data ?? []}
          filterPlaceholder="Filter triggers…"
          empty="No triggers match."
        />
      )}

      <TriggerForm open={open} onOpenChange={setOpen} />
    </div>
  );
}
