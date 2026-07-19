import { useMemo, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { ArrowLeft, GitFork, Play, Plus, Sparkles, RotateCcw, ExternalLink } from "lucide-react";
import { AgentAvatar } from "@/components/primitives/AgentAvatar";
import { StatusBadge } from "@/components/primitives/StatusBadge";
import { KPICard } from "@/components/primitives/KPICard";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Checkbox } from "@/components/ui/checkbox";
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
import { useAgents } from "@/features/agents/queries";
import { LoopGraph } from "./LoopGraph";
import {
  useLoop,
  useLoopGraph,
  useLoops,
  usePlanLoop,
  useStartLoop,
  useForkLoop,
  useAddTask,
  useRollbackTask,
  type LoopTask,
} from "./queries";

export function LoopDetail() {
  const { id } = useParams<{ id: string }>();
  const navigate = useNavigate();

  const { data: loop, isLoading, isError } = useLoop(id);
  const { data: graph } = useLoopGraph(id);

  // Token/cost come from the report row for this loop.
  const { data: reports } = useLoops();
  const report = reports?.find((r) => r.work_id === id);

  const plan = usePlanLoop(id!);
  const start = useStartLoop(id!);
  const fork = useForkLoop(id!);

  // task_id -> session_id, sourced from the graph read-model (Loop.tasks has no session).
  const sessionByTask = useMemo(() => {
    const m = new Map<string, string>();
    for (const n of graph?.nodes ?? []) if (n.session_id) m.set(n.task_id, n.session_id);
    return m;
  }, [graph]);

  const [addOpen, setAddOpen] = useState(false);

  if (isLoading) return <Skeleton className="h-[70vh] rounded-xl" />;
  if (isError || !loop)
    return (
      <div className="py-24 text-center text-sm text-muted-foreground">
        Couldn’t load this loop.{" "}
        <button className="underline" onClick={() => navigate("/loops")}>
          Back to loops
        </button>
      </div>
    );

  return (
    <div className="space-y-6">
      <div>
        <button
          onClick={() => navigate("/loops")}
          className="mb-3 inline-flex items-center gap-1.5 text-sm text-muted-foreground hover:text-foreground"
        >
          <ArrowLeft className="size-4" /> Loops
        </button>
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="min-w-0 space-y-2">
            <h1 className="text-2xl font-semibold tracking-tight">{loop.goal || "Untitled loop"}</h1>
            <StatusBadge status={loop.status} />
          </div>
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" onClick={() => plan.mutate(false)} disabled={plan.isPending}>
              <Sparkles className="size-4" /> {plan.isPending ? "Planning…" : "Plan"}
            </Button>
            <Button onClick={() => start.mutate()} disabled={start.isPending}>
              <Play className="size-4" /> {start.isPending ? "Starting…" : "Start"}
            </Button>
            <Button
              variant="outline"
              onClick={() => fork.mutate(undefined, { onSuccess: (r) => navigate(`/loops/${r.id}`) })}
              disabled={fork.isPending}
            >
              <GitFork className="size-4" /> Fork
            </Button>
            <Button variant="outline" onClick={() => setAddOpen(true)}>
              <Plus className="size-4" /> Add task
            </Button>
          </div>
        </div>
      </div>

      <div className="grid grid-cols-2 gap-4 sm:grid-cols-4">
        <KPICard label="Tasks" value={`${report?.tasks_done ?? 0}/${report?.tasks_total ?? loop.tasks.length}`} />
        <KPICard label="Sessions" value={report?.sessions ?? 0} />
        <KPICard label="Tokens" value={report?.total_tokens ?? 0} variant="tokens" />
        <KPICard label="Cost" value={report?.cost_usd ?? 0} variant="cost" />
      </div>

      <div className="grid gap-6 lg:grid-cols-[1fr_360px]">
        <div className="h-[560px] overflow-hidden rounded-xl border bg-card/40">
          <LoopGraph nodes={graph?.nodes ?? []} />
        </div>

        <div className="space-y-2">
          <h2 className="text-sm font-medium text-muted-foreground">Tasks</h2>
          {loop.tasks.length === 0 ? (
            <div className="rounded-lg border p-6 text-center text-sm text-muted-foreground">
              No tasks yet.
            </div>
          ) : (
            <ul className="space-y-2">
              {loop.tasks.map((t) => (
                <TaskRow
                  key={t.id}
                  task={t}
                  loopId={id!}
                  sessionId={sessionByTask.get(t.id)}
                />
              ))}
            </ul>
          )}
        </div>
      </div>

      <AddTaskDialog key={loop.tasks.length} open={addOpen} onOpenChange={setAddOpen} loopId={id!} tasks={loop.tasks} />
    </div>
  );
}

function TaskRow({
  task,
  loopId,
  sessionId,
}: {
  task: LoopTask;
  loopId: string;
  sessionId?: string;
}) {
  const rollback = useRollbackTask(loopId);
  const canRollback = task.status === "completed" || task.status === "failed";

  return (
    <li className="rounded-lg border p-3">
      <div className="flex items-center gap-2">
        <AgentAvatar name={task.agent_name || "—"} size="sm" />
        <span className="min-w-0 flex-1 truncate text-sm font-medium">{task.title}</span>
        <StatusBadge status={task.status} />
      </div>
      <div className="mt-2 flex items-center justify-between">
        <span className="truncate text-xs text-muted-foreground">
          {task.agent_name || "unassigned"}
        </span>
        <div className="flex items-center gap-1">
          {sessionId && (
            <Button asChild variant="ghost" size="sm" className="h-7 px-2 text-xs">
              <Link to={`/sessions/${sessionId}`}>
                <ExternalLink className="size-3" /> Session
              </Link>
            </Button>
          )}
          {canRollback && (
            <AlertDialog>
              <AlertDialogTrigger asChild>
                <Button variant="ghost" size="sm" className="h-7 px-2 text-xs">
                  <RotateCcw className="size-3" /> Rollback
                </Button>
              </AlertDialogTrigger>
              <AlertDialogContent>
                <AlertDialogHeader>
                  <AlertDialogTitle>Roll back this task?</AlertDialogTitle>
                  <AlertDialogDescription>
                    This resets “{task.title}” and every task that depends on it, then re-runs the
                    DAG from here. This can’t be undone.
                  </AlertDialogDescription>
                </AlertDialogHeader>
                <AlertDialogFooter>
                  <AlertDialogCancel>Cancel</AlertDialogCancel>
                  <AlertDialogAction onClick={() => rollback.mutate(task.id)}>
                    Roll back
                  </AlertDialogAction>
                </AlertDialogFooter>
              </AlertDialogContent>
            </AlertDialog>
          )}
        </div>
      </div>
    </li>
  );
}

function AddTaskDialog({
  open,
  onOpenChange,
  loopId,
  tasks,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  loopId: string;
  tasks: LoopTask[];
}) {
  const { data: agents } = useAgents();
  const add = useAddTask(loopId);
  const [title, setTitle] = useState("");
  const [agentId, setAgentId] = useState("");
  const [deps, setDeps] = useState<string[]>([]);

  const toggleDep = (id: string) =>
    setDeps((d) => (d.includes(id) ? d.filter((x) => x !== id) : [...d, id]));

  const submit = () => {
    if (!title.trim() || !agentId) return;
    add.mutate(
      { title: title.trim(), agent_id: agentId, depends_on: deps },
      {
        onSuccess: () => {
          setTitle("");
          setAgentId("");
          setDeps([]);
          onOpenChange(false);
        },
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Add task</DialogTitle>
          <DialogDescription>
            Add a task to the DAG. Dependencies must be existing tasks in this loop.
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="title">Title</Label>
            <Input
              id="title"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder="What should this task do?"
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
                {(agents ?? []).map((a) => (
                  <SelectItem key={a.id} value={a.id}>
                    {a.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          {tasks.length > 0 && (
            <div className="space-y-1.5">
              <Label>Depends on</Label>
              <div className="max-h-40 space-y-2 overflow-y-auto rounded-lg border p-3">
                {tasks.map((t) => (
                  <label key={t.id} className="flex items-center gap-2 text-sm">
                    <Checkbox
                      checked={deps.includes(t.id)}
                      onCheckedChange={() => toggleDep(t.id)}
                    />
                    <span className="truncate">{t.title}</span>
                  </label>
                ))}
              </div>
            </div>
          )}
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button onClick={submit} disabled={!title.trim() || !agentId || add.isPending}>
            {add.isPending ? "Adding…" : "Add task"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
