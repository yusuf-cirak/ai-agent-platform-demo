import { useEffect, useState } from "react";
import { Sparkles, Trash2 } from "lucide-react";
import { AgentAvatar } from "@/components/primitives/AgentAvatar";
import { agentColor, agentEmoji } from "@/lib/avatar";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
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
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Checkbox } from "@/components/ui/checkbox";
import {
  useAgent,
  useConnectorsList,
  useCreateAgent,
  useDeleteAgent,
  useGroups,
  useKBs,
  useModels,
  useSkillsList,
  useUpdateAgent,
  type AgentBody,
} from "./queries";

// Radix Select forbids "" as an item value — sentinels stand in for the empty choice.
const DEFAULT_MODEL = "__default";
const NO_GROUP = "__none";
const DEFAULT_EFFORT = "__default";
const EFFORTS = ["minimal", "low", "medium", "high"] as const;

const BLANK = {
  name: "",
  system_prompt: "",
  model: "",
  reasoning_effort: "",
  color: "",
  icon: "",
  soul: "",
  group_id: "",
  knowledge: [] as string[],
  connectors: [] as string[],
  skills: [] as string[],
};

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="space-y-3">
      <h3 className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">{title}</h3>
      {children}
    </section>
  );
}

// Reusable id multi-select (connectors / KBs / skills).
function MultiCheck({
  items,
  selected,
  onToggle,
  empty,
}: {
  items: { id: string; name: string }[];
  selected: string[];
  onToggle: (id: string) => void;
  empty: string;
}) {
  if (!items.length) return <p className="text-sm text-muted-foreground">{empty}</p>;
  return (
    <div className="grid gap-2 sm:grid-cols-2">
      {items.map((it) => (
        <label
          key={it.id}
          className="flex cursor-pointer items-center gap-2 rounded-md border px-3 py-2 text-sm"
        >
          <Checkbox checked={selected.includes(it.id)} onCheckedChange={() => onToggle(it.id)} />
          <span className="truncate">{it.name}</span>
        </label>
      ))}
    </div>
  );
}

export function AgentForm({
  open,
  onOpenChange,
  agentId,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  agentId?: string;
}) {
  const isEdit = !!agentId;
  const { data: agent } = useAgent(agentId);
  const groups = useGroups().data ?? [];
  const modelGroups = useModels().data ?? [];
  const connectors = useConnectorsList().data ?? [];
  const kbs = useKBs().data ?? [];
  const skills = useSkillsList().data ?? [];

  const create = useCreateAgent();
  const update = useUpdateAgent(agentId ?? "");
  const del = useDeleteAgent();
  const saving = create.isPending || update.isPending;

  const [f, setF] = useState(BLANK);
  const set = <K extends keyof typeof BLANK>(k: K, v: (typeof BLANK)[K]) =>
    setF((prev) => ({ ...prev, [k]: v }));

  // Seed the form when opening: from the resolved agent (edit) or blanks (create).
  useEffect(() => {
    if (!open) return;
    if (isEdit && agent) {
      setF({
        name: agent.name,
        system_prompt: agent.system_prompt,
        model: agent.model,
        reasoning_effort: agent.reasoning_effort ?? "",
        color: agent.color,
        icon: agent.icon,
        soul: agent.soul,
        group_id: agent.group_id,
        knowledge: agent.knowledge ?? [],
        connectors: (agent.connectors ?? []).map((c) => c.id),
        skills: (agent.skills ?? []).map((s) => s.id),
      });
    } else if (!isEdit) {
      setF(BLANK);
    }
  }, [open, isEdit, agent]);

  const toggle = (k: "knowledge" | "connectors" | "skills") => (id: string) =>
    set(k, f[k].includes(id) ? f[k].filter((x) => x !== id) : [...f[k], id]);

  function submit() {
    if (!f.name.trim()) return;
    const body: AgentBody = { ...f, name: f.name.trim(), tools: [] };
    const opts = { onSuccess: () => onOpenChange(false) };
    isEdit ? update.mutate(body, opts) : create.mutate(body, opts);
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] gap-0 overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{isEdit ? "Edit agent" : "New agent"}</DialogTitle>
          <DialogDescription>
            Give it a character, a brain, and the capabilities it can reach.
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-6 py-4">
          {/* Identity */}
          <Section title="Identity">
            <div className="space-y-1.5">
              <Label htmlFor="name">Name</Label>
              <Input
                id="name"
                value={f.name}
                onChange={(e) => set("name", e.target.value)}
                placeholder="Research Assistant"
              />
            </div>

            <div className="flex items-end gap-4">
              <AgentAvatar name={f.name} color={f.color} icon={f.icon} size="lg" />
              <div className="space-y-1.5">
                <Label>Color</Label>
                <input
                  type="color"
                  value={f.color || agentColor(f.name)}
                  onChange={(e) => set("color", e.target.value)}
                  className="h-9 w-14 cursor-pointer rounded-md border bg-transparent p-1"
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="icon">Icon</Label>
                <Input
                  id="icon"
                  value={f.icon}
                  onChange={(e) => set("icon", e.target.value)}
                  placeholder={agentEmoji(f.name)}
                  className="w-16 text-center"
                />
              </div>
              <Button
                type="button"
                variant="outline"
                onClick={() => {
                  set("color", agentColor(f.name));
                  set("icon", agentEmoji(f.name));
                }}
              >
                <Sparkles className="size-4" /> Auto
              </Button>
            </div>

            <div className="space-y-1.5">
              <Label>Group</Label>
              <Select
                value={f.group_id || NO_GROUP}
                onValueChange={(v) => set("group_id", v === NO_GROUP ? "" : v)}
              >
                <SelectTrigger>
                  <SelectValue placeholder="None" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={NO_GROUP}>None</SelectItem>
                  {groups.map((g) => (
                    <SelectItem key={g.id} value={g.id}>
                      <span
                        className="mr-2 inline-block size-2 rounded-full align-middle"
                        style={{ background: g.color }}
                      />
                      {g.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </Section>

          {/* Brain */}
          <Section title="Brain">
            <div className="space-y-1.5">
              <Label>Model</Label>
              <Select
                value={f.model || DEFAULT_MODEL}
                onValueChange={(v) => set("model", v === DEFAULT_MODEL ? "" : v)}
              >
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={DEFAULT_MODEL}>(default)</SelectItem>
                  {modelGroups.map((mg) => (
                    <SelectGroup key={mg.provider}>
                      <SelectLabel>
                        {mg.icon} {mg.label}
                      </SelectLabel>
                      {mg.models.map((m) => (
                        <SelectItem key={m.id} value={m.id}>
                          {m.name}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="reasoning-effort">Reasoning effort</Label>
              <Select
                value={f.reasoning_effort || DEFAULT_EFFORT}
                onValueChange={(v) => set("reasoning_effort", v === DEFAULT_EFFORT ? "" : v)}
              >
                <SelectTrigger id="reasoning-effort">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={DEFAULT_EFFORT}>(model default)</SelectItem>
                  {EFFORTS.map((e) => (
                    <SelectItem key={e} value={e}>
                      {e}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <p className="text-xs text-muted-foreground">
                Only reasoning models use this; others ignore it.
              </p>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="soul">Soul</Label>
              <Textarea
                id="soul"
                value={f.soul}
                onChange={(e) => set("soul", e.target.value)}
                placeholder="Personality, tone, quirks…"
                rows={3}
              />
            </div>
          </Section>

          {/* Prompt */}
          <Section title="Prompt">
            <Textarea
              value={f.system_prompt}
              onChange={(e) => set("system_prompt", e.target.value)}
              placeholder="You are a helpful assistant that…"
              rows={5}
            />
          </Section>

          {/* Capabilities */}
          <Section title="Capabilities">
            <div className="space-y-1.5">
              <Label>Connectors</Label>
              <MultiCheck
                items={connectors}
                selected={f.connectors}
                onToggle={toggle("connectors")}
                empty="No connectors yet."
              />
            </div>
            <div className="space-y-1.5">
              <Label>Knowledge bases</Label>
              <MultiCheck
                items={kbs}
                selected={f.knowledge}
                onToggle={toggle("knowledge")}
                empty="No knowledge bases yet."
              />
            </div>
            <div className="space-y-1.5">
              <Label>Skills</Label>
              <MultiCheck
                items={skills}
                selected={f.skills}
                onToggle={toggle("skills")}
                empty="No skills yet."
              />
            </div>
          </Section>
        </div>

        <DialogFooter className="gap-2 sm:justify-between">
          {isEdit ? (
            <AlertDialog>
              <AlertDialogTrigger asChild>
                <Button type="button" variant="ghost" className="text-destructive">
                  <Trash2 className="size-4" /> Delete
                </Button>
              </AlertDialogTrigger>
              <AlertDialogContent>
                <AlertDialogHeader>
                  <AlertDialogTitle>Delete this agent?</AlertDialogTitle>
                  <AlertDialogDescription>
                    This permanently removes “{f.name}” and its bindings. This can’t be undone.
                  </AlertDialogDescription>
                </AlertDialogHeader>
                <AlertDialogFooter>
                  <AlertDialogCancel>Cancel</AlertDialogCancel>
                  <AlertDialogAction
                    onClick={() =>
                      del.mutate(agentId!, { onSuccess: () => onOpenChange(false) })
                    }
                  >
                    Delete
                  </AlertDialogAction>
                </AlertDialogFooter>
              </AlertDialogContent>
            </AlertDialog>
          ) : (
            <span />
          )}
          <div className="flex gap-2">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="button" onClick={submit} disabled={!f.name.trim() || saving}>
              {isEdit ? "Save" : "Create"}
            </Button>
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
